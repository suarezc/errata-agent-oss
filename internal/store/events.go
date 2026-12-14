package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const eventColumns = "id, environment_id, standing_id, task_id, step_id, artifact_id, " +
	"type, payload, at, entry_id"

func scanEvent(sc interface{ Scan(...any) error }) (Event, error) {
	var e Event
	var payload string
	err := sc.Scan(&e.ID, &e.EnvironmentID, &e.StandingID, &e.TaskID, &e.StepID,
		&e.ArtifactID, &e.Type, &payload, &e.At, &e.EntryID)
	e.Payload = json.RawMessage(payload)
	return e, err
}

func (s *Store) Append(eventType string, ids EventIDs, payload any) error {
	_, err := s.AppendID(eventType, ids, payload)
	return err
}

func (s *Store) AppendID(eventType string, ids EventIDs, payload any) (int64, error) {
	at := now()
	body := jsonText(payload)
	id, err := s.inserted(
		`INSERT INTO events
		   (environment_id, standing_id, task_id, step_id, artifact_id, type, payload,
		    at, entry_id, observation_id)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		nullable(ids.EnvironmentID), nullable(ids.StandingID), nullable(ids.TaskID),
		nullable(ids.StepID), nullable(ids.ArtifactID), eventType, body, at,
		s.stampEntry(ids), observed(ids.ObservationID))
	if err != nil {
		return 0, err
	}
	switch eventType {
	case MessageEvents.Inbound, MessageEvents.Outbound:
		return id, s.indexMessage(id, eventType, ids.TaskID, body, at)
	case AnswerEvents.Told, AnswerEvents.Said:
		if ids.ArtifactID == "" {
			return id, nil
		}
		a, err := s.GetArtifact(ids.ArtifactID)
		if err != nil || a.Kind != KindAnswer {
			return id, nil
		}
		return id, s.indexArtifact(a)
	}
	return id, nil
}

func (s *Store) stampEntry(ids EventIDs) string {
	if entry := strings.TrimSpace(ids.EntryID); entry != "" {
		return entry
	}
	return s.EntryUnder(ids.TaskID)
}

func (s *Store) EventAt(id int64) (Event, error) {
	event, err := scanEvent(s.q.QueryRow(
		"SELECT "+eventColumns+" FROM events WHERE id = ?", id))
	if err == sql.ErrNoRows {
		return Event{}, notFound("no event is %d", id)
	}
	return event, err
}

func (s *Store) EventsAround(id int64, types []string, before, after int) ([]Event, error) {
	if len(types) == 0 {
		return []Event{}, nil
	}
	marks := make([]string, 0, len(types))
	kinds := []any{}
	for _, eventType := range types {
		marks = append(marks, "?")
		kinds = append(kinds, eventType)
	}
	in := " AND type IN (" + strings.Join(marks, ", ") + ")"
	earlier, err := collectEvents(s.q.Query("SELECT "+eventColumns+
		" FROM events WHERE id < ?"+in+" ORDER BY id DESC LIMIT ?",
		append(append([]any{id}, kinds...), before)...))
	if err != nil {
		return nil, err
	}
	later, err := collectEvents(s.q.Query("SELECT "+eventColumns+
		" FROM events WHERE id > ?"+in+" ORDER BY id ASC LIMIT ?",
		append(append([]any{id}, kinds...), after)...))
	if err != nil {
		return nil, err
	}
	out := make([]Event, 0, len(earlier)+len(later)+1)
	for i := len(earlier) - 1; i >= 0; i-- {
		out = append(out, earlier[i])
	}
	if at, err := s.EventAt(id); err == nil {
		out = append(out, at)
	}
	return append(out, later...), nil
}

func (s *Store) EventsForTask(taskID string) ([]Event, error) {
	rows, err := s.q.Query(
		"SELECT "+eventColumns+" FROM events WHERE task_id = ? ORDER BY id ASC", taskID)
	return collectEvents(rows, err)
}

func (s *Store) EventsForEntry(entryID string) ([]Event, error) {
	entryID = strings.TrimSpace(entryID)
	if entryID == "" {
		return []Event{}, nil
	}
	rows, err := s.q.Query(
		"SELECT "+eventColumns+" FROM events WHERE entry_id = ? ORDER BY id ASC", entryID)
	return collectEvents(rows, err)
}

func (s *Store) EventsForStep(stepID string) ([]Event, error) {
	rows, err := s.q.Query(
		"SELECT "+eventColumns+" FROM events WHERE step_id = ? ORDER BY id ASC", stepID)
	return collectEvents(rows, err)
}

func (s *Store) EventsForStanding(standingID string) ([]Event, error) {
	rows, err := s.q.Query(
		"SELECT "+eventColumns+" FROM events WHERE standing_id = ? ORDER BY id ASC",
		standingID)
	return collectEvents(rows, err)
}

func (s *Store) EventsOfType(eventType string, limit int) ([]Event, error) {
	if limit <= 0 {
		limit = 100
	}
	rows, err := s.q.Query("SELECT "+eventColumns+
		" FROM events WHERE type = ? ORDER BY id DESC LIMIT ?", eventType, limit)
	return collectEvents(rows, err)
}

func (s *Store) FirstEventOfType(taskID, eventType string) (Event, error) {
	event, err := scanEvent(s.q.QueryRow("SELECT "+eventColumns+
		" FROM events WHERE task_id = ? AND type = ? ORDER BY id ASC LIMIT 1",
		taskID, eventType))
	if err == sql.ErrNoRows {
		return Event{}, notFound("no %s event on task %s", eventType, taskID)
	}
	return event, err
}

func (s *Store) TaskEventsOfType(taskID, eventType string) ([]Event, error) {
	rows, err := s.q.Query("SELECT "+eventColumns+
		" FROM events WHERE task_id = ? AND type = ? ORDER BY id ASC", taskID, eventType)
	return collectEvents(rows, err)
}

func (s *Store) ArtifactEventsOfType(artifactID, eventType string) ([]Event, error) {
	rows, err := s.q.Query("SELECT "+eventColumns+
		" FROM events WHERE artifact_id = ? AND type = ? ORDER BY id ASC", artifactID, eventType)
	return collectEvents(rows, err)
}

func (s *Store) EventsOfTypesAfter(after int64, types []string) ([]Event, error) {
	if len(types) == 0 {
		return []Event{}, nil
	}
	args := []any{after}
	marks := make([]string, 0, len(types))
	for _, eventType := range types {
		marks = append(marks, "?")
		args = append(args, eventType)
	}
	rows, err := s.q.Query("SELECT "+eventColumns+" FROM events WHERE id > ? AND type IN ("+
		strings.Join(marks, ", ")+") ORDER BY id ASC", args...)
	return collectEvents(rows, err)
}

func sinceClause(since string, types []string) (string, []any, error) {
	where, args := []string{}, []any{}
	if trimmed := strings.TrimSpace(since); trimmed != "" {
		id, err := strconv.ParseInt(trimmed, 10, 64)
		switch {
		case err == nil:
			where, args = append(where, "id > ?"), append(args, id)
		default:
			at, err := time.Parse(time.RFC3339, trimmed)
			if err != nil {
				return "", nil, fmt.Errorf(
					"since is an event id or an RFC3339 instant, not %q", trimmed)
			}
			where, args = append(where, "at >= ?"), append(args, Stamp(at))
		}
	}
	if len(types) > 0 {
		marks := make([]string, 0, len(types))
		for _, eventType := range types {
			marks = append(marks, "?")
			args = append(args, eventType)
		}
		where = append(where, "type IN ("+strings.Join(marks, ", ")+")")
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	return clause, args, nil
}

func (s *Store) EventsSince(since string, types []string, limit int) ([]Event, error) {
	clause, args, err := sinceClause(since, types)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 100
	}
	args = append(args, limit)
	rows, err := s.q.Query("SELECT "+eventColumns+" FROM events"+clause+
		" ORDER BY id ASC LIMIT ?", args...)
	return collectEvents(rows, err)
}

func (s *Store) CountEventsSince(since string, types []string) (int, error) {
	clause, args, err := sinceClause(since, types)
	if err != nil {
		return 0, err
	}
	var n int
	err = s.q.QueryRow("SELECT COUNT(*) FROM events"+clause, args...).Scan(&n)
	return n, err
}

func (s *Store) LastEventIDBefore(since string) (int64, error) {
	trimmed := strings.TrimSpace(since)
	if trimmed == "" {
		return 0, nil
	}
	if id, err := strconv.ParseInt(trimmed, 10, 64); err == nil {
		return id, nil
	}
	at, err := time.Parse(time.RFC3339, trimmed)
	if err != nil {
		return 0, fmt.Errorf("since is an event id or an RFC3339 instant, not %q", trimmed)
	}
	var id int64
	err = s.q.QueryRow("SELECT COALESCE(MAX(id), 0) FROM events WHERE at < ?",
		Stamp(at)).Scan(&id)
	return id, err
}

func (s *Store) LatestEventID() (int64, error) {
	var id int64
	err := s.q.QueryRow("SELECT COALESCE(MAX(id), 0) FROM events").Scan(&id)
	return id, err
}

func (s *Store) AllEvents() ([]Event, error) {
	rows, err := s.q.Query("SELECT " + eventColumns + " FROM events ORDER BY id ASC")
	return collectEvents(rows, err)
}

func collectEvents(rows *sql.Rows, err error) ([]Event, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		e, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

func observed(id int64) any {
	if id <= 0 {
		return nil
	}
	return id
}

func nullable(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func (s *Store) EventsBetween(from, to string, types []string) ([]Event, error) {
	args := []any{strings.TrimSpace(from), strings.TrimSpace(to)}
	clause := " WHERE at >= ? AND at < ?"
	if len(types) > 0 {
		marks := make([]string, 0, len(types))
		for _, eventType := range types {
			marks = append(marks, "?")
			args = append(args, eventType)
		}
		clause += " AND type IN (" + strings.Join(marks, ", ") + ")"
	}
	rows, err := s.q.Query("SELECT "+eventColumns+" FROM events"+clause+
		" ORDER BY id ASC", args...)
	return collectEvents(rows, err)
}
