package store

import (
	"encoding/json"

	"errata-agent/internal/turnlog"
)

type Usage struct {
	ModelCalls int `json:"modelCalls"`
	ToolCalls  int `json:"toolCalls"`

	Actions         int   `json:"actions"`
	InputTokens     int   `json:"inputTokens"`
	OutputTokens    int   `json:"outputTokens"`
	CacheReadTokens int   `json:"cacheReadTokens"`
	WallMs          int64 `json:"wallMs"`
}

func (u *Usage) Add(other Usage) {
	u.ModelCalls += other.ModelCalls
	u.ToolCalls += other.ToolCalls
	u.Actions += other.Actions
	u.InputTokens += other.InputTokens
	u.OutputTokens += other.OutputTokens
	u.CacheReadTokens += other.CacheReadTokens
	u.WallMs += other.WallMs
}

func (u Usage) Acts() int { return u.ToolCalls + u.Actions }

func (u Usage) Tokens() int64 {
	return int64(u.InputTokens) + int64(u.OutputTokens)
}

func (u Usage) Empty() bool { return u == Usage{} }

func UsageOfTurn(turn turnlog.Turn) Usage {
	out := Usage{WallMs: turn.DurationMs}
	switch {
	case turn.Kind == turnlog.KindTool:
		out.ToolCalls++
	case turn.Kind == turnlog.KindAction:
		out.Actions++
	default:
		out.ModelCalls++
	}

	if turn.Usage != nil {
		var tokens struct {
			InputTokens     int
			OutputTokens    int
			CacheReadTokens int
		}
		if raw, err := json.Marshal(turn.Usage); err == nil {
			if err := json.Unmarshal(raw, &tokens); err == nil {
				out.InputTokens = tokens.InputTokens
				out.OutputTokens = tokens.OutputTokens
				out.CacheReadTokens = tokens.CacheReadTokens
			}
		}
	}
	return out
}

func UsageOfTurns(turns []turnlog.Turn) Usage {
	var out Usage
	for _, turn := range turns {
		out.Add(UsageOfTurn(turn))
	}
	return out
}

func (s *Store) AddStepUsage(id string, u Usage) error {
	if id == "" || u.Empty() {
		return nil
	}
	_, err := s.q.Exec(
		`UPDATE steps SET model_calls = model_calls + ?,
		   tool_calls = tool_calls + ?, actions = actions + ?,
		   input_tokens = input_tokens + ?, output_tokens = output_tokens + ?,
		   cache_read_tokens = cache_read_tokens + ?, wall_ms = wall_ms + ?
		 WHERE id = ?`,
		u.ModelCalls, u.ToolCalls, u.Actions,
		u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.WallMs, id)
	return err
}

type SpendRow struct {
	Day   string `json:"day"`
	Role  string `json:"role"`
	Model string `json:"model"`

	Calls        int `json:"calls"`
	InputTokens  int `json:"inputTokens"`
	CachedTokens int `json:"cachedTokens"`
	OutputTokens int `json:"outputTokens"`
}

func (s *Store) SpendByDay(eventType, since, until string) ([]SpendRow, error) {
	rows, err := s.q.Query(
		`SELECT substr(at, 1, 10) AS day,
		    COALESCE(json_extract(payload, '$.role'), '') AS role,
		    COALESCE(json_extract(payload, '$.model'), '') AS model,
		    COUNT(*),
		    COALESCE(SUM(CAST(json_extract(payload, '$.inputTokens') AS INTEGER)), 0),
		    COALESCE(SUM(CAST(json_extract(payload, '$.cachedTokens') AS INTEGER)), 0),
		    COALESCE(SUM(CAST(json_extract(payload, '$.outputTokens') AS INTEGER)), 0)
		  FROM events
		  WHERE type = ?
		    AND (? = '' OR at >= ?) AND (? = '' OR at <= ?)
		  GROUP BY day, role, model
		  ORDER BY day DESC, role`,
		eventType, since, since, until, until)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SpendRow{}
	for rows.Next() {
		var row SpendRow
		if err := rows.Scan(&row.Day, &row.Role, &row.Model, &row.Calls,
			&row.InputTokens, &row.CachedTokens, &row.OutputTokens); err != nil {
			return nil, err
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

// TaskSpend sums the tokens and the model calls of every step of a task.
func (s *Store) TaskSpend(taskID string) (tokens, calls int64, err error) {
	err = s.q.QueryRow(
		`SELECT COALESCE(SUM(input_tokens + output_tokens), 0), COALESCE(SUM(model_calls), 0)
		   FROM steps WHERE task_id = ?`, taskID).Scan(&tokens, &calls)
	return tokens, calls, err
}

func (s *Store) TaskTokens(taskID string) (int64, error) {
	var input, output int64
	err := s.q.QueryRow(
		`SELECT COALESCE(SUM(input_tokens), 0), COALESCE(SUM(output_tokens), 0)
		   FROM steps WHERE task_id = ?`,
		taskID).Scan(&input, &output)
	return input + output, err
}
