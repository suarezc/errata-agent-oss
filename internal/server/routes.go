package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"errata-agent/internal/boxes"
	"errata-agent/internal/channel/imessage"
	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/core"
	"errata-agent/internal/google"
	"errata-agent/internal/model"
	"errata-agent/internal/owner"
	"errata-agent/internal/prompts"
	"errata-agent/internal/remote"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const BodyLimit = 8 << 20

func (s *Server) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET /{$}", s.page)
	mux.HandleFunc("GET /index.html", s.page)
	mux.HandleFunc("GET /graph.html", s.graphPage)
	mux.HandleFunc("GET /graph.json", s.json(s.graphJSON))
	mux.HandleFunc("GET /metrics.html", s.metricsPage)
	mux.HandleFunc("GET /vault.html", s.vaultPage)
	mux.HandleFunc("GET /metrics.json", s.json(s.metricsJSON))
	mux.HandleFunc("GET /gate.html", s.gatePage)
	mux.HandleFunc("GET /gate.json", s.json(s.gateJSON))
	mux.HandleFunc("GET /trials", s.json(s.trials))

	mux.HandleFunc("GET /home", s.homePage)
	mux.HandleFunc("GET /home/{key}", s.homeByKey)
	mux.HandleFunc("PUT /home/links", s.json(s.setHomeLinks))

	mux.HandleFunc("POST "+RevokePath, s.json(s.revokeSessions))

	mux.HandleFunc("GET "+owner.Path, s.ownerPage)
	mux.HandleFunc("POST "+owner.Path, s.ownerSignIn)
	mux.HandleFunc("GET "+owner.Path+owner.VaultPart, s.ownerVaultPage)
	mux.HandleFunc("GET "+owner.Under+"tasks/{id}", s.ownerTaskPage)
	mux.HandleFunc("POST "+owner.Under+"tasks/{id}/answer", s.ownerAnswer)
	mux.HandleFunc("POST "+owner.Under+"tasks/{id}/cancel", s.ownerCancel)
	mux.HandleFunc("GET "+owner.Under+"artifacts/{id}/file", s.ownerArtifactFile)
	mux.HandleFunc("GET "+owner.Under+"{rest...}", s.ownerElsewhere)

	mux.HandleFunc("GET /vault", s.json(s.listVault))
	mux.HandleFunc("POST /vault/items", s.json(s.addVaultItem))
	mux.HandleFunc("DELETE /vault/items/{id}", s.json(s.deleteVaultItem))
	AskPages{Core: s.ctx.Core}.Routes(mux)
	mux.HandleFunc("GET "+google.CallbackPath, s.googleCallback)
	mux.HandleFunc("GET "+remote.ClientPath, s.remoteClient)
	mux.HandleFunc("GET "+remote.CallbackPath, s.remoteCallback)

	mux.HandleFunc("POST /sources", s.json(s.addSource))
	mux.HandleFunc("GET /sources", s.json(s.listSources))

	mux.HandleFunc("POST /standing", s.json(s.createStanding))
	mux.HandleFunc("GET /standing", s.json(s.listStanding))
	mux.HandleFunc("GET /standing/{id}", s.json(s.standing))
	mux.HandleFunc("PUT /standing/{id}", s.json(s.updateStanding))
	mux.HandleFunc("GET /standing/{id}/history", s.json(s.standingHistory))

	mux.HandleFunc("POST /messages", s.json(s.message))
	mux.HandleFunc("GET /events", s.json(s.events))

	mux.HandleFunc("POST /tasks", s.json(s.createTask))
	mux.HandleFunc("GET /tasks", s.json(s.listTasks))
	mux.HandleFunc("GET /status", s.json(s.status))

	mux.HandleFunc("PUT /clock", s.json(s.setClock))
	mux.HandleFunc("POST /trial/owner", s.json(s.trialOwner))
	mux.HandleFunc("GET /state", s.json(s.state))
	mux.HandleFunc("GET /tasks/{id}", s.json(s.thread))
	mux.HandleFunc("POST /tasks/{id}/cancel", s.json(s.cancel))
	mux.HandleFunc("GET /tasks/{id}/turns", s.taskTurns)
	mux.HandleFunc("GET /tasks/{id}/usage", s.json(s.usage))

	mux.HandleFunc("GET /steps/{id}/turns", s.stepTurns)
	mux.HandleFunc("GET /steps/{id}/tools", s.json(s.stepTools))
	mux.HandleFunc("GET /steps/{id}/latest-shot", s.latestShot)
	mux.HandleFunc("GET /trips", s.json(s.listTrips))
	mux.HandleFunc("GET /trips/{id}/{file...}", s.tripFile)
	mux.HandleFunc("GET /artifacts/{id}/file", s.artifactFile)

	mux.HandleFunc("POST /artifacts/{id}/share", s.json(s.shareArtifact))
	mux.HandleFunc("GET /shares", s.json(s.listShares))
	mux.HandleFunc("DELETE /shares/{id}", s.json(s.revokeShare))
	mux.HandleFunc("GET "+owner.SharePath+"{key}", s.sharedArtifact)
	mux.HandleFunc("GET "+owner.SharePath+"{key}/{name}", s.sharedArtifact)
	mux.HandleFunc("POST /steps/{id}/flag", s.json(s.flagStep))
	mux.HandleFunc("POST /artifacts/{id}/flag", s.json(s.flagArtifact))

	mux.HandleFunc("GET /owner", s.json(s.owner))
	mux.HandleFunc("PUT /owner", s.json(s.setOwner))

	mux.HandleFunc("GET /preferences", s.json(s.listPreferences))

	mux.HandleFunc("GET /credentials", s.json(s.listCredentials))
	mux.HandleFunc("POST /credentials", s.json(s.addCredential))
	mux.HandleFunc("DELETE /credentials/{id}", s.json(s.deleteCredential))

	mux.HandleFunc("GET /writer", s.json(s.writerIndex))

	mux.HandleFunc("GET /unexpressed", s.json(s.unexpressed))

	mux.HandleFunc("GET /provider-keys", s.json(s.listProviderKeys))
	mux.HandleFunc("POST /provider-keys", s.json(s.addProviderKey))

	mux.HandleFunc("POST "+boxes.ReadyPath, s.json(s.boxReady))
	mux.HandleFunc("GET "+boxes.BridgePath, s.boxBridge)
	s.boxRoutes(mux)

	mux.HandleFunc("POST "+whatsapp.Path, s.twilioWhatsApp)

	mux.HandleFunc("POST "+whatsapp.StatusPath, s.twilioWhatsAppStatus)

	mux.HandleFunc("PUT "+whatsapp.Path+"/settings", s.json(s.setWhatsAppSettings))

	mux.HandleFunc("POST "+imessage.Path, s.linqIMessage)

}

