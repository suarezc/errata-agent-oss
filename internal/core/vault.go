package core

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"errata-agent/internal/prompts"
	"errata-agent/internal/vault"
)

func (c *Core) Filled(request *vault.Request, given []string) error {
	if request == nil {
		return errors.New("there is no request to answer")
	}
	c.Resume(request.TaskID, FilledNote(request, given))
	return nil
}

// Resume puts a note of what the owner did on the loop and starts a run on the
// task that asked. With no task, a task the run opens takes the note as its goal.
func (c *Core) Resume(taskID, note string) {
	goal := c.goalOf(taskID)
	if goal == "" {
		goal = note
	}
	c.appendItem(c.loopChannel(), prompts.LoopHappened(note), goal)
	if span := strings.TrimSpace(taskID); span != "" {
		c.Start(span)
		return
	}
	c.wait.Add(1)
	go func() {
		defer c.wait.Done()
		c.nudge(context.Background())
	}()
}

func FilledNote(request *vault.Request, given []string) string {
	if len(given) == 0 {

		return "The owner submitted the form with nothing in it."
	}
	labels := []string{}
	for _, field := range given {
		label := field
		if field == vault.AlsoField {
			label = "a yes to the login filling on " + request.Also
		} else if def, known := vault.FieldOf(request.Kind, field); known {
			label = strings.ToLower(def.Label)
		}
		labels = append(labels, label)
	}
	what := request.Kind
	if name := strings.TrimSpace(request.Name); name != "" && request.Kind == vault.KindCard {
		what += " " + name
	} else if name != "" {
		what += fmt.Sprintf(" %q", name)
	}
	return fmt.Sprintf("The owner provided the %s. It is on file under %s now. The "+
		"value is not shown to you.", strings.Join(labels, ", "), what)
}
