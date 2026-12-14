package server

import (
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const (
	EnvNow = "ERRATA_AGENT_NOW"

	EnvTrial = "ERRATA_AGENT_TRIAL"
)

type Clock struct {
	mu sync.RWMutex
	at time.Time

	since time.Time

	trial bool

	fromEnv string
}

func clockFromEnv() (*Clock, error) {
	raw := strings.TrimSpace(os.Getenv(EnvNow))
	trial := strings.TrimSpace(os.Getenv(EnvTrial)) == "1"
	if raw == "" && !trial {
		return nil, nil
	}
	clock := &Clock{at: time.Now(), since: time.Now(), trial: trial}
	if raw == "" {
		return clock, nil
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, fmt.Errorf("%s=%q is not RFC3339 with an offset", EnvNow, raw)
	}
	clock.at, clock.since, clock.fromEnv = at, time.Now(), raw
	return clock, nil
}

func (c *Clock) Now() time.Time {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.since.IsZero() {
		return c.at
	}
	return c.at.Add(time.Since(c.since))
}

func (c *Clock) Set(at time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at, c.since = at, time.Now()
}

func (c *Clock) Trial() bool {
	if c == nil {
		return false
	}
	return c.trial
}

func (c *Clock) Status() map[string]any {
	if c == nil {
		return map[string]any{
			"now": time.Now().UTC().Format(time.RFC3339), "pinned": false, "trial": false,
		}
	}
	return map[string]any{
		"now":    c.Now().UTC().Format(time.RFC3339),
		"pinned": true,
		"trial":  c.trial,
		"env":    c.fromEnv,
	}
}

func (c *Clock) Line() string {
	if c == nil {
		return ""
	}
	how := EnvNow
	if c.fromEnv == "" {
		how = EnvTrial + "=1"
	}
	line := fmt.Sprintf(
		"THE CLOCK IS PINNED: this server thinks it is %s (%s). It runs on from there at "+
			"real speed, so it is not the real date and anything scheduled comes due "+
			"against this one.",
		c.Now().Format(time.RFC3339), how)
	if c.trial {
		line += "\n  a task may re-pin it (" + EnvTrial + "=1): this is a trial " +
			"server and not the owner's"
	}
	return line
}

func (c *Clock) pin(now func() time.Time) {
	prompts.Now = now

	store.Now, turnlog.Now = now, now
}

func (s *Server) setClock(r *http.Request) (any, error) {
	var body struct {
		Now string `json:"now"`
	}
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body.Now) == "" {
		return nil, fmt.Errorf("%w: `now` is the instant to pin, RFC3339 with an offset",
			errBadRequest)
	}
	if err := s.pinClock(body.Now); err != nil {
		return nil, err
	}
	return s.ctx.Clock.Status(), nil
}
