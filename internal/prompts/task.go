package prompts

import (
	"fmt"
	"strings"

	"errata-agent/internal/store"
)

func StepNote(step store.Step) string {
	switch step.Status {

	case store.StepDone, store.StepFailed, store.StepParked:
		return oneLine(step.Summary)
	case store.StepClaimed:
		return "running"
	}
	return ""
}

type TaskStep struct {
	Step     store.Step
	Progress *Progress
}

func WriteTask(b *strings.Builder, task store.Task, steps []TaskStep,
	zone string) {
	fmt.Fprintf(b, "<task id=%q status=%q opened=%q>\n",
		task.ID, task.Status, Stamp(task.CreatedAt, zone))
	fmt.Fprintf(b, "<goal>%s</goal>\n", oneLine(task.Goal))
	for _, one := range steps {
		step := one.Step
		fmt.Fprintf(b, "<step id=%q kind=%q status=%q>\n", step.ID, step.Kind, step.Status)
		fmt.Fprintf(b, "<title>%s</title>\n", oneLine(step.Title))

		if step.Moment != nil && strings.TrimSpace(*step.Moment) != "" {
			fmt.Fprintf(b, "<at>%s</at>\n", Stamp(*step.Moment, zone))
		}
		ProgressLine(b, string(step.Kind), one.Progress)
		if note := StepNote(step); note != "" {
			fmt.Fprintf(b, "<summary>%s</summary>\n", note)
		}
		b.WriteString("</step>\n")
	}
	b.WriteString("</task>\n")
}
