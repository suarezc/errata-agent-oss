package server

import (
	"errors"
	"net/http"

	"errata-agent/internal/home"
	"errata-agent/internal/remote"
)

// remoteClient serves this agent's Client ID Metadata Document, which a
// remote MCP server's authorization server fetches by its client_id.
func (s *Server) remoteClient(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "public, max-age=300")
	writeJSON(w, http.StatusOK, remote.ClientDocument(home.Base(s.ctx.Store)))
}

// remoteCallback finishes a sign-in to a remote MCP server and wakes the task
// that asked for it.
func (s *Server) remoteCallback(w http.ResponseWriter, r *http.Request) {
	agent := remote.Agent{Store: s.ctx.Store, Base: home.Base(s.ctx.Store)}
	if s.ctx.Core != nil && s.ctx.Core.Runner != nil {
		agent.HTTP = s.ctx.Core.Runner.RemoteHTTP
	}
	done, err := agent.Finish(r.Context(), r.URL.Query())
	if errors.Is(err, remote.ErrUnknownState) {
		writePage(w, http.StatusNotFound, donePage("This link is used up",
			"It was answered before or it expired. Ask the agent to send another."))
		return
	}
	if err != nil {
		if done.Server == "" {
			writePage(w, http.StatusInternalServerError, donePage("That did not sign in", esc(err.Error())+"."))
			return
		}
		s.resumeRemote(done.TaskID, "The sign-in to "+done.Server+" did not finish: "+err.Error()+".")
		writePage(w, http.StatusOK, donePage("That did not sign in",
			esc(err.Error())+". The agent knows. You can close this."))
		return
	}
	s.resumeRemote(done.TaskID, done.Note())
	if done.Refused != "" {
		writePage(w, http.StatusOK, donePage("Not signed in",
			"Nothing was signed in. The agent knows. You can close this."))
		return
	}
	writePage(w, http.StatusOK, donePage("Signed in",
		"The agent is signed in to "+esc(done.Server)+" and goes on from where it stopped. You can close this."))
}

func (s *Server) resumeRemote(taskID, note string) {
	if s.ctx.Core != nil {
		s.ctx.Core.Resume(taskID, note)
	}
}
