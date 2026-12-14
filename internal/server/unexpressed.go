package server

import (
	"encoding/json"
	"net/http"
	"sort"

	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

const UnexpressedLimit = 500

type unexpressedNote struct {
	At       string `json:"at"`
	Function string `json:"function"`
	Seat     string `json:"role"`
	Model    string `json:"model"`
	Text     string `json:"text"`
	TaskID   string `json:"taskId,omitempty"`
	StepID   string `json:"stepId,omitempty"`
}

type unexpressedGroup struct {
	Function string            `json:"function"`
	Count    int               `json:"count"`
	Notes    []unexpressedNote `json:"notes"`
}

type unexpressedRollup struct {
	Total     int                `json:"total"`
	Functions []unexpressedGroup `json:"functions"`
}

func (s *Server) unexpressed(*http.Request) (any, error) {
	events, err := s.ctx.Core.Store.EventsOfType(runner.EventUnexpressed, UnexpressedLimit)
	if err != nil {
		return nil, err
	}
	out := unexpressedRollup{Total: len(events), Functions: []unexpressedGroup{}}
	at := map[string]int{}
	for _, event := range events {
		note := readUnexpressed(event)
		group, seen := at[note.Function]
		if !seen {
			group = len(out.Functions)
			at[note.Function] = group
			out.Functions = append(out.Functions, unexpressedGroup{Function: note.Function})
		}
		out.Functions[group].Count++
		out.Functions[group].Notes = append(out.Functions[group].Notes, note)
	}

	sort.SliceStable(out.Functions, func(i, j int) bool {
		if out.Functions[i].Count != out.Functions[j].Count {
			return out.Functions[i].Count > out.Functions[j].Count
		}
		return out.Functions[i].Function < out.Functions[j].Function
	})
	return out, nil
}

func readUnexpressed(event store.Event) unexpressedNote {
	var payload struct {
		Function string `json:"function"`
		Seat     string `json:"role"`
		Model    string `json:"model"`
		Text     string `json:"text"`
		TaskID   string `json:"taskId"`
		StepID   string `json:"stepId"`
	}
	_ = json.Unmarshal(event.Payload, &payload)
	if payload.Function == "" {
		payload.Function = "unknown"
	}
	return unexpressedNote{
		At: event.At, Function: payload.Function, Seat: payload.Seat,
		Model: payload.Model, Text: payload.Text,
		TaskID: payload.TaskID, StepID: payload.StepID,
	}
}
