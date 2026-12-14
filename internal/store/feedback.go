package store

import (
	"database/sql"
	"encoding/json"
	"fmt"
)

const EventFeedbackFiled = "feedback.filed"

// FeedbackReport is one report the agent filed for the people who build it.
type FeedbackReport struct {
	ID     string `json:"id"`
	At     string `json:"at"`
	TaskID string `json:"taskId,omitempty"`
	StepID string `json:"stepId,omitempty"`
	Text   string `json:"text"`
}

// ReadFeedback reads the newest reports in the record at path, opening the
// file read-only so a running server's record is safe to read.
func ReadFeedback(path string, limit int) ([]FeedbackReport, error) {
	db, err := sql.Open("sqlite", readOnlyDSN(path))
	if err != nil {
		return nil, err
	}
	defer db.Close()
	rows, err := db.Query(`SELECT id, at, COALESCE(task_id, ''), COALESCE(step_id, ''), payload
		FROM events WHERE type = ? ORDER BY id DESC LIMIT ?`, EventFeedbackFiled, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []FeedbackReport{}
	for rows.Next() {
		var id int64
		var report FeedbackReport
		var payload string
		if err := rows.Scan(&id, &report.At, &report.TaskID, &report.StepID, &payload); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(payload), &report)
		report.ID = FeedbackID(id)
		out = append(out, report)
	}
	return out, rows.Err()
}

func FeedbackID(eventID int64) string { return fmt.Sprintf("feedback-%d", eventID) }