type handler func(r *http.Request) (any, error)

func (s *Server) json(fn handler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		value, err := fn(r)
		if err != nil {
			writeError(w, statusFor(err), err.Error())
			return
		}
		writeJSON(w, http.StatusOK, value)
	}
}

func statusFor(err error) int {
	switch {
	case errors.Is(err, store.ErrNotFound):
		return http.StatusNotFound
	case errors.Is(err, errBadRequest):
		return http.StatusBadRequest
	default:
		return http.StatusBadRequest
	}
}

var errBadRequest = errors.New("bad request")

type sourceBody struct {
	Title    string `json:"title"`
	Filename string `json:"filename"`
	Body     string `json:"body"`
}

func (s *Server) addSource(r *http.Request) (any, error) {
	var body sourceBody
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	return s.ctx.Core.AddSource(body.Title, body.Filename, body.Body)
}

func (s *Server) listSources(*http.Request) (any, error) {
	return s.ctx.Store.ListSources()
}

type standingBody struct {
	Title  *string `json:"title"`
	Brief  *string `json:"brief"`
	Notes  *string `json:"notes"`
	Kind   *string `json:"kind"`
	Type   *string `json:"type"`
	Status *string `json:"status"`
}

func (s *Server) createStanding(r *http.Request) (any, error) {
	var body standingBody
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	return s.ctx.Core.CreateStanding(text(body.Title))
}

func (s *Server) listStanding(*http.Request) (any, error) {
	return s.ctx.Core.Standing()
}

func (s *Server) standing(r *http.Request) (any, error) {
	return s.ctx.Core.StandingDocument(r.PathValue("id"))
}

func (s *Server) updateStanding(r *http.Request) (any, error) {
	var body standingBody
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	return s.ctx.Core.UpdateStanding(r.PathValue("id"), store.StandingUpdate{
		Title: body.Title, Notes: body.Notes,
		Kind: body.Kind, Type: body.Type, Status: body.Status,
	})
}

