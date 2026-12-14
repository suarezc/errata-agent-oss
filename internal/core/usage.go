package core

import (
	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

type StepUsage struct {
	StepID string `json:"stepId"`
	Title  string `json:"title"`
	Kind   string `json:"kind"`
	Status string `json:"status"`

	FailureClass string `json:"failureClass,omitempty"`

	store.Usage
}

type Usage struct {
	Steps []StepUsage `json:"steps"`
	Total StepUsage   `json:"total"`
}

func (u Usage) CostUSD() float64 {
	out := 0.0
	for _, row := range u.Steps {
		out += model.Cost(model.RateFor(model.ModelForKind(row.Kind)),
			row.InputTokens, row.CacheReadTokens, row.OutputTokens)
	}
	return out
}

func (c *Core) Usage(taskID string) (Usage, error) { return UsageOf(c.Store, taskID) }

func UsageOf(db *store.Store, taskID string) (Usage, error) {
	steps, err := db.ListSteps(taskID)
	if err != nil {
		return Usage{}, err
	}
	out := Usage{Steps: []StepUsage{}}

	taskRow := StepUsage{Title: "Planning and re-planning", Kind: "orchestrator"}
	turns, err := turnlog.Read(db.DataDir(), turnlog.TaskPath(taskID))
	if err != nil {
		return Usage{}, err
	}
	taskRow.Usage = store.UsageOfTurns(turns)
	out.Steps = append(out.Steps, taskRow)

	for _, step := range steps {
		row := StepUsage{
			StepID: step.ID, Title: step.Title, Kind: string(step.Kind),
			Status: string(step.Status), Usage: step.Usage,
		}
		if class, ok := step.Meta["failureClass"].(string); ok && step.Status == store.StepFailed {
			row.FailureClass = class
		}
		out.Steps = append(out.Steps, row)
	}

	out.Total.Title = "Total"
	for _, row := range out.Steps {
		out.Total.Usage.Add(row.Usage)
	}
	return out, nil
}
