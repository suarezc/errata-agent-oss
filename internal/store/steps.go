package store

import (
	"database/sql"
	"os"
	"strings"
	"time"

	"errata-agent/internal/turnlog"
)

const stepColumns = "id, task_id, kind, title, brief, inputs, depends, consequential, " +
	"moment, status, summary, result_detail, proposal_id, log_path, meta, " +
	"model_calls, tool_calls, actions, " +
	"input_tokens, output_tokens, cache_read_tokens, wall_ms, " +
	"entry_id, claimed_at, finished_at, created_at"

func scanStep(sc interface{ Scan(...any) error }) (Step, error) {
	var s Step
	var inputs, depends, meta string
	var proposalID *string
	err := sc.Scan(&s.ID, &s.TaskID, &s.Kind, &s.Title, &s.Brief, &inputs, &depends,
		&s.Consequential, &s.Moment, &s.Status, &s.Summary, &s.ResultDetail, &proposalID,
		&s.LogPath, &meta, &s.Usage.ModelCalls, &s.Usage.ToolCalls, &s.Usage.Actions,
		&s.Usage.InputTokens, &s.Usage.OutputTokens, &s.Usage.CacheReadTokens, &s.Usage.WallMs,
		&s.EntryID, &s.ClaimedAt, &s.FinishedAt, &s.CreatedAt)
	s.Inputs = parseList(inputs)
	s.Depends = parseList(depends)
	s.Meta = parseMap(meta)
	if proposalID != nil {
		s.ProposalID = *proposalID
	}
	return s, err
}

type StepInput struct {
	TaskID string

	EntryID       string
	Kind          StepKind
	Title         string
	Brief         string
	Inputs        []string
	Depends       []string
	Consequential bool

	Meta map[string]any
}

func (s *Store) AddStep(in StepInput) (Step, error) {
	id, err := s.nextID(seqStep)
	if err != nil {
		return Step{}, err
	}
	step := Step{
		ID: id, TaskID: in.TaskID, Kind: in.Kind, Title: in.Title,
		Brief: in.Brief, Inputs: in.Inputs, Depends: in.Depends,
		Consequential: in.Consequential, Status: StepPending,
		EntryID: strings.TrimSpace(in.EntryID), Meta: in.Meta, CreatedAt: now(),
	}
	if step.Meta == nil {
		step.Meta = map[string]any{}
	}
	if step.Inputs == nil {
		step.Inputs = []string{}
	}
	if step.Depends == nil {
		step.Depends = []string{}
	}
	step.LogPath = turnlog.StepPath(step.TaskID, step.ID)
	_, err = s.q.Exec(
		`INSERT INTO steps (id, task_id, kind, title, brief, inputs, depends, consequential,
		   moment, status, summary, result_detail, proposal_id, log_path, meta, entry_id,
		   claimed_at, finished_at, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', '', ?, ?, ?, ?, NULL, NULL, ?)`,
		step.ID, step.TaskID, string(step.Kind), step.Title, step.Brief,
		jsonList(step.Inputs), jsonList(step.Depends), flag(step.Consequential),

		nil, string(step.Status), nullable(step.ProposalID), step.LogPath,
		jsonText(step.Meta), step.EntryID, step.CreatedAt)
	return step, err
}

func (s *Store) GetStep(id string) (Step, error) {
	step, err := scanStep(s.q.QueryRow("SELECT "+stepColumns+" FROM steps WHERE id = ?", id))
	if err == sql.ErrNoRows {
		return Step{}, notFound("step not found: %s", id)
	}
	return step, err
}

func (s *Store) ListSteps(taskID string) ([]Step, error) {
	rows, err := s.q.Query("SELECT "+stepColumns+
		" FROM steps WHERE task_id = ? ORDER BY created_at ASC, id ASC", taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		step, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, step)
	}
	return out, rows.Err()
}

func (s *Store) ListStepsFor(entryID string) ([]Step, error) {
	entryID = strings.TrimSpace(entryID)
	if entryID == "" {
		return []Step{}, nil
	}
	rows, err := s.q.Query("SELECT "+stepColumns+
		" FROM steps WHERE entry_id = ? ORDER BY created_at ASC, id ASC", entryID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		step, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, step)
	}
	return out, rows.Err()
}

func (s *Store) DueSteps(now time.Time, lead time.Duration) ([]Step, error) {
	stamp := func(at time.Time) string { return at.UTC().Format(time.RFC3339) }
	rows, err := s.q.Query("SELECT "+stepColumns+
		" FROM steps WHERE status = ? AND moment IS NOT NULL"+
		"   AND ((consequential = 1 AND moment <= ?) OR (consequential = 0 AND moment <= ?))"+
		" ORDER BY moment ASC, created_at ASC, id ASC",
		string(StepPending), stamp(now.Add(lead)), stamp(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		step, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, step)
	}
	return out, rows.Err()
}

