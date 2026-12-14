package store

import (
	"database/sql"
	"fmt"
	"strings"
	"time"
)

type WakeKind string

const (
	WakeCadence WakeKind = "cadence"

	WakeClock WakeKind = "clock"

	WakeExact WakeKind = "exact"
)

type Wake struct {
	ID   string   `json:"id"`
	Kind WakeKind `json:"kind"`

	At string `json:"at"`

	Every string `json:"every"`

	ThresholdMin int `json:"thresholdMin"`

	Prompt string `json:"prompt"`

	Trigger string `json:"trigger"`

	TaskID    string `json:"taskId,omitempty"`
	EntryID   string `json:"entryId,omitempty"`
	CreatedAt string `json:"createdAt"`
	LastFired string `json:"lastFired,omitempty"`

	Ended string `json:"ended,omitempty"`

	// Watch is the thing a watch reads. A wake without one is a plain wake.
	Watch       string `json:"watch,omitempty"`
	Deliverable string `json:"deliverable,omitempty"`
	Stop        string `json:"stop,omitempty"`

	Verdict  string `json:"verdict,omitempty"`
	JudgedAt string `json:"judgedAt,omitempty"`
	Falses   int    `json:"falses,omitempty"`

	Held string `json:"held,omitempty"`
}

func (w Wake) Standing() bool { return w.Ended == "" }

func (w Wake) Watching() bool { return w.Watch != "" }

const (
	VerdictTrue       = "true"
	VerdictFalse      = "false"
	VerdictUnreadable = "unreadable"
)

// StepMetaWatch is the step meta key naming the watch a watcher ran for.
const StepMetaWatch = "watch"

type WakeInput struct {
	Kind         WakeKind
	At           time.Time
	Every        string
	ThresholdMin int
	Prompt       string
	Trigger      string
	TaskID       string
	EntryID      string

	Watch       string
	Deliverable string
	Stop        string
}

const wakeColumns = "id, kind, at, every, threshold_min, prompt, trigger, task_id, " +
	"created_at, last_fired, ended, watch, deliverable, stop, verdict, judged_at, " +
	"falses, held, entry_id"

func scanWake(sc interface{ Scan(...any) error }) (Wake, error) {
	var w Wake
	err := sc.Scan(&w.ID, &w.Kind, &w.At, &w.Every, &w.ThresholdMin, &w.Prompt,
		&w.Trigger, &w.TaskID, &w.CreatedAt, &w.LastFired, &w.Ended,
		&w.Watch, &w.Deliverable, &w.Stop, &w.Verdict, &w.JudgedAt, &w.Falses, &w.Held,
		&w.EntryID)
	return w, err
}

