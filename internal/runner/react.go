package runner

import (
	"context"
	"errors"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
)

const ReactOnChars = 120

func (i *instruments) react(ctx context.Context, call model.FunctionCall) (toolOutput, []model.Item, *stepFailure) {
	started := time.Now()
	in := schema.ReactCall(call.Arguments)
	say := func(out schema.ReactResult) (toolOutput, []model.Item, *stepFailure) {
		answer := schema.Answer(out)
		i.caller.Tool(i.eventIDs, call.Name, argumentsOf(call), answer, time.Since(started))
		return toolOutput{Output: answer}, nil, nil
	}
	if in.Tapback == schema.TapbackEmoji && in.Emoji == "" {
		return say(schema.ReactResult{Status: schema.StatusRefused,
			Reason: schema.ReasonBadArguments,
			Detail: "the call asked for an emoji tapback and named no emoji"})
	}
	if in.Tapback != schema.TapbackEmoji && !schema.TapbackNamed(in.Tapback) {
		return say(schema.ReactResult{Status: schema.StatusRefused,
			Reason: schema.ReasonBadArguments,
			Detail: "no tapback goes by that name"})
	}
	landed, err := i.runner.Push.React(ctx, in.Tapback, in.Emoji, in.Operation)
	switch {
	case errors.Is(err, notify.ErrNoChannel), errors.Is(err, notify.ErrNoTapbacks):
		return say(schema.ReactResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNoTapbacks, Detail: err.Error()})
	case errors.Is(err, notify.ErrNothingToReactTo):
		return say(schema.ReactResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingToReactTo, Detail: err.Error()})
	case err != nil:
		return say(schema.ReactResult{Status: schema.StatusError,
			Reason: schema.ReasonSendFailed, Detail: err.Error()})
	}
	return say(schema.ReactResult{Status: schema.StatusOK, Tapback: in.Tapback,
		Operation: in.Operation, On: clipRunes(landed.On, ReactOnChars)})
}
