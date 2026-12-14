package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/boxes"
	"errata-agent/internal/browser"
	"errata-agent/internal/google"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/turnlog"
	"errata-agent/internal/vault"
)

type Runner struct {
	Store  *store.Store
	Models *model.Registry

	Browser browser.Provider

	Web tools.WebSearcher

	Push notify.Fan

	Vault *vault.Vault

	Relay Relay

	Spawn Spawner

	// Toolset narrows the shared table and adds an instance's own tools.
	Toolset Toolset

	// RemoteHTTP reaches remote MCP servers. Nil reaches public https
	// addresses only.
	RemoteHTTP *http.Client

	Progress tools.StepProgress

	Boxes BoxPool

	// BoxHome is the server's address as a box reaches it. When it is empty, a command
	// on the box cannot reach the server.
	BoxHome string

	calls boxCalls

	SnapshotBudget int

	SnapshotForm string

	// Copies is how many read copies may be open at once; nil reads
	// browser.Copies.
	Copies *int

	// BrowserWait is how long an open waits for a browser; zero reads
	// BrowserWait().
	BrowserWait time.Duration

	holds browserHolds

	Now func() time.Time

	mu       sync.Mutex
	inFlight map[string]inFlightStep
	handled  map[string]*Secrets

	warmth warmHold

	pages keptPages
}

type BoxPool interface {
	Session(ctx context.Context, channel string) (boxes.Session, boxes.Revival, error)
	Release(ctx context.Context, vmid int, why string) error
}

type inFlightStep struct {
	taskID string
	cancel context.CancelFunc
}

func (r *Runner) Hold(taskID, stepID string, cancel context.CancelFunc) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.inFlight == nil {
		r.inFlight = map[string]inFlightStep{}
	}
	r.inFlight[stepID] = inFlightStep{taskID: taskID, cancel: cancel}
}

func (r *Runner) Release(stepID string) { r.release(stepID) }

func (r *Runner) release(stepID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.inFlight, stepID)
}

func (r *Runner) StopStep(stepID string) bool {
	r.mu.Lock()
	step, running := r.inFlight[stepID]
	r.mu.Unlock()
	if !running {
		return false
	}
	step.cancel()
	return true
}

func (r *Runner) StopTask(taskID string) int {
	r.mu.Lock()
	stopping := []context.CancelFunc{}
	for _, step := range r.inFlight {
		if step.taskID == taskID {
			stopping = append(stopping, step.cancel)
		}
	}
	r.mu.Unlock()
	for _, cancel := range stopping {
		cancel()
	}
	return len(stopping)
}

func (r *Runner) tools(taskID, stepID string) *tools.Set {
	search := r.Search(model.SeatWorker)
	return &tools.Set{Store: r.Store, TaskID: taskID, StepID: stepID,
		Web: search.Searcher(), Hosted: search.Hosted(),
		Progress: r.Progress,
		Calendar: google.OpenCalendars(r.Store), CalendarWriter: ownerCalendar(r.Store),
		Mail: google.OpenMailboxes(r.Store), MailSenders: google.OpenMailSenders(r.Store),
		MailDrafters: google.OpenMailDrafters(r.Store)}
}

func ownerCalendar(db *store.Store) *google.Calendar {
	writer, _ := google.OpenCalendarWriter(db, google.Owner)
	return writer
}

// Web, when set, is the index in place of the one the settings configure.
func (r *Runner) Search(seat model.Seat) tools.Search {
	index := r.Web
	if index == nil {
		index = tools.ConfiguredIndex()
	}
	return tools.SeatSearch(index, r.Models, seat)
}

// Defs is called before each request, so the request after a Google sign-in holds
// the Google tools.
func (r *Runner) Defs(seat schema.Seat) []model.ToolDef {
	offer := schema.Offer{Web: r.Search(ModelSeat(seat)).Offers()}
	if r.Store != nil {
		offer.Calendar = len(google.OpenCalendars(r.Store)) > 0
		offer.CalendarAdd = ownerCalendar(r.Store) != nil
		offer.Mail = len(google.OpenMailboxes(r.Store)) > 0
		offer.MailSend = len(google.OpenMailSenders(r.Store)) > 0
		offer.MailDraft = len(google.OpenMailDrafters(r.Store)) > 0
	}
	return r.kept(seat, schema.Offered(seat, offer))
}