func (s *Server) standingHistory(r *http.Request) (any, error) {
	return s.ctx.Core.StandingHistory(r.PathValue("id"))
}

func text(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

type taskBody struct {
	Goal        string            `json:"goal"`
	Constraints store.Constraints `json:"constraints"`
	SourceIDs   []string          `json:"sourceIds"`

	NotBefore string `json:"notBefore"`

	Now string `json:"now"`
}

func (s *Server) createTask(r *http.Request) (any, error) {
	var body taskBody
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	if err := s.pinClock(body.Now); err != nil {
		return nil, err
	}
	task, err := s.ctx.Core.CreateTaskAt(body.Goal, body.Constraints, body.SourceIDs, body.NotBefore)
	if err != nil {
		return nil, err
	}

	start(s.ctx.Core, task)
	return task, nil
}

func (s *Server) pinClock(raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	if !s.ctx.Clock.Trial() {
		return fmt.Errorf("%w: `now` on a task is only taken by a server started with %s=1",
			errBadRequest, EnvTrial)
	}
	at, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return fmt.Errorf("%w: `now` is %q, which is not RFC3339 with an offset",
			errBadRequest, raw)
	}
	s.ctx.Clock.Set(at)
	return nil
}

func start(loop *core.Core, task store.Task) {
	if task.Status != store.TaskScheduled {
		loop.Start(task.ID)
	}
}

func (s *Server) status(*http.Request) (any, error) {
	selected := s.ctx.Models.Selected()
	return map[string]any{
		"provider": selected,
		"label":    model.Label(selected),

		"tools":    model.RunsTools(selected),
		"signedIn": s.ctx.Models.SignedIn(),

		"settings": model.Current(),

		"whatsapp": s.whatsAppStatus(),

		"google": s.googleStatus(),

		"home": s.homeStatus(),

		"owner": s.ownerStatus(),

		"shares": s.shareStatus(),

		"vault": s.vaultStatus(),

		"writer": s.ctx.Core.IndexLine(),

		"web": s.ctx.Core.WebStatus(),

		"browser": s.browserStatus(),

		"clock": s.ctx.Clock.Status(),

		"imessage": s.ctx.IMessage.Status(),

		"vectors": s.vectorStatus(),

		"head": headStatus(),
	}, nil
}

func headStatus() any {
	measure, composed := prompts.LastHead()
	if !composed {
		return nil
	}
	return measure
}

func (s *Server) vectorStatus() map[string]any {
	out := map[string]any{"on": false, "line": s.ctx.Embed.Line}
	status, on := s.ctx.Store.Vectors()
	if !on {
		return out
	}
	out["on"] = true
	out["model"] = status.Model
	out["passages"] = status.Passages
	out["embedded"] = status.Embedded
	out["pending"] = status.Pending
	out["skipped"] = status.Skipped
	if status.Err != "" {
		out["error"] = status.Err
	}
	return out
}

func (s *Server) browserStatus() map[string]any {
	kind := "fake"
	if s.ctx.Browser != nil {
		kind = s.ctx.Browser.ID()
	}
	if runner.NoBrowser() {
		kind = "none"
	}
	return map[string]any{"kind": kind}
}

func (s *Server) googleStatus() map[string]any {
	out := map[string]any{}
	for _, identity := range google.Identities {
		out[string(identity)] = s.googleIdentityStatus(identity)
	}
	return out
}

func (s *Server) googleIdentityStatus(identity google.Identity) map[string]any {
	account, scopes := "", []string{}
	_, on := google.Open(s.ctx.Store, identity)
	if credential, found := google.Stored(s.ctx.Store, identity); found {
		account = credential.Account
		if len(credential.Scopes) > 0 {
			scopes = credential.Scopes
		}
	}
	at := google.ExpiredAt(s.ctx.Store, identity)
	block := map[string]any{
		"on": on, "account": account, "scopes": scopes, "expired": at != "",
	}
	if at != "" {
		block["expiredAt"] = at
	}
	return block
}

func (s *Server) state(*http.Request) (any, error) {
	return s.ctx.Core.State()
}

func (s *Server) listTasks(*http.Request) (any, error) {
	return s.ctx.Core.ListTasks()
}

func (s *Server) thread(r *http.Request) (any, error) {
	return s.ctx.Core.Thread(r.PathValue("id"))
}

func (s *Server) cancel(r *http.Request) (any, error) {
	return s.ctx.Core.Cancel(r.PathValue("id"))
}

