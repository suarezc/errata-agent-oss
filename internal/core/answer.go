package core

import (
	"fmt"
	"strings"

	"errata-agent/internal/store"
)

func Answer(db *store.Store, taskID string) (string, error) {
	if db == nil {
		return "", fmt.Errorf("no store to read the answer of %s from", taskID)
	}
	task, err := db.GetTask(taskID)
	if err != nil {
		return "", err
	}
	steps, err := db.ListSteps(taskID)
	if err != nil {
		return "", err
	}
	artifacts, err := db.ListArtifacts(taskID)
	if err != nil {
		return "", err
	}

	if written := writtenAnswer(artifacts); written != "" {
		return written, nil
	}
	body := closingNote(artifacts)
	line := wentWrong(task, steps)
	switch {
	case line == "":
		return body, nil
	case body == "":
		return line, nil
	}
	return line + "\n\n" + body, nil
}

func writtenAnswer(artifacts []store.Artifact) string {
	found := ""
	for _, a := range artifacts {
		if a.Kind != store.KindAnswer {
			continue
		}
		if body := strings.TrimSpace(a.Body); body != "" {
			found = body
		}
	}
	return found
}

func closingNote(artifacts []store.Artifact) string {
	note := ""
	for _, a := range artifacts {
		if a.StepID != nil || a.Kind != store.KindReport {
			continue
		}
		note = strings.TrimSpace(a.Body)
	}
	return note
}

func wentWrong(task store.Task, steps []store.Step) string {
	if task.Status == store.TaskCancelled {
		return "This was cancelled before it finished."
	}
	failed := []store.Step{}
	for _, step := range steps {
		if step.Status == store.StepFailed {
			failed = append(failed, step)
		}
	}
	switch len(failed) {
	case 0:
		return ""
	case 1:
		return "One step of this failed: " + oneLine(failed[0].Title) + "."
	}
	return fmt.Sprintf("%d steps of this failed, the last of them: %s.",
		len(failed), oneLine(failed[len(failed)-1].Title))
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
