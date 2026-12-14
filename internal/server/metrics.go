package server

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strings"
	"time"

	approvepage "errata-agent/approve"
	"errata-agent/internal/metrics"
	"errata-agent/internal/trial"
)

func (s *Server) metricsJSON(r *http.Request) (any, error) {
	opts := metrics.Options{
		Task:  strings.TrimSpace(r.URL.Query().Get("task")),
		Entry: strings.TrimSpace(r.URL.Query().Get("entry")),
	}
	since := strings.TrimSpace(r.URL.Query().Get("since"))
	if since != "" {
		at, ok := metrics.ParseTime(since)
		if !ok {
			return nil, fmt.Errorf("%w: since=%q is not a date or an RFC3339 time",
				errBadRequest, since)
		}
		opts.Since = at
	}

	until := strings.TrimSpace(r.URL.Query().Get("until"))
	if until != "" {
		at, ok := metrics.ParseTime(until)
		if !ok {
			return nil, fmt.Errorf("%w: until=%q is not a date or an RFC3339 time",
				errBadRequest, until)
		}
		if len(until) == len("2006-01-02") {
			at = at.Add(24*time.Hour - time.Millisecond)
		}
		opts.Until = at
	}
	tasks, err := metrics.All(s.ctx.Store, opts)
	if err != nil {
		return nil, err
	}
	records, err := s.trialRecords()
	if err != nil {
		return nil, err
	}

	task := opts.Task
	if opts.Entry != "" {
		task = opts.Entry
		if len(tasks) == 1 {
			task = tasks[0].ID
		}
	}
	spend, err := metrics.SpendOf(s.ctx.Store, opts)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"tasks":  tasks,
		"trials": filterRecords(records, task, since, opts.Until),
		"spend":  spend,
	}, nil
}

func (s *Server) trials(r *http.Request) (any, error) {
	records, err := s.trialRecords()
	if err != nil {
		return nil, err
	}
	return filterRecords(records, strings.TrimSpace(r.URL.Query().Get("task")),
		strings.TrimSpace(r.URL.Query().Get("since")), time.Time{}), nil
}

func (s *Server) trialRecords() ([]trial.Record, error) {
	return trial.LoadRecords(filepath.Join(s.ctx.Store.DataDir(), trial.RecordsSubdir))
}

func filterRecords(records []trial.Record, task, since string, until time.Time) []trial.Record {
	out := make([]trial.Record, 0, len(records))
	from, hasFrom := metrics.ParseTime(since)
	for _, record := range records {
		if task != "" && record.TaskID != task {
			continue
		}
		at, known := metrics.ParseTime(record.StartedAt)
		if known && hasFrom && at.Before(from) {
			continue
		}
		if known && !until.IsZero() && at.After(until) {
			continue
		}
		out = append(out, record)
	}
	return out
}

func (s *Server) metricsPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(approvepage.MetricsHTML))
}
