package store

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"errata-agent/internal/turnlog"
)

const TranscriptTextCap = 8 << 10

const TranscriptCandidates = 200

type TranscriptHit struct {
	Log string

	N int

	TaskID string
	StepID string

	At string

	Kind string

	Seat string

	Tool string

	Text  string
	score float64
}

func transcriptText(turn turnlog.Turn) string {
	switch turn.Kind {
	case turnlog.KindModel:
		return cut(turn.RawReply)
	case turnlog.KindTool, turnlog.KindAction, turnlog.KindAmend:
		return cut(joined(turn.ToolName, turn.ToolInput, turn.ToolOutput))
	default:

		return cut(joined(turn.ToolName, turn.ToolInput, turn.ToolOutput, turn.RawReply))
	}
}

func joined(pieces ...string) string {
	kept := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		if piece = strings.TrimSpace(piece); piece != "" {
			kept = append(kept, piece)
		}
	}
	return strings.Join(kept, " ")
}

func cut(text string) string {
	text = strings.TrimSpace(text)
	if len(text) <= TranscriptTextCap {
		return text
	}
	end := TranscriptTextCap
	for end > 0 && !utf8.RuneStart(text[end]) {
		end--
	}
	return strings.TrimSpace(text[:end]) + "…"
}

func (s *Store) IndexTurn(relPath string, turn turnlog.Turn) error {
	if strings.TrimSpace(relPath) == "" || turn.N <= 0 {
		return nil
	}
	text := transcriptText(turn)
	if text == "" {

		return nil
	}
	taskID, stepID := turnlog.IDsOf(relPath)
	return s.insertTranscript(relPath, turn, taskID, stepID, text)
}

func (s *Store) insertTranscript(relPath string, turn turnlog.Turn,
	taskID, stepID, text string) error {
	id, written, err := s.insertedIf(
		`INSERT INTO transcript_lines
		   (log, n, task_id, step_id, at, kind, role, tool, text)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?) ON CONFLICT DO NOTHING`,
		filepath.ToSlash(relPath), turn.N, taskID, stepID, turn.At,
		turn.Kind, turn.Seat, turn.ToolName, text)
	if err != nil || !written {
		return err
	}
	_, err = s.q.Exec("INSERT INTO transcript_fts(rowid, text) VALUES (?, ?)", id, text)
	return err
}

const EventTranscriptNotIndexed = "transcript.not_indexed"

func (s *Store) IndexTurnOrEvent(relPath string, turn turnlog.Turn, ids EventIDs) {
	if err := s.IndexTurn(relPath, turn); err != nil {
		_ = s.Append(EventTranscriptNotIndexed, ids, map[string]any{
			"log": filepath.ToSlash(relPath), "n": turn.N,
			"kind": turn.Kind, "detail": err.Error(),
		})
	}
}

func (s *Store) SearchTranscripts(words []string, taskID, stepID string,
	limit int) ([]TranscriptHit, error) {
	match := matchExpression(words)
	if match == "" {
		return nil, nil
	}
	if limit <= 0 || limit > TranscriptCandidates {
		limit = TranscriptCandidates
	}
	query := `SELECT l.log, l.n, l.task_id, l.step_id, l.at, l.kind, l.role, l.tool,
	                 l.text, bm25(transcript_fts)
	          FROM transcript_fts
	          JOIN transcript_lines l ON l.id = transcript_fts.rowid
	          WHERE transcript_fts MATCH ?`
	args := []any{match}
	if taskID = strings.TrimSpace(taskID); taskID != "" {
		query += " AND l.task_id = ?"
		args = append(args, taskID)
	}
	if stepID = strings.TrimSpace(stepID); stepID != "" {
		query += " AND l.step_id = ?"
		args = append(args, stepID)
	}
	query += " ORDER BY bm25(transcript_fts), l.id LIMIT ?"
	rows, err := s.q.Query(query, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TranscriptHit{}
	for rows.Next() {
		var hit TranscriptHit
		if err := rows.Scan(&hit.Log, &hit.N, &hit.TaskID, &hit.StepID, &hit.At,
			&hit.Kind, &hit.Seat, &hit.Tool, &hit.Text, &hit.score); err != nil {
			return nil, err
		}
		out = append(out, hit)
	}
	return out, rows.Err()
}

const TranscriptIndexBuilt = "transcript_index_built"

const TranscriptIndexVersion = "1"

type TranscriptsIndexed struct {
	Logs    int `json:"logs"`
	Lines   int `json:"lines"`
	Skipped int `json:"skipped"`
}

func (s *Store) BackfillTranscripts() (TranscriptsIndexed, error) {
	var done TranscriptsIndexed
	logs, err := transcriptLogs(s.dir)
	if err != nil {
		return done, err
	}
	for _, log := range logs {
		lines, skipped := lenientTurns(s.dir, log)
		if len(lines) == 0 && skipped == 0 {
			continue
		}
		done.Logs++
		done.Skipped += skipped

		taskID, stepID := turnlog.IDsOf(log)
		taskID, stepID = s.ResolveID(taskID), s.ResolveID(stepID)
		err := s.Tx(func(tx *Store) error {
			for _, turn := range lines {
				text := transcriptText(turn)
				if turn.N <= 0 || text == "" {
					continue
				}
				if err := tx.insertTranscript(log, turn, taskID, stepID, text); err != nil {
					return err
				}
				done.Lines++
			}
			return nil
		})
		if err != nil {
			return done, err
		}
	}

	if _, err := s.q.Exec("INSERT INTO transcript_fts(transcript_fts) VALUES('rebuild')"); err != nil {
		return done, err
	}
	return done, s.SetSetting(TranscriptIndexBuilt, TranscriptIndexVersion+" "+now())
}

func (s *Store) backfillTranscripts() error {
	done, _, err := s.Setting(TranscriptIndexBuilt)
	if err != nil {
		return err
	}
	if version, _, found := strings.Cut(strings.TrimSpace(done), " "); found &&
		version == TranscriptIndexVersion {
		return nil
	}
	_, err = s.BackfillTranscripts()
	return err
}

func transcriptLogs(dataDir string) ([]string, error) {
	out := []string{}
	err := filepath.WalkDir(dataDir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {

			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		rel, err := filepath.Rel(dataDir, path)
		if err != nil {
			return nil
		}
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(out)
	return out, nil
}

func lenientTurns(dataDir, relPath string) ([]turnlog.Turn, int) {
	raw, _, err := turnlog.ReadFrom(dataDir, relPath, 0)
	if err != nil || raw == nil {
		return nil, 0
	}
	out, skipped, n := []turnlog.Turn{}, 0, 0
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		n++
		var turn turnlog.Turn
		if err := json.Unmarshal([]byte(line), &turn); err != nil {
			skipped++
			continue
		}
		if turn.N <= 0 {

			turn.N = n
		}
		out = append(out, turn)
	}
	return out, skipped
}

func (s *Store) TranscriptLines() (int, error) {
	var n int
	err := s.q.QueryRow("SELECT count(*) FROM transcript_lines").Scan(&n)
	return n, err
}

func (t TranscriptsIndexed) String() string {
	return fmt.Sprintf("%d logs, %d lines, %d skipped", t.Logs, t.Lines, t.Skipped)
}
