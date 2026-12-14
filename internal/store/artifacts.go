package store

import (
	"database/sql"
	"strings"
)

const artifactColumns = "id, task_id, step_id, kind, title, body, meta, entry_id, created_at"

func scanArtifact(sc interface{ Scan(...any) error }) (Artifact, error) {
	var a Artifact
	var meta string
	err := sc.Scan(&a.ID, &a.TaskID, &a.StepID, &a.Kind, &a.Title, &a.Body, &meta,
		&a.EntryID, &a.CreatedAt)
	a.Meta = parseMap(meta)
	return a, err
}

type ArtifactInput struct {
	TaskID string

	EntryID string
	StepID  string
	Kind    ArtifactKind
	Title   string
	Body    string
	Meta    map[string]any
}

func (s *Store) AddArtifact(in ArtifactInput) (Artifact, error) {
	id, err := s.nextID(seqArtifact)
	if err != nil {
		return Artifact{}, err
	}
	a := Artifact{
		ID: id, Kind: in.Kind, Title: in.Title, Body: in.Body,
		Meta: in.Meta, EntryID: strings.TrimSpace(in.EntryID), CreatedAt: now(),
	}
	if a.Meta == nil {
		a.Meta = map[string]any{}
	}
	if in.TaskID != "" {
		a.TaskID = ptr(in.TaskID)
	}
	if in.StepID != "" {
		a.StepID = ptr(in.StepID)
	}
	if _, err := s.q.Exec(
		`INSERT INTO artifacts (id, task_id, step_id, kind, title, body, meta,
		   entry_id, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		a.ID, nullable(in.TaskID), nullable(in.StepID), string(a.Kind), a.Title, a.Body,
		jsonText(a.Meta), a.EntryID, a.CreatedAt); err != nil {
		return Artifact{}, err
	}
	return a, s.indexArtifact(a)
}

func (s *Store) GetArtifact(id string) (Artifact, error) {
	a, err := scanArtifact(s.q.QueryRow("SELECT "+artifactColumns+" FROM artifacts WHERE id = ?", id))
	if err == sql.ErrNoRows {
		return Artifact{}, notFound("artifact not found: %s", id)
	}
	return a, err
}

func (s *Store) ListArtifacts(taskID string) ([]Artifact, error) {
	rows, err := s.q.Query("SELECT "+artifactColumns+
		" FROM artifacts WHERE task_id = ? ORDER BY created_at ASC, id ASC", taskID)
	return collectArtifacts(rows, err)
}

func (s *Store) ListSaid(taskID string) ([]Artifact, error) {
	rows, err := s.q.Query("SELECT "+artifactColumns+
		" FROM artifacts WHERE task_id = ? AND kind IN (?, ?) ORDER BY created_at ASC, id ASC",
		taskID, string(KindAnswer), string(KindMessage))
	return collectArtifacts(rows, err)
}

func (s *Store) ListArtifactsFor(entryID string) ([]Artifact, error) {
	entryID = strings.TrimSpace(entryID)
	if entryID == "" {
		return []Artifact{}, nil
	}
	rows, err := s.q.Query("SELECT "+artifactColumns+
		" FROM artifacts WHERE entry_id = ? ORDER BY created_at ASC, id ASC", entryID)
	return collectArtifacts(rows, err)
}

func (s *Store) ListSources() ([]Artifact, error) {
	rows, err := s.q.Query("SELECT "+artifactColumns+
		" FROM artifacts WHERE task_id IS NULL AND kind = ? ORDER BY created_at ASC, id ASC",
		string(KindSource))
	return collectArtifacts(rows, err)
}

// PageURLs maps each id in ids whose artifact has a stored address to that address.
func (s *Store) PageURLs(ids []string) (map[string]string, error) {
	out := map[string]string{}
	if len(ids) == 0 {
		return out, nil
	}
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.q.Query(`SELECT id, meta FROM artifacts WHERE id IN (?`+
		strings.Repeat(", ?", len(ids)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, meta string
		if err := rows.Scan(&id, &meta); err != nil {
			return nil, err
		}
		if url := PageURL(parseMap(meta)); url != "" {
			out[id] = url
		}
	}
	return out, rows.Err()
}

func (s *Store) SetArtifactMeta(id string, values map[string]any) error {
	a, err := s.GetArtifact(id)
	if err != nil {
		return err
	}
	if a.Meta == nil {
		a.Meta = map[string]any{}
	}
	for key, value := range values {
		a.Meta[key] = value
	}
	if _, err := s.q.Exec("UPDATE artifacts SET meta = ? WHERE id = ?",
		jsonText(a.Meta), id); err != nil {
		return err
	}

	return s.indexArtifact(a)
}

func collectArtifacts(rows *sql.Rows, err error) ([]Artifact, error) {
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Artifact{}
	for rows.Next() {
		a, err := scanArtifact(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

const MetaDeliver = "deliver"

const MetaTold = "told"

const MetaUndelivered = "undelivered"

func Delivered(a Artifact) (int, bool) {
	switch ordinal := a.Meta[MetaDeliver].(type) {
	case int:
		return ordinal, ordinal > 0
	case int64:
		return int(ordinal), ordinal > 0
	case float64:
		return int(ordinal), ordinal > 0
	}
	return 0, false
}
