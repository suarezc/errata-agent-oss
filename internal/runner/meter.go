package runner

import (
	"strings"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
)

func (r *Runner) meterOf(task store.Task, stepID string) prompts.Meter {
	step, err := r.Store.GetStep(stepID)
	if err != nil {
		return prompts.Meter{}
	}
	usage := step.Usage
	rate, _ := model.RateNamed(model.ModelFor(model.SeatWorker))
	meter := prompts.Meter{
		Tokens:  usage.Tokens(),
		Calls:   usage.ModelCalls,
		Wall:    time.Duration(usage.WallMs) * time.Millisecond,
		CostUSD: model.Cost(rate, usage.InputTokens, usage.CacheReadTokens, usage.OutputTokens),
	}
	if over, yes := OverTokenCap(r.Store, task); yes {
		meter.Ceiling = over
	}
	return meter
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }
