package server

import (
	"net/http"

	"errata-agent/internal/channel/imessage/inbound"
	"errata-agent/internal/core"
)

func (s *Server) linqIMessage(w http.ResponseWriter, r *http.Request) {
	inbound.Handler{Channel: s.ctx.IMessage, Core: s.ctx.Core, Most: core.ArrivalBytes}.ServeHTTP(w, r)
}
