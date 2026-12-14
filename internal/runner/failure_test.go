package runner

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"
)

type rejected struct{ error }

func (rejected) Rejected() bool { return true }

func TestACancelledCallIsClassedAsACancel(t *testing.T) {
	cancelled, stop := context.WithCancel(context.Background())
	stop()
	timedOut, done := context.WithDeadline(context.Background(), time.Unix(0, 0))
	defer done()

	for _, c := range []struct {
		name          string
		ctx           context.Context
		err           error
		class         string
		rule, summary string
	}{
		{"the error carries the cancel", context.Background(),
			fmt.Errorf("post to the model: %w", context.Canceled),
			ClassCancelled, RuleCancelled,
			"the step was cancelled while a model call was in flight"},
		{"the step's own context is done", cancelled, errors.New("connection reset"),
			ClassCancelled, RuleCancelled,
			"the step was cancelled while a model call was in flight"},
		{"the clock ran out", timedOut, errors.New("connection reset"),
			ClassCancelled, RuleWall, "the step ran out of time"},
		{"the backend refused what we sent", context.Background(),
			rejected{errors.New("400: unknown field")},
			ClassProtocol, RuleCallFailed, "the model call failed"},
		{"anything else", context.Background(), errors.New("502 from the gateway"),
			ClassTool, RuleCallFailed, "the model call failed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			class, rule, summary := CallFailure(c.ctx, c.err)
			if class != c.class || rule != c.rule || summary != c.summary {
				t.Errorf("CallFailure = %q, %q, %q", class, rule, summary)
			}
			if only := CallFailureClass(c.ctx, c.err); only != c.class {
				t.Errorf("CallFailureClass = %q", only)
			}
		})
	}

	if class, _, _ := CallFailure(nil, errors.New("502")); class != ClassTool {
		t.Errorf("a call with no context classed as %q", class)
	}
}
