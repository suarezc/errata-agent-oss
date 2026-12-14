package server

import (
	"net/http"

	approvepage "errata-agent/approve"
)

func (s *Server) page(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(approvepage.HTML))
}
