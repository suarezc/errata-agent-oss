package server

import (
	"net/http"
	"strconv"
	"strings"
)

const EventsPage = 500

func (s *Server) events(r *http.Request) (any, error) {
	query := r.URL.Query()
	types := []string{}
	for _, named := range query["type"] {
		for _, one := range strings.Split(named, ",") {
			if one = strings.TrimSpace(one); one != "" {
				types = append(types, one)
			}
		}
	}
	limit := EventsPage
	if asked := strings.TrimSpace(query.Get("limit")); asked != "" {
		value, err := strconv.Atoi(asked)
		if err != nil || value < 1 {
			return nil, errBadRequest
		}
		limit = min(value, EventsPage)
	}
	found, err := s.ctx.Store.EventsSince(query.Get("since"), types, limit)
	if err != nil {
		return nil, err
	}
	latest, err := s.ctx.Store.LatestEventID()
	if err != nil {
		return nil, err
	}
	return map[string]any{"latest": latest, "events": found}, nil
}
