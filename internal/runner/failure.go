package runner

import (
	"context"
	"errors"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

const (
	ClassProtocol = "protocol"

	ClassJudgment = "judgment"

	ClassTool = "tool"

	ClassBudget = "budget"

	ClassCancelled = "cancelled"
)

var Classes = []string{ClassProtocol, ClassJudgment, ClassTool, ClassBudget, ClassCancelled}

func Detail(class, rule string) string {
	if rule == "" {
		return class
	}
	return class + ":" + rule
}

const (
	RuleCallFailed = "call_failed"

	RuleWall = "wall"

	RuleCancelled = "cancelled"
)

func CallFailure(ctx context.Context, err error) (class, rule, summary string) {
	switch {
	case errors.Is(err, context.Canceled) || errors.Is(ctxErr(ctx), context.Canceled):
		return ClassCancelled, RuleCancelled,
			"the step was cancelled while a model call was in flight"
	case ctxErr(ctx) != nil:
		return ClassCancelled, RuleWall, "the step ran out of time"
	case model.IsRejected(err):
		return ClassProtocol, RuleCallFailed, "the model call failed"
	}
	return ClassTool, RuleCallFailed, "the model call failed"
}

func CallFailureClass(ctx context.Context, err error) string {
	class, _, _ := CallFailure(ctx, err)
	return class
}

func ctxErr(ctx context.Context) error {
	if ctx == nil {
		return nil
	}
	return ctx.Err()
}

func (r *Runner) failStep(step store.Step, class, rule, summary string) (store.StepStatus, string, string) {
	_ = r.Store.SetStepMeta(step.ID, map[string]any{
		"failureClass": class, "failureRule": rule,
	})
	return store.StepFailed, summary, Detail(class, rule)
}
