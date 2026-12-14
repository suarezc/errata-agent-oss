package store

import (
	"database/sql"
	"strings"
	"time"
)

const taskColumns = "id, environment_id, goal, constraints, status, not_before, " +
	"after_task_id, created_at, closed_at"

func scanTask(sc interface{ Scan(...any) error }) (Task, error) {
	var t Task
	var constraints string
	err := sc.Scan(&t.ID, &t.EnvironmentID, &t.Goal, &constraints, &t.Status,
		&t.NotBefore, &t.AfterTaskID, &t.CreatedAt, &t.ClosedAt)
	t.Constraints = parseConstraints(constraints)
	return t, err
}

func parseConstraints(text string) Constraints {
	var c Constraints
	m := parseMap(text)
	if v, ok := m["token_cap"].(float64); ok {
		c.TokenCap = int64(v)
	}
	if v, ok := m["deadline"].(string); ok {
		c.Deadline = v
	}
	if v, ok := m["notes"].(string); ok {
		c.Notes = v
	}
	return c
}

type TaskInput struct {
	Goal        string
	Constraints Constraints

	NotBefore string

	AfterTaskID string

	Status TaskStatus
}

func (s *Store) CreateTask(goal string, constraints Constraints) (Task, error) {
	return s.AddTask(TaskInput{Goal: goal, Constraints: constraints})
}

func (s *Store) AddTask(in TaskInput) (Task, error) {
	id, err := s.nextID(seqTask)
	if err != nil {
		return Task{}, err
	}
	status := in.Status
	if status == "" {
		status = TaskOpen
	}
	task := Task{
		ID:          id,
		Goal:        in.Goal,
		Constraints: in.Constraints,
		Status:      status,
		CreatedAt:   now(),
	}
	if in.NotBefore != "" {
		task.NotBefore = ptr(in.NotBefore)
	}
	if in.AfterTaskID != "" {
		task.AfterTaskID = ptr(in.AfterTaskID)
	}
	if _, err := s.q.Exec(
		`INSERT INTO tasks (id, environment_id, goal, constraints, status, not_before,
		   after_task_id, created_at, closed_at)
		 VALUES (?, NULL, ?, ?, ?, ?, ?, ?, NULL)`,
		task.ID, task.Goal, jsonText(task.Constraints),
		string(task.Status), nullable(in.NotBefore), nullable(in.AfterTaskID),
		task.CreatedAt); err != nil {
		return Task{}, err
	}
	return task, nil
}

func (s *Store) DueTasks(by time.Time) ([]Task, error) {
	return s.tasksWhere("WHERE status = ? AND not_before IS NOT NULL AND not_before <= ?",
		string(TaskScheduled), by.UTC().Format(time.RFC3339))
}

func (s *Store) TasksAfter(taskID string) ([]Task, error) {
	return s.tasksWhere("WHERE status = ? AND after_task_id = ?",
		string(TaskScheduled), taskID)
}

func (s *Store) TasksWaitingAfter() ([]Task, error) {
	return s.tasksWhere("WHERE status = ? AND after_task_id IS NOT NULL",
		string(TaskScheduled))
}

func (s *Store) StartScheduled(id string) (bool, error) {
	result, err := s.q.Exec(
		"UPDATE tasks SET status = ?, closed_at = NULL WHERE id = ? AND status = ?",
		string(TaskOpen), id, string(TaskScheduled))
	if err != nil {
		return false, err
	}
	changed, err := result.RowsAffected()
	return changed > 0, err
}

func (s *Store) GetTask(id string) (Task, error) {
	t, err := scanTask(s.q.QueryRow("SELECT "+taskColumns+" FROM tasks WHERE id = ?", id))
	if err == sql.ErrNoRows {
		return Task{}, notFound("task not found: %s", id)
	}
	return t, err
}

func (s *Store) ListTasks() ([]Task, error) {
	rows, err := s.q.Query("SELECT " + taskColumns + " FROM tasks ORDER BY created_at DESC, id DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) tasksWhere(where string, args ...any) ([]Task, error) {
	rows, err := s.q.Query("SELECT "+taskColumns+" FROM tasks "+where+
		" ORDER BY created_at DESC, id DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Task{}
	for rows.Next() {
		t, err := scanTask(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) SetTaskStatus(id string, status TaskStatus) error {
	if status == TaskOpen || status == TaskScheduled {
		_, err := s.q.Exec("UPDATE tasks SET status = ?, closed_at = NULL WHERE id = ?", string(status), id)
		return err
	}
	_, err := s.q.Exec("UPDATE tasks SET status = ?, closed_at = ? WHERE id = ?", string(status), now(), id)
	return err
}

const EventTaskAmended = "task.amended"

type Amendment struct {
	EventID int64  `json:"eventId"`
	Change  string `json:"change"`
	When    string `json:"when"`
	Via     string `json:"via"`
}

func (s *Store) AmendmentsAfter(taskID string, after int64) ([]Amendment, error) {
	rows, err := s.q.Query(
		"SELECT id, payload FROM events WHERE task_id = ? AND type = ? AND id > ? ORDER BY id ASC",
		taskID, EventTaskAmended, after)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Amendment{}
	for rows.Next() {
		var id int64
		var payload string
		if err := rows.Scan(&id, &payload); err != nil {
			return nil, err
		}
		amendment := Amendment{EventID: id}
		fields := parseMap(payload)
		if v, ok := fields["change"].(string); ok {
			amendment.Change = v
		}
		if v, ok := fields["when"].(string); ok {
			amendment.When = v
		}
		if v, ok := fields["via"].(string); ok {
			amendment.Via = v
		}
		out = append(out, amendment)
	}
	return out, rows.Err()
}

const EventTaskFeedback = "task.feedback"

func (s *Store) FeedbackOnTask(id, text, when, via string) (Task, error) {
	text = strings.TrimSpace(text)
	task, err := s.GetTask(id)
	if err != nil {
		return Task{}, err
	}
	goal := strings.TrimSpace(task.Goal) + "\n\nThe owner said afterwards, " + when + ": " + text
	if err := s.Tx(func(tx *Store) error {
		if _, err := tx.q.Exec("UPDATE tasks SET goal = ? WHERE id = ?", goal, id); err != nil {
			return err
		}
		return tx.Append(EventTaskFeedback, EventIDs{TaskID: id}, map[string]any{
			"taskId": id, "text": text, "when": when, "via": via,
		})
	}); err != nil {
		return Task{}, err
	}
	return s.GetTask(id)
}

func (s *Store) FeedbackOn(taskID string) ([]string, error) {
	rows, err := s.q.Query(
		"SELECT payload FROM events WHERE task_id = ? AND type = ? ORDER BY id ASC",
		taskID, EventTaskFeedback)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var payload string
		if err := rows.Scan(&payload); err != nil {
			return nil, err
		}
		if text, ok := parseMap(payload)["text"].(string); ok && strings.TrimSpace(text) != "" {
			out = append(out, text)
		}
	}
	return out, rows.Err()
}