func ModelSeat(seat schema.Seat) model.Seat {
	if seat == schema.Worker {
		return model.SeatWorker
	}
	return model.SeatAgent
}

func (r *Runner) ToolSet(taskID, stepID string) *tools.Set { return r.tools(taskID, stepID) }

func (r *Runner) SecretsFor(stepID string) *Secrets { return r.secretsFor(stepID) }

func (r *Runner) ForgetSecrets(stepID string) { r.forgetSecrets(stepID) }

func (r *Runner) RunClaimed(ctx context.Context, task store.Task, step store.Step, replay []model.Item) {
	r.run(ctx, task, step, replay)
}

func (r *Runner) run(ctx context.Context, task store.Task, step store.Step, replay []model.Item) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	r.Hold(task.ID, step.ID, cancel)
	defer r.release(step.ID)

	var status store.StepStatus
	var summary, detail string
	_ = r.Store.Tx(func(tx *store.Store) error {
		if err := tx.FinishStep(step.ID, status, summary, detail); err != nil {
			return err
		}
		return tx.Append(EventStepFinished, ids(task.ID, step.ID), map[string]any{
			"kind": string(step.Kind), "status": string(status), "summary": summary,
		})
	})
}

func (r *Runner) latestShot(task store.Task, step store.Step) (store.Artifact, bool) {
	if r.Store == nil {
		return store.Artifact{}, false
	}
	artifacts, err := r.Store.ListArtifacts(task.ID)
	if err != nil {
		return store.Artifact{}, false
	}
	found, highest := store.Artifact{}, -1
	for _, artifact := range artifacts {
		if !isShot(r.Store.DataDir(), artifact, step.ID) {
			continue
		}
		n, numbered := shotNumber(artifact)
		if !numbered || n < highest {
			continue
		}
		found, highest = artifact, n
	}
	return found, found.ID != ""
}

func isShot(root string, artifact store.Artifact, stepID string) bool {
	if artifact.Kind != store.KindEvidence || artifact.StepID == nil ||
		*artifact.StepID != stepID {
		return false
	}
	contentType, _ := artifact.Meta["contentType"].(string)
	if strings.ToLower(strings.TrimSpace(contentType)) != "image/png" {
		return false
	}
	return onDisk(root, artifact)
}

func shotNumber(artifact store.Artifact) (int, bool) {
	switch n := artifact.Meta["shot"].(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	}
	return 0, false
}

func onDisk(root string, artifact store.Artifact) bool {
	rel, _ := artifact.Meta["path"].(string)
	if strings.TrimSpace(rel) == "" {
		return false
	}
	path := filepath.Join(root, filepath.Clean("/"+rel))
	if !strings.HasPrefix(path, root+string(filepath.Separator)) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Size() > 0
}

// typedAfterVault is whether the step filled a page from the vault before it filed
// the artifact, read by event order. An artifact with no artifact.created event on
// the step counts as filed after the fill.
func (r *Runner) typedAfterVault(stepID, artifactID string) bool {
	if r.Store == nil {
		return false
	}
	events, err := r.Store.EventsForStep(stepID)
	if err != nil {
		return false
	}
	filled := int64(0)
	for _, event := range events {
		switch event.Type {
		case EventBrowserIntent:
			var intent struct {
				Tool string `json:"tool"`
			}
			if filled == 0 && json.Unmarshal(event.Payload, &intent) == nil &&
				intent.Tool == schema.VaultFillTool {
				filled = event.ID
			}
		case EventArtifactCreated:
			if event.ArtifactID != nil && *event.ArtifactID == artifactID {
				return filled != 0 && filled < event.ID
			}
		}
	}
	return filled != 0
}

func (r *Runner) standingFor(step store.Step) []store.StandingDocument {
	documents, err := r.Store.StandingNamedBy(step.Inputs)
	if err != nil {
		return nil
	}
	return documents
}

func (r *Runner) logPathOf(step store.Step) string {
	if strings.TrimSpace(step.LogPath) != "" {
		return step.LogPath
	}
	return turnlog.StepPath(step.TaskID, step.ID)
}
