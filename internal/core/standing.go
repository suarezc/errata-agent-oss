package core

import (
	"encoding/json"

	"errata-agent/internal/store"
)

const (
	EventStandingCreated = store.EventStandingCreated

	EventStandingUpdated = store.EventStandingUpdated
)

const (
	ByOwner  = "owner"
	BySystem = "system"
)

type StandingListing struct {
	store.StandingDocument

	Tasks int `json:"tasks"`
	Open  int `json:"openTasks"`
}

type StandingView struct {
	Document store.StandingDocument `json:"document"`

	Sources []store.Artifact `json:"sources"`

	Tasks []store.Task `json:"tasks"`
}

type StandingVersion struct {
	Version int    `json:"version"`
	Notes   string `json:"notes"`

	TaskID string `json:"taskId,omitempty"`

	By string `json:"by"`
	At string `json:"at"`
}

// CreateStanding opens a document with a title only. The owner's words go in
// the notes as quotes with event ids, never in a brief.
func (c *Core) CreateStanding(title string) (store.StandingDocument, error) {
	c.readBack()
	owner := c.Store.Apart()
	var document store.StandingDocument
	if err := owner.Tx(func(tx *store.Store) error {
		var err error
		document, err = tx.CreateStandingDocument(store.StandingInput{Title: title})
		if err != nil {
			return err
		}
		return tx.Append(EventStandingCreated, store.EventIDs{StandingID: document.ID},
			map[string]any{
				"id": document.ID, "title": document.Title, "by": ByOwner,
			})
	}); err != nil {
		return store.StandingDocument{}, err
	}
	c.commitApart(owner, "Owner: "+document.Title+" created")
	return document, nil
}

func (c *Core) Standing() ([]StandingListing, error) {
	documents, err := c.Store.ListStandingDocuments()
	if err != nil {
		return nil, err
	}
	out := make([]StandingListing, 0, len(documents))
	for _, document := range documents {
		listing := StandingListing{StandingDocument: document}
		tasks, err := c.Store.TasksReadingStanding(document.ID)
		if err != nil {
			return nil, err
		}
		listing.Tasks = len(tasks)
		for _, task := range tasks {

			status, err := c.openness(task)
			if err != nil {
				return nil, err
			}
			if status == store.TaskOpen {
				listing.Open++
			}
		}
		out = append(out, listing)
	}
	return out, nil
}

func (c *Core) StandingDocument(id string) (StandingView, error) {
	document, err := c.Store.GetStandingDocument(id)
	if err != nil {
		return StandingView{}, err
	}
	sources, err := c.Store.StandingSources(id)
	if err != nil {
		return StandingView{}, err
	}
	tasks, err := c.Store.TasksReadingStanding(id)
	if err != nil {
		return StandingView{}, err
	}
	return StandingView{Document: document, Sources: sources, Tasks: tasks}, nil
}

func (c *Core) UpdateStanding(id string, update store.StandingUpdate) (store.StandingDocument, error) {
	c.readBack()
	owner := c.Store.Apart()
	var document store.StandingDocument
	var changed []string
	if err := owner.Tx(func(tx *store.Store) error {
		var err error
		document, changed, err = tx.UpdateStandingDocument(id, update)
		if err != nil || len(changed) == 0 {
			return err
		}
		return standingVersion(tx, document, "", ByOwner, changed)
	}); err != nil {
		return store.StandingDocument{}, err
	}
	if len(changed) == 0 {
		return document, nil
	}
	c.commitApart(owner, "Owner: "+document.Title+" edited")
	return document, nil
}

func (c *Core) StandingHistory(id string) ([]StandingVersion, error) {
	if _, err := c.Store.GetStandingDocument(id); err != nil {
		return nil, err
	}
	events, err := c.Store.EventsForStanding(id)
	if err != nil {
		return nil, err
	}
	out := []StandingVersion{}
	for _, event := range events {
		if event.Type != EventStandingUpdated {
			continue
		}
		var payload struct {
			Version int    `json:"version"`
			Notes   string `json:"notes"`
			TaskID  string `json:"taskId"`
			By      string `json:"by"`
		}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			continue
		}
		if !wroteNotes(event.Payload) {
			continue
		}
		out = append(out, StandingVersion{
			Version: payload.Version, Notes: payload.Notes,
			TaskID: payload.TaskID, By: payload.By, At: event.At,
		})
	}
	return out, nil
}

func wroteNotes(payload json.RawMessage) bool {
	var fields struct {
		Fields []string `json:"fields"`
	}
	if err := json.Unmarshal(payload, &fields); err != nil {
		return false
	}
	for _, field := range fields.Fields {
		if field == "notes" {
			return true
		}
	}
	return false
}

func standingVersion(tx *store.Store, document store.StandingDocument, taskID, by string,
	changed []string) error {
	payload := map[string]any{
		"id": document.ID, "version": document.Version, "notes": document.Notes,
		"chars": len([]rune(document.Notes)), "by": by, "fields": changed,
	}
	for _, field := range changed {
		switch field {
		case "kind":
			payload["kind"] = document.Kind
		case "type":
			payload["type"] = document.Type
		case "status":
			payload["status"] = document.Status
		case "aliases":
			payload["aliases"] = document.Aliases
		}
	}
	ids := store.EventIDs{StandingID: document.ID}
	if taskID != "" {
		ids.TaskID = taskID
		payload["taskId"] = taskID
	}
	return tx.Append(EventStandingUpdated, ids, payload)
}
