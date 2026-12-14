package server

import (
	"net/http"

	"errata-agent/internal/channel/whatsapp"
)

type messageBody struct {
	Text string `json:"text"`
	Now  string `json:"now"`
}

func (s *Server) message(r *http.Request) (any, error) {
	var body messageBody
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	if err := s.pinClock(body.Now); err != nil {
		return nil, err
	}
	inbound, err := s.ctx.Core.Inbound(r.Context(), whatsapp.Name, body.Text)
	if err != nil {
		return nil, err
	}

	return map[string]any{
		"kind": inbound.Kind(), "kinds": inbound.Kinds(),
		"taskId": inbound.TaskID(), "things": inbound.Things,
	}, nil
}
