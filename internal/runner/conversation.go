package runner

import (
	"context"
	"strings"
	"sync"

	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

type Done bool

const (
	Stop Done = true

	Go Done = false
)

type Answer struct {
	Output   string
	Recorded string

	Asked string

	Parks string

	Extra []model.Item

	Line int
}

type Conversation struct {
	Caller *Caller
	Seat   model.Seat
	IDs    store.EventIDs
	System string
	Tools  []model.ToolDef

	Items []model.Item

	Looking bool

	Stamped func(output string) string

	Before func(ctx context.Context, turn int) Done

	Composing func(ctx context.Context, writing bool, why string)

	OnCall func(ctx context.Context, call model.FunctionCall) (Answer, Done)

	OnText func(ctx context.Context, out model.ModelOutput) Done

	OnCallFailed func(ctx context.Context, err error) Done

	Parallel func(call model.FunctionCall) bool

	OnParallel func(n int)

	// Billed gets the usage of each request that came back and the items it sent.
	Billed func(usage *model.Usage, sent []model.Item)

	Last model.ModelOutput
}

func (c *Conversation) Run(ctx context.Context) {
	for turn := 0; ; turn++ {
		if c.Before != nil && c.Before(ctx, turn) == Stop {
			return
		}
		var (
			out model.ModelOutput
			err error
		)
		typing := false
		start := func(why string) {
			if !typing {
				typing = true
				c.compose(ctx, true, why)
			}
		}
		call := ctx
		if c.Composing != nil {
			call = streaming(ctx, func(event model.StreamEvent) {
				if event.Type == model.EventCall && event.Name == schema.TellTool {
					start(notify.TypingTellStreaming)
				}
			})
		}
		if c.Looking {
			out, err = c.Caller.Looking(call, c.Seat, c.IDs, c.System, c.Items, c.Tools)
		} else {
			out, err = c.Caller.Turn(call, c.Seat, c.IDs, c.System, c.Items, c.Tools)
		}
		if err != nil {
			if typing {
				c.compose(ctx, false, notify.TypingCallFailed)
			}
			if c.OnCallFailed(ctx, err) == Stop {
				return
			}
			continue
		}
		if c.Billed != nil {
			c.Billed(out.Usage, c.Items)
		}
		telling := tells(out)
		switch {
		case telling:
			start(notify.TypingTellReceived)
		case typing:
			c.compose(ctx, false, notify.TypingNoTell)
		}
		c.Last = out

		for _, item := range out.Carry {
			c.Items = append(c.Items, model.Item{Opaque: item})
		}
		if len(out.Calls) == 0 {

			if strings.TrimSpace(out.Text) != "" {
				c.Items = append(c.Items, model.AssistantItem(out.Text))
			}
			if c.OnText(ctx, out) == Stop {
				return
			}
			continue
		}
		if c.OnParallel != nil && len(out.Calls) > 1 {
			c.OnParallel(len(out.Calls))
		}

		done := c.runTurn(ctx, out.Calls)
		if telling {
			// Linq clears the indicator when the message is delivered. This stop
			// covers a tell that never reached a send.
			c.compose(ctx, false, notify.TypingNotSent)
		}
		if done == Stop {
			return
		}
	}
}

// The typing indicator shows while a message to the owner is being written, not
// while the model is generating.
func (c *Conversation) compose(ctx context.Context, writing bool, why string) {
	if c.Composing == nil {
		return
	}
	c.Composing(ctx, writing, why)
}

func tells(out model.ModelOutput) bool {
	for _, call := range out.Calls {
		if call.Name == schema.TellTool {
			return true
		}
	}
	return false
}

func (c *Conversation) runTurn(ctx context.Context, calls []model.FunctionCall) Done {
	stop := Go
	for at := 0; at < len(calls); {
		run := calls[at : at+c.together(calls, at)]
		answers, stops := c.perform(ctx, run)
		for i, call := range run {
			c.keep(ctx, call, answers[i])
			if stops[i] == Stop {
				stop = Stop
			}
		}
		at += len(run)
	}
	return stop
}

func (c *Conversation) together(calls []model.FunctionCall, at int) int {
	if c.Parallel == nil || !c.Parallel(calls[at]) {
		return 1
	}
	n := 1
	for at+n < len(calls) && c.Parallel(calls[at+n]) {
		n++
	}
	return n
}

func (c *Conversation) perform(ctx context.Context, run []model.FunctionCall) ([]Answer, []Done) {
	answers, stops := make([]Answer, len(run)), make([]Done, len(run))
	if len(run) == 1 {
		answers[0], stops[0] = c.dispatch(ctx, run[0])
		return answers, stops
	}
	var wait sync.WaitGroup
	for i, call := range run {
		wait.Add(1)
		go func(i int, call model.FunctionCall) {
			defer wait.Done()
			answers[i], stops[i] = c.dispatch(ctx, call)
		}(i, call)
	}
	wait.Wait()
	return answers, stops
}

func (c *Conversation) keep(ctx context.Context, call model.FunctionCall, answer Answer) {

	c.Items = append(c.Items, model.CallItem(call).Recording(prompts.RecordedArguments(call)))
	c.Items = append(c.Items,
		model.OutputItem(call.ID, c.stamp(answer.Output)).Recording(answer.Recorded))
	c.Items = append(c.Items, answer.Extra...)
}

func (c *Conversation) stamp(output string) string {
	if c.Stamped == nil {
		return output
	}
	return c.Stamped(output)
}

// Call runs one call the model did not make in this turn, and keeps it with its
// answer.
func (c *Conversation) Call(ctx context.Context, call model.FunctionCall) Done {
	answer, done := c.dispatch(ctx, call)
	c.keep(ctx, call, answer)
	return done
}

func (c *Conversation) dispatch(ctx context.Context, call model.FunctionCall) (Answer, Done) {
	return c.OnCall(ctx, call)
}