func (s *Store) AddWake(in WakeInput) (Wake, error) {
	if strings.TrimSpace(in.Prompt) == "" {
		return Wake{}, fmt.Errorf("a wake needs a prompt: what the woken turn is for")
	}
	if in.At.IsZero() {
		return Wake{}, fmt.Errorf("a wake needs a moment to fire at")
	}
	id, err := s.nextID(seqWake)
	if err != nil {
		return Wake{}, err
	}
	w := Wake{
		ID: id, Kind: in.Kind, At: Stamp(in.At), Every: strings.TrimSpace(in.Every),
		ThresholdMin: in.ThresholdMin, Prompt: strings.TrimSpace(in.Prompt),
		Trigger: strings.TrimSpace(in.Trigger), TaskID: strings.TrimSpace(in.TaskID),
		EntryID: strings.TrimSpace(in.EntryID), CreatedAt: now(), Watch: strings.TrimSpace(in.Watch),
		Deliverable: strings.TrimSpace(in.Deliverable), Stop: strings.TrimSpace(in.Stop),
	}
	_, err = s.q.Exec(`INSERT INTO wakes (`+wakeColumns+`)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		w.ID, string(w.Kind), w.At, w.Every, w.ThresholdMin, w.Prompt, w.Trigger,
		w.TaskID, w.CreatedAt, "", "", w.Watch, w.Deliverable, w.Stop, "", "", 0, "",
		w.EntryID)
	return w, err
}

func (s *Store) GetWake(id string) (Wake, error) {
	w, err := scanWake(s.q.QueryRow(
		"SELECT "+wakeColumns+" FROM wakes WHERE id = ?", strings.TrimSpace(id)))
	if err == sql.ErrNoRows {
		return Wake{}, notFound("no wake %q", id)
	}
	return w, err
}

func (s *Store) StandingWakes() ([]Wake, error) {
	return s.wakes("SELECT " + wakeColumns + " FROM wakes WHERE ended = ''" +
		" ORDER BY at ASC, id ASC")
}

func (s *Store) StandingWakesFor(entryID string) ([]Wake, error) {
	return s.wakes("SELECT "+wakeColumns+" FROM wakes WHERE ended = '' AND entry_id = ?"+
		" ORDER BY at ASC, id ASC", strings.TrimSpace(entryID))
}

func (s *Store) DueWakes(at time.Time) ([]Wake, error) {
	return s.wakes("SELECT "+wakeColumns+" FROM wakes WHERE ended = '' AND at <= ?"+
		" ORDER BY at ASC, id ASC", Stamp(at))
}

func (s *Store) wakes(query string, args ...any) ([]Wake, error) {
	rows, err := s.q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Wake{}
	for rows.Next() {
		w, err := scanWake(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, w)
	}
	return out, rows.Err()
}

func (s *Store) FireWake(id string, was, next time.Time) (bool, error) {
	at, ended := Stamp(next), ""
	if next.IsZero() {

		at, ended = Stamp(was), now()
	}
	result, err := s.q.Exec(
		`UPDATE wakes SET at = ?, last_fired = ?, ended = ?
		   WHERE id = ? AND ended = '' AND at = ?`,
		at, now(), ended, strings.TrimSpace(id), Stamp(was))
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) EndWake(id string) (Wake, error) {
	w, err := s.GetWake(id)
	if err != nil {
		return Wake{}, err
	}
	if !w.Standing() {
		return w, fmt.Errorf("%s ended %s", w.ID, w.Ended)
	}
	w.Ended = now()
	_, err = s.q.Exec("UPDATE wakes SET ended = ? WHERE id = ?", w.Ended, w.ID)
	return w, err
}

// JudgeWake writes a watch's last verdict. A false verdict adds one to falses
// and any other verdict sets it back to zero.
func (s *Store) JudgeWake(id, verdict string, at time.Time) (Wake, error) {
	_, err := s.q.Exec(`UPDATE wakes SET verdict = ?, judged_at = ?,
		falses = CASE WHEN ? = ? THEN falses + 1 ELSE 0 END WHERE id = ?`,
		verdict, Stamp(at), verdict, VerdictFalse, strings.TrimSpace(id))
	if err != nil {
		return Wake{}, err
	}
	return s.GetWake(id)
}

func (s *Store) HoldWake(id, held string) error {
	_, err := s.q.Exec("UPDATE wakes SET held = ? WHERE id = ?", held, strings.TrimSpace(id))
	return err
}

// HeldWakes are the wakes with a delivery waiting, ended ones included: a
// one-shot watch ends on the fire that held its delivery.
func (s *Store) HeldWakes() ([]Wake, error) {
	return s.wakes("SELECT " + wakeColumns + " FROM wakes WHERE held != ''" +
		" ORDER BY judged_at ASC, id ASC")
}

// TakeHeld clears a held delivery. The clearing is the claim: of two ticks,
// only one takes it.
func (s *Store) TakeHeld(id, held string) (bool, error) {
	result, err := s.q.Exec("UPDATE wakes SET held = '' WHERE id = ? AND held = ?",
		strings.TrimSpace(id), held)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

// WatchArtifacts are the artifacts the watchers of one watch wrote, newest
// first, at most limit of them.
func (s *Store) WatchArtifacts(wakeID string, limit int) ([]Artifact, error) {
	rows, err := s.q.Query("SELECT "+artifactColumns+` FROM artifacts
		WHERE step_id IN (SELECT id FROM steps WHERE json_valid(meta)
		                    AND json_extract(meta, '$.`+StepMetaWatch+`') = ?)
		ORDER BY created_at DESC, id DESC LIMIT ?`, strings.TrimSpace(wakeID), limit)
	return collectArtifacts(rows, err)
}
