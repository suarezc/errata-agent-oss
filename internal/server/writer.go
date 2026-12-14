package server

import (
	"net/http"

	"errata-agent/internal/core"
)

func (s *Server) writerIndex(*http.Request) (any, error) {
	return map[string]any{
		core.IndexOnePager: s.ctx.Core.OnePager(),
		"status":           s.ctx.Core.IndexLine(),
	}, nil
}
