package core

import (
	"encoding/json"
	"testing"

	"errata-agent/internal/store"
)

func asked(t *testing.T, c *Core, goal, question string) (store.Task, store.Artifact) {
	t.Helper()
	task, err := c.Store.CreateTask(goal, store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindQuestion,
		Title: "Question for the owner", Body: question,
	})
	if err != nil {
		t.Fatal(err)
	}
	return task, artifact
}

func events(t *testing.T, c *Core, eventType string) []map[string]any {
	t.Helper()
	found, err := c.Store.EventsOfType(eventType, 50)
	if err != nil {
		t.Fatal(err)
	}
	out := []map[string]any{}
	for i := len(found) - 1; i >= 0; i-- {
		payload := map[string]any{}
		if err := json.Unmarshal(found[i].Payload, &payload); err != nil {
			t.Fatal(err)
		}
		out = append(out, payload)
	}
	return out
}