func (s *Store) KeptSteps() ([]Step, error) {
	rows, err := s.q.Query("SELECT " + stepColumns +
		` FROM steps WHERE meta LIKE '%"keptUntil"%' ORDER BY created_at ASC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		step, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		if kept, _ := step.Meta["keptUntil"].(string); kept == "" {
			continue
		}
		out = append(out, step)
	}
	return out, rows.Err()
}

func (s *Store) WaitingSteps() ([]Step, error) {
	rows, err := s.q.Query("SELECT "+stepColumns+
		" FROM steps WHERE status = ? ORDER BY created_at ASC, id ASC", string(StepWaiting))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		step, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, step)
	}
	return out, rows.Err()
}

func (s *Store) ClaimStep(id string) (bool, error) {
	result, err := s.q.Exec(
		"UPDATE steps SET status = ?, claimed_at = COALESCE(claimed_at, ?) WHERE id = ? AND status = ?",
		string(StepClaimed), now(), id, string(StepPending))
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) FinishStep(id string, status StepStatus, summary, detail string) error {
	at := now()
	if _, err := s.q.Exec(
		`UPDATE steps SET status = ?, summary = ?, result_detail = ?, finished_at = ?
		 WHERE id = ?`,
		string(status), summary, detail, at, id); err != nil {
		return err
	}
	step, err := s.GetStep(id)
	if err != nil {
		return err
	}
	return s.indexStep(step.ID, step.TaskID, step.Title, summary, at)
}

const MetaParkedAt = "parkedAt"

const EnvParkExpiry = "ERRATA_AGENT_PARK_EXPIRY"

const DefaultParkExpiry = 24 * time.Hour

// ParkExpiry is how long a park stands before it is retired.
func ParkExpiry() time.Duration {
	if raw := strings.TrimSpace(os.Getenv(EnvParkExpiry)); raw != "" {
		if window, err := time.ParseDuration(raw); err == nil && window > 0 {
			return window
		}
	}
	return DefaultParkExpiry
}

func (s *Store) ParkStep(id, summary string, at time.Time) (bool, error) {
	if err := s.SetStepMeta(id, map[string]any{
		MetaParkedAt: at.UTC().Format(time.RFC3339),
	}); err != nil {
		return false, err
	}
	result, err := s.q.Exec(
		`UPDATE steps SET status = ?, summary = ? WHERE id = ? AND status = ?`,
		string(StepParked), summary, id, string(StepClaimed))
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	if err != nil || n != 1 {
		return false, err
	}
	step, err := s.GetStep(id)
	if err != nil {
		return true, err
	}
	return true, s.indexStep(step.ID, step.TaskID, step.Title, summary, now())
}

func ParkedAt(step Step) (time.Time, bool) {
	if step.Status != StepParked {
		return time.Time{}, false
	}
	raw, _ := step.Meta[MetaParkedAt].(string)
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return time.Time{}, false
	}
	return at, true
}

func (s *Store) ParkedSteps() ([]Step, error) {
	rows, err := s.q.Query("SELECT "+stepColumns+
		" FROM steps WHERE status = ? ORDER BY created_at ASC, id ASC", string(StepParked))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		step, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, step)
	}
	return out, rows.Err()
}

func (s *Store) RetireStep(id, detail string) (bool, error) {
	result, err := s.q.Exec(
		`UPDATE steps SET status = ?, result_detail = ?, finished_at = ?
		 WHERE id = ? AND status = ?`,
		string(StepDone), detail, now(), id, string(StepParked))
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) DismissStep(id, detail string) (bool, error) {
	result, err := s.q.Exec(
		`UPDATE steps SET status = ?, result_detail = ?, finished_at = ?
		 WHERE id = ? AND status IN (?, ?)`,
		string(StepDone), detail, now(), id,
		string(StepClaimed), string(StepParked))
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) RetryStep(id, brief string) error {
	_, err := s.q.Exec(
		`UPDATE steps SET status = ?, brief = ?, claimed_at = NULL, finished_at = NULL
		 WHERE id = ? AND status <> ?`,
		string(StepPending), brief, id, string(StepClaimed))
	return err
}

func (s *Store) StrandStep(id, why string) error {
	_, err := s.q.Exec(
		`UPDATE steps SET status = ?, finished_at = ?, summary = ?
		 WHERE id = ? AND status = ?`,
		string(StepFailed), now(), why, id, string(StepClaimed))
	return err
}

func (s *Store) ClaimedSteps() ([]Step, error) {
	rows, err := s.q.Query("SELECT "+stepColumns+
		" FROM steps WHERE status = ? ORDER BY created_at ASC, id ASC",
		string(StepClaimed))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Step{}
	for rows.Next() {
		step, err := scanStep(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, step)
	}
	return out, rows.Err()
}

func (s *Store) SkipPendingSteps(taskID string) (int, error) {
	result, err := s.q.Exec(
		"UPDATE steps SET status = ?, finished_at = ? WHERE task_id = ? AND status = ?",
		string(StepSkipped), now(), taskID, string(StepPending))
	if err != nil {
		return 0, err
	}
	n, err := result.RowsAffected()
	return int(n), err
}

func (s *Store) ReopenStep(id string, from ...StepStatus) (bool, error) {
	if len(from) == 0 {
		return false, nil
	}
	holes := make([]string, 0, len(from))
	args := []any{string(StepPending), id}
	for _, status := range from {
		holes = append(holes, "?")
		args = append(args, string(status))
	}

	result, err := s.q.Exec(
		`UPDATE steps SET status = ?, finished_at = NULL
		 WHERE id = ? AND status IN (`+strings.Join(holes, ", ")+`)`, args...)
	if err != nil {
		return false, err
	}
	n, err := result.RowsAffected()
	return n == 1, err
}

func (s *Store) SetStepMeta(id string, values map[string]any) error {
	step, err := s.GetStep(id)
	if err != nil {
		return err
	}
	if step.Meta == nil {
		step.Meta = map[string]any{}
	}
	for key, value := range values {
		step.Meta[key] = value
	}
	_, err = s.q.Exec("UPDATE steps SET meta = ? WHERE id = ?", jsonText(step.Meta), id)
	return err
}

func (s *Store) SetStepLog(id, path string) error {
	_, err := s.q.Exec("UPDATE steps SET log_path = ? WHERE id = ?", path, id)
	return err
}

func (s *Store) SetStepDepends(id string, depends []string) error {
	_, err := s.q.Exec("UPDATE steps SET depends = ? WHERE id = ?", jsonList(depends), id)
	return err
}