func (s *Server) usage(r *http.Request) (any, error) {
	return s.ctx.Core.Usage(r.PathValue("id"))
}

func (s *Server) flagStep(r *http.Request) (any, error) { return s.flag(r, "step") }

func (s *Server) flagArtifact(r *http.Request) (any, error) { return s.flag(r, "artifact") }

func (s *Server) flag(r *http.Request, kind string) (any, error) {
	var body struct {
		Reason string `json:"reason"`
	}
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	return s.ctx.Core.Flag(kind, r.PathValue("id"), body.Reason)
}

func (s *Server) stepTools(r *http.Request) (any, error) {
	step, err := s.ctx.Store.GetStep(r.PathValue("id"))
	if err != nil {
		return nil, err
	}
	sets := turnlog.ToolSets(s.ctx.Store.DataDir(), step.TaskID, step.ID)
	if len(sets) == 0 {
		return nil, fmt.Errorf("%w: step %s recorded no tool definitions — it is an "+
			"executor, or it ran before this was written down", errBadRequest, step.ID)
	}
	newest := sets[len(sets)-1]
	return map[string]any{
		"stepId": step.ID, "hash": newest.Hash, "path": newest.Path,
		"tools": newest.Raw, "sets": len(sets),
	}, nil
}

func (s *Server) taskTurns(w http.ResponseWriter, r *http.Request) {
	taskID := r.PathValue("id")
	steps, err := s.ctx.Store.ListSteps(taskID)
	if err != nil {
		writeError(w, statusFor(err), err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	dir := s.ctx.Store.DataDir()
	_ = turnlog.CopyTo(w, dir, turnlog.TaskPath(taskID))
	for _, step := range steps {
		_ = turnlog.CopyTo(w, dir, step.LogPath)
	}
}

func (s *Server) stepTurns(w http.ResponseWriter, r *http.Request) {
	step, err := s.ctx.Store.GetStep(r.PathValue("id"))
	if err != nil {
		writeError(w, statusFor(err), err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	_ = turnlog.CopyTo(w, s.ctx.Store.DataDir(), step.LogPath)
}

func (s *Server) owner(*http.Request) (any, error) { return s.ctx.Core.Owner() }

func (s *Server) setOwner(r *http.Request) (any, error) {
	var update store.OwnerUpdate
	if err := readJSON(r, &update); err != nil {
		return nil, err
	}
	return s.ctx.Core.SetOwner(update)
}

func (s *Server) listPreferences(*http.Request) (any, error) { return s.ctx.Core.Preferences() }

func (s *Server) listCredentials(*http.Request) (any, error) {
	return s.ctx.Store.ListAccounts()
}

type accountBody struct {
	// Name defaults to the host and username.
	Name     string `json:"name"`
	Host     string `json:"host"`
	Username string `json:"username"`
	Secret   string `json:"secret"`
}

func (s *Server) addCredential(r *http.Request) (any, error) {
	var body accountBody
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	name := strings.TrimSpace(body.Name)
	if name == "" {
		name = store.AccountName(body.Host, body.Username)
	}
	return s.ctx.Store.SetNamedAccount(name, body.Host, body.Username, body.Secret)
}

func (s *Server) listProviderKeys(*http.Request) (any, error) {
	return s.ctx.Store.ListProviderKeys()
}

type providerKeyBody struct {
	Provider string `json:"provider"`
	Label    string `json:"label"`
	Secret   string `json:"secret"`
}

func (s *Server) addProviderKey(r *http.Request) (any, error) {
	var body providerKeyBody
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	key, err := s.ctx.Store.SetProviderKey(body.Provider, body.Label, body.Secret)
	if err != nil {
		return nil, err
	}

	s.ctx.Models.Invalidate(body.Provider)
	return key, nil
}

func (s *Server) deleteCredential(r *http.Request) (any, error) {
	return s.ctx.Core.ForgetCredential(r.PathValue("id"))
}

func readJSON(r *http.Request, into any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, BodyLimit))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return errors.New("the request needs a JSON body")
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return errors.New("the request body is not valid JSON: " + err.Error())
	}
	return nil
}

func readJSONAllowingEmpty(r *http.Request, into any) error {
	raw, err := io.ReadAll(io.LimitReader(r.Body, BodyLimit))
	if err != nil {
		return err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil
	}
	return json.Unmarshal(raw, into)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func writeError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
