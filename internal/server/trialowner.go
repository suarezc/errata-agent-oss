package server

import (
	"fmt"
	"net/http"
	"strings"

	"errata-agent/internal/model"
)

// TrialOwnerModel plays the owner in a trial. The call runs in this process so
// the Codex sign-in is refreshed by one process only.
const (
	TrialOwnerModel  = "gpt-5.6-luna"
	TrialOwnerEffort = "medium"
)

type trialOwnerAnswer struct {
	Text   string       `json:"text"`
	Model  string       `json:"model"`
	Tokens *model.Usage `json:"usage,omitempty"`
	Ms     int64        `json:"ms"`
}

// trialOwner writes no event and no turn log: its words reach the record only
// when the trial posts them to /messages.
func (s *Server) trialOwner(r *http.Request) (any, error) {
	if !s.ctx.Clock.Trial() {
		return nil, fmt.Errorf("%w: the owner is played only on a server started with %s=1",
			errBadRequest, EnvTrial)
	}
	var body struct {
		System string `json:"system"`
		User   string `json:"user"`
	}
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	if strings.TrimSpace(body.System) == "" || strings.TrimSpace(body.User) == "" {
		return nil, fmt.Errorf("%w: `system` and `user` are both needed", errBadRequest)
	}
	provider, id, err := s.ctx.Models.For(model.SeatAgent)
	if err != nil {
		return nil, err
	}
	if provider.ID() == model.CodexOAuthProviderID {
		id = TrialOwnerModel
	}
	out, err := provider.Complete(r.Context(), model.ModelInput{
		System: body.System, User: body.User,
		Effort: TrialOwnerEffort, ServiceTier: model.ServiceTier(),
	}, id, nil)
	if err != nil {
		return nil, err
	}
	return trialOwnerAnswer{Text: strings.TrimSpace(out.Text), Model: id,
		Tokens: out.Usage, Ms: out.DurationMs}, nil
}
