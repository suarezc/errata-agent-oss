package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strings"
)

const (
	NoteWorked = "worked"

	NoteWalled = "walled"

	NoteShell = "shell"

	NoteSignIn = "sign_in"

	NoteRedirect = "redirect"

	NoteRefused = "refused"

	NoteExpired = "expired"

	NoteDelisted = "delisted"

	NoteOther = "other"
)

const (
	NoteByCode = "code"

	NoteByWriter = "record"
)

type Note struct {
	ID   string `json:"id"`
	Host string `json:"host"`

	TaskType string `json:"taskType"`
	Outcome  string `json:"outcome"`
	Body     string `json:"body"`
	By       string `json:"by"`

	Seen       int     `json:"seen"`
	TaskID     *string `json:"taskId,omitempty"`
	StepID     *string `json:"stepId,omitempty"`
	ArtifactID *string `json:"artifactId,omitempty"`
	CreatedAt  string  `json:"createdAt"`
	At         string  `json:"at"`
}

type NoteInput struct {
	Host       string
	TaskType   string
	Outcome    string
	Body       string
	By         string
	TaskID     string
	StepID     string
	ArtifactID string
}

func NoteHost(address string) string {
	raw := strings.TrimSpace(strings.ToLower(address))
	if raw == "" {
		return ""
	}
	if strings.Contains(raw, "//") {
		if parsed, err := url.Parse(raw); err == nil && parsed.Hostname() != "" {
			raw = parsed.Hostname()
		}
	}
	raw = strings.TrimPrefix(raw, "www.")
	raw = strings.Trim(strings.SplitN(raw, "/", 2)[0], ".")
	if raw == "" || !strings.Contains(raw, ".") {
		return raw
	}
	labels := strings.Split(raw, ".")

	if isNumeric(labels) {
		return raw
	}
	keep := 2
	if n := len(labels); n >= 3 && len(labels[n-1]) <= 2 && len(labels[n-2]) <= 3 {
		keep = 3
	}
	if len(labels) <= keep {
		return raw
	}
	return strings.Join(labels[len(labels)-keep:], ".")
}

func isNumeric(labels []string) bool {
	for _, label := range labels {
		if label == "" {
			return false
		}
		for _, r := range label {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

func (s *Store) NoteBody(text string) (string, error) {
	body := strings.TrimSpace(text)
	if body == "" {
		return "", errors.New("a note needs something in it")
	}
	return body, nil
}

func (s *Store) WriteNote(in NoteInput) (Note, error) {
	host := NoteHost(in.Host)
	if host == "" {
		return Note{}, errors.New("a note needs the site it is about")
	}
	body, err := s.NoteBody(in.Body)
	if err != nil {
		return Note{}, err
	}
	taskType := strings.ToLower(strings.TrimSpace(in.TaskType))
	if taskType == "" {
		taskType = "read"
	}
	outcome := strings.ToLower(strings.TrimSpace(in.Outcome))
	if outcome == "" {
		outcome = NoteOther
	}
	by := strings.TrimSpace(in.By)
	if by == "" {
		by = NoteByCode
	}
	stamp := now()

	note := Note{}
	err = s.Tx(func(tx *Store) error {
		fresh, err := tx.nextID(seqNote)
		if err != nil {
			return err
		}
		if _, err := tx.q.Exec(
			`INSERT INTO notes (id, host, task_type, outcome, body, by_who, seen,
			   task_id, step_id, artifact_id, created_at, at)
			 VALUES (?, ?, ?, ?, ?, ?, 1, ?, ?, ?, ?, ?)`,
			fresh, host, taskType, outcome, body, by,
			nullable(in.TaskID), nullable(in.StepID), nullable(in.ArtifactID),
			stamp, stamp); err != nil {
			return err
		}
		note = Note{ID: fresh, Host: host, TaskType: taskType, Outcome: outcome,
			Body: body, By: by, Seen: 1, CreatedAt: stamp, At: stamp}
		if in.TaskID != "" {
			note.TaskID = ptr(in.TaskID)
		}
		if in.StepID != "" {
			note.StepID = ptr(in.StepID)
		}
		return nil
	})
	if err != nil {
		return Note{}, err
	}
	return note, nil
}

func (s *Store) NotesFor(host string, n int) ([]Note, error) {
	key := NoteHost(host)
	if key == "" {
		return nil, nil
	}
	query := `SELECT id, host, task_type, outcome, body, by_who, seen, task_id, step_id,
		   artifact_id, created_at, at
		 FROM notes WHERE host = ? ORDER BY at DESC, id DESC`
	args := []any{key}
	if n > 0 {
		query += ` LIMIT ?`
		args = append(args, n)
	}
	rows, err := s.q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanNotes(rows)
}

const NotesPerHost = 6

func (s *Store) AllNotes() ([]Note, error) {
	rows, err := s.q.Query(
		`SELECT id, host, task_type, outcome, body, by_who, seen, task_id, step_id,
		   artifact_id, created_at, at
		 FROM notes ORDER BY host, at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	notes, err := scanNotes(rows)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(notes, func(i, j int) bool {
		if notes[i].Host != notes[j].Host {
			return notes[i].Host < notes[j].Host
		}
		return notes[i].At > notes[j].At
	})
	return notes, nil
}

func scanNotes(rows *sql.Rows) ([]Note, error) {
	out := []Note{}
	for rows.Next() {
		var note Note
		if err := rows.Scan(&note.ID, &note.Host, &note.TaskType, &note.Outcome,
			&note.Body, &note.By, &note.Seen, &note.TaskID, &note.StepID,
			&note.ArtifactID, &note.CreatedAt, &note.At); err != nil {
			return nil, err
		}
		out = append(out, note)
	}
	return out, rows.Err()
}

func (n Note) Line() string {
	return fmt.Sprintf("%s · %s · %s — %s", n.Host, n.TaskType, n.Outcome, n.Body)
}
