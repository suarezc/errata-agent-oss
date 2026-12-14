package server

import (
	"fmt"
	"net/http"
	"strings"

	"errata-agent/internal/google"
)

const (
	EventGoogleConnected = "google.connected"
	EventGoogleRefused   = "google.refused"
)

func (s *Server) googleCallback(w http.ResponseWriter, r *http.Request) {
	query := r.URL.Query()
	saved, found := google.ConsentByState(s.ctx.Store, query.Get("state"))
	if !found {
		writePage(w, http.StatusNotFound, donePage("This link is used up",
			"It was answered before, or a newer link replaced it. Ask the agent to send another."))
		return
	}
	ids := storeIDs(saved.TaskID, saved.StepID)
	if refused := strings.TrimSpace(query.Get("error")); refused != "" || query.Get("code") == "" {
		_ = google.ClearConsent(s.ctx.Store, saved.Identity)
		_ = s.ctx.Store.Append(EventGoogleRefused, ids, map[string]any{
			"as": string(saved.Identity), "error": refused, "stepId": saved.StepID,
		})
		s.ctx.Core.Resume(saved.TaskID, fmt.Sprintf(
			"The owner did not connect the Google account for the %s: Google answered %q.",
			saved.Identity, orWord(refused, "no code")))
		writePage(w, http.StatusOK, donePage("Not connected",
			"Nothing was connected. The agent knows. You can close this."))
		return
	}

	oauth, found, err := google.ReadOAuthClient(google.ClientFilePath(s.ctx.Store.DataDir()))
	if err == nil && !found {
		err = fmt.Errorf("there is no OAuth client at %s",
			google.ClientFilePath(s.ctx.Store.DataDir()))
	}
	var credential google.Credential
	if err == nil {
		credential, err = google.Finish(r.Context(), s.ctx.Store, oauth, saved,
			query.Get("code"), google.Endpoints{})
	}
	if err != nil {
		_ = s.ctx.Store.Append(EventGoogleRefused, ids, map[string]any{
			"as": string(saved.Identity), "error": err.Error(), "stepId": saved.StepID,
		})
		writePage(w, http.StatusOK, donePage("That did not connect",
			esc(err.Error())+". Ask the agent to send a new link."))
		return
	}

	granted := google.Granted(credential)
	_ = s.ctx.Store.Append(EventGoogleConnected, ids, map[string]any{
		"as": string(saved.Identity), "account": credential.Account, "scopes": granted,
		"stepId": saved.StepID,
	})
	s.ctx.Core.Resume(saved.TaskID, fmt.Sprintf(
		"The owner connected the Google account %s for the %s. It allows: %s.",
		orWord(credential.Account, "(the account is not on the grant)"), saved.Identity,
		orWord(strings.Join(granted, ", "), "nothing this agent has a tool for")))
	writePage(w, http.StatusOK, donePage("Connected",
		"Google is connected as "+esc(orWord(credential.Account, "your account"))+
			". The agent is going on from where it stopped. You can close this."))
}

func orWord(text, otherwise string) string {
	if strings.TrimSpace(text) == "" {
		return otherwise
	}
	return text
}
