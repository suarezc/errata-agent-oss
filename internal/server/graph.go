package server

import (
	"fmt"
	"net/http"
	"strconv"
	"strings"

	approvepage "errata-agent/approve"
	"errata-agent/internal/graph"
)

func (s *Server) graphJSON(r *http.Request) (any, error) {
	opts := graph.Options{Task: r.URL.Query().Get("task")}
	if raw := strings.TrimSpace(r.URL.Query().Get("since")); raw != "" {
		at, ok := graph.ParseTime(raw)
		if !ok {
			return nil, fmt.Errorf("%w: since=%q is not a date or an RFC3339 time",
				errBadRequest, raw)
		}
		opts.Since = at
	}
	if raw := strings.TrimSpace(r.URL.Query().Get("messages")); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: messages=%q is not a number", errBadRequest, raw)
		}
		opts.Messages = n
	}
	return graph.Build(s.ctx.Store, opts)
}

func (s *Server) graphPage(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(approvepage.GraphHTML))
}
