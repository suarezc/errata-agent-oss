package core

import (
	"context"
	"errors"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const (
	EventMemoComposed = "window.memo_composed"

	EventMemoFailed = "window.memo_failed"

	EventMemoStale = "window.memo_stale"
)

const ByComposing = "composing"

// MemoRetries is how many more times a memo is asked for after a reply that does not parse.
const MemoRetries = 2

func (c *Core) compose(channel string, w *window, frozen runner.Frozen) {
	c.wait.Add(1)
	go func() {
		defer c.wait.Done()
		c.squashPass(context.Background(), channel, w, frozen)
	}()
}

func (c *Core) squashPass(ctx context.Context, channel string, w *window, frozen runner.Frozen) {
	tokens := w.slide.MemoTokens()
	composed, err := c.composeTurn(ctx, prompts.Memo{
		Stretch: frozen.Items, Tokens: tokens,
	}, tokens)
	if err != nil {
		w.slide.Abandon()
		_ = c.Store.Append(EventMemoFailed, store.EventIDs{}, map[string]any{
			"channel": channel, "generation": frozen.Generation, "why": err.Error(),
		})
		return
	}
	if !w.slide.Finish(composed.Memo, frozen) {
		_ = c.Store.Append(EventMemoStale, store.EventIDs{}, map[string]any{
			"channel": channel, "generation": frozen.Generation,
			"now": w.slide.Generation(),
		})
		return
	}
	_ = c.Store.Append(EventMemoComposed, store.EventIDs{}, map[string]any{
		"channel": channel, "generation": frozen.Generation + 1,
		"items": len(frozen.Items), "chars": len([]rune(composed.Memo)),
	})
}

func (c *Core) composeTurn(ctx context.Context, memo prompts.Memo, tokens int) (*parse.Composed, error) {
	ids := store.EventIDs{}
	caller := &runner.Caller{
		Store: c.Store, Models: c.Models, LogPath: turnlog.ChannelPath(WriterLog),
		Input:  MaintainInput{By: ByComposing},
		Effort: model.EffortFor(model.SeatWriter),
	}
	conv := []model.Item{model.UserItem(prompts.MemoUser(memo))}
	for attempt := 0; attempt < MemoRetries; attempt++ {
		out, err := caller.Turn(ctx, model.SeatWriter, ids, prompts.MemoSystem(),
			conv, []model.ToolDef{schema.ComposeDef()})
		if err != nil {
			return nil, err
		}
		if len(out.Calls) == 0 || out.Calls[0].Name != schema.ComposeTool {
			caller.Failed(ids, model.SeatWriter, &parse.Fault{
				Reason: parse.MemoMalformed, Rule: parse.RuleMemoNoCall,
				Detail: "the writer answered without calling compose, and the call is " +
					"the whole of the reply",
			}, out.Text)
			return nil, errors.New("the writer answered without calling compose")
		}
		call := out.Calls[0]
		composed, fault := parse.ParseCompose(call.Arguments, parse.MemoContext{Tokens: tokens})
		if fault == nil {
			return composed, nil
		}
		caller.Failed(ids, model.SeatWriter, fault, string(call.Arguments))
		if attempt+1 == MemoRetries {
			return nil, errors.New("the writer's call was refused: " + fault.Detail)
		}
		conv = append(conv, model.CallItem(call), model.OutputItem(call.ID, fault.Detail))
	}
	return nil, errors.New("the writer wrote nothing")
}
