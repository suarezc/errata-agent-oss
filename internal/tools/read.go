package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const (
	readDocument   = "document"
	readStep       = "step"
	readMessage    = "message"
	readStanding   = "standing"
	readPreference = "preference"
	readEntry      = "entry"
	readTask       = "task"
	readWake       = "wake"
)

var (
	ledgerID   = regexp.MustCompile(`^` + store.IDPattern("entry") + `$`)
	taskID     = regexp.MustCompile(`^` + store.IDPattern("task") + `$`)
	wakeID     = regexp.MustCompile(`^` + store.IDPattern("wake") + `$`)
	stepID     = regexp.MustCompile(`^` + store.IDPattern("step") + `$`)
	messageKey = regexp.MustCompile(`^msg([0-9]+)$`)
)

// ReadRecord answers the whole of anything search_record or standing_list names,
// and every ledger entry, task and wake. Every seat reads every id.
func ReadRecord(db *store.Store, id string, progress StepProgress) string {
	id = strings.TrimSpace(id)
	if id == "" {
		return schema.Answer(schema.ReadResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven})
	}
	id = db.ResolveID(id)
	switch {
	case ledgerID.MatchString(id):
		return schema.Answer(readLedgerEntry(db, id))
	case taskID.MatchString(id):
		return schema.Answer(readWholeTask(db, id, progress))
	case wakeID.MatchString(id):
		return schema.Answer(readWholeWake(db, id))
	case stepID.MatchString(id):
		return schema.Answer(readWholeStep(db, id))
	case messageKey.MatchString(id):
		return schema.Answer(readWholeMessage(db, id))
	case id == store.OwnerLink:
		id = store.OwnerID
	}
	artifact, err := db.GetArtifact(id)
	switch {
	case err == nil:
		text := artifact.Body
		if answer, _ := artifact.Meta["answer"].(string); artifact.Kind == store.KindQuestion &&
			strings.TrimSpace(answer) != "" {
			text += "\n\nThe owner answered: " + answer
		}
		return schema.Answer(schema.ReadResult{Status: schema.StatusOK, ID: artifact.ID,
			Kind: readDocument, Title: artifact.Title, URL: store.PageURL(artifact.Meta),
			Text: text})
	case !errors.Is(err, store.ErrNotFound):
		return schema.Answer(readFailed(id, readDocument, err))
	}
	if named := db.ResolveLink(id); named != "" {
		id = named
	}
	document, err := db.GetStandingDocument(id)
	if err == nil {
		return schema.Answer(schema.ReadResult{Status: schema.StatusOK, ID: id,
			Kind: readStanding, Title: document.Title, Text: prompts.StandingText(document)})
	}
	if _, raw, err := db.PreferenceFile(id); err == nil {
		return schema.Answer(schema.ReadResult{Status: schema.StatusOK, ID: id,
			Kind: readPreference, Text: strings.TrimRight(raw, "\n")})
	}
	return schema.Answer(schema.ReadResult{Status: schema.StatusNotFound, ID: id})
}

func readFailed(id, kind string, err error) schema.ReadResult {
	return schema.ReadResult{Status: schema.StatusError, ID: id, Kind: kind,
		Reason: schema.ReasonStoreError, Detail: err.Error()}
}

func readLedgerEntry(db *store.Store, id string) schema.ReadResult {
	entry, err := db.GetEntry(id)
	if err != nil {
		return schema.ReadResult{Status: schema.StatusNotFound, ID: id, Kind: readEntry}
	}
	var b strings.Builder
	prompts.LedgerEntry(&b, entry, OwnerZone(db))
	return schema.ReadResult{Status: schema.StatusOK, ID: id, Kind: readEntry,
		Text: strings.TrimRight(b.String(), "\n"), Blocks: blocking(db, id)}
}

func readWholeWake(db *store.Store, id string) schema.ReadResult {
	wake, err := db.GetWake(id)
	if err != nil {
		return schema.ReadResult{Status: schema.StatusNotFound, ID: id, Kind: readWake}
	}
	var b strings.Builder
	prompts.WakeEntry(&b, wake, OwnerZone(db))
	return schema.ReadResult{Status: schema.StatusOK, ID: id, Kind: readWake,
		Text: strings.TrimRight(b.String(), "\n")}
}

func readWholeTask(db *store.Store, id string, progress StepProgress) schema.ReadResult {
	task, err := db.GetTask(id)
	if err != nil {
		return schema.ReadResult{Status: schema.StatusNotFound, ID: id, Kind: readTask}
	}
	steps, err := db.ListSteps(task.ID)
	if err != nil {
		return readFailed(id, readTask, err)
	}
	shown := make([]prompts.TaskStep, 0, len(steps))
	for _, step := range steps {
		one := prompts.TaskStep{Step: step}
		if step.Status == store.StepClaimed && progress != nil {
			one.Progress = progress(step.ID)
		}
		shown = append(shown, one)
	}
	var b strings.Builder
	prompts.WriteTask(&b, task, shown, OwnerZone(db))
	return schema.ReadResult{Status: schema.StatusOK, ID: id, Kind: readTask,
		Text: strings.TrimRight(b.String(), "\n")}
}

const StepShotsShown = 3

// stepShots lists a step's latest screenshots, newest first, each with what it
// shows, how it was taken and the action it was taken after, so a screenshot can be
// found to send the owner.
func stepShots(db *store.Store, step store.Step) []string {
	artifacts, err := db.ListArtifacts(step.TaskID)
	if err != nil {
		return nil
	}
	var shots []string
	for i := len(artifacts) - 1; i >= 0 && len(shots) < StepShotsShown; i-- {
		artifact := artifacts[i]
		kind, _ := artifact.Meta["contentType"].(string)
		if artifact.Kind != store.KindEvidence || artifact.StepID == nil ||
			*artifact.StepID != step.ID || kind != "image/png" {
			continue
		}
		after := "the page"
		if _, taken, ok := strings.Cut(artifact.Body, "Taken after: "); ok {
			after = strings.TrimSpace(taken)
		}
		view, _ := artifact.Meta["view"].(string)
		taken, _ := artifact.Meta["taken"].(string)
		if view == "" || taken == "" {
			shots = append(shots, fmt.Sprintf("screenshot %s, taken after %s", artifact.ID, after))
			continue
		}
		shots = append(shots, fmt.Sprintf("screenshot %s: %s, %s after %s", artifact.ID,
			prompts.ShotView(view), prompts.ShotTaken(taken), after))
	}
	return shots
}

func readWholeStep(db *store.Store, id string) schema.ReadResult {
	step, err := db.GetStep(id)
	if err != nil {
		return schema.ReadResult{Status: schema.StatusNotFound, ID: id, Kind: readStep}
	}
	lines := []string{"task: " + step.TaskID, "status: " + string(step.Status)}
	for _, part := range [][2]string{{"brief", step.Brief}, {"summary", step.Summary},
		{"detail", step.ResultDetail}} {
		if text := strings.TrimSpace(part[1]); text != "" {
			lines = append(lines, part[0]+": "+text)
		}
	}
	lines = append(lines, stepShots(db, step)...)
	return schema.ReadResult{Status: schema.StatusOK, ID: id, Kind: readStep,
		Title: step.Title, Text: strings.Join(lines, "\n")}
}

func readWholeMessage(db *store.Store, id string) schema.ReadResult {
	n, _ := strconv.ParseInt(messageKey.FindStringSubmatch(id)[1], 10, 64)
	event, err := db.EventAt(n)
	if err != nil || event.Type != store.MessageEvents.Inbound &&
		event.Type != store.MessageEvents.Outbound {
		return schema.ReadResult{Status: schema.StatusNotFound, ID: id, Kind: readMessage}
	}
	var said struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal(event.Payload, &said)
	who := "this agent"
	if event.Type == store.MessageEvents.Inbound {
		who = "the owner"
	}
	return schema.ReadResult{Status: schema.StatusOK, ID: id, Kind: readMessage,
		Title: fmt.Sprintf("From %s at %s", who, event.At),
		Text:  said.Text}
}

const (
	// MemoryFilesHanded is how many memory files a worker starts with at most.
	MemoryFilesHanded = 5

	// MemoryCharsHanded caps the files a worker starts with at about 8,000
	// tokens, at four characters a token.
	MemoryCharsHanded = 32000
)

// MemoryFiles ranks the memory files for query the way search_record ranks its
// subjects and reads up to n of them whole, best first. It stops at the first
// file that would take the total past chars, and answers how many it left out.
func MemoryFiles(ctx context.Context, db *store.Store, query string, n, chars int) ([]prompts.MemoryFile, int) {
	words := terms(query)
	if len(words) == 0 || n <= 0 {
		return nil, 0
	}
	found, err := db.Search(ctx, store.SearchQuery{Text: strings.TrimSpace(query), Words: words,
		Subjects: n})
	if err != nil {
		return nil, 0
	}
	out, seen, total := []prompts.MemoryFile{}, map[string]bool{}, 0
	for i, hit := range found.Subjects {
		if seen[hit.ID] {
			continue
		}
		seen[hit.ID] = true
		file, ok := readMemoryFile(db, hit)
		if !ok {
			continue
		}
		if total+len(file.Text) > chars {
			left := map[string]bool{}
			for _, rest := range found.Subjects[i:] {
				left[rest.ID] = true
			}
			return out, len(left)
		}
		total += len(file.Text)
		out = append(out, file)
	}
	return out, 0
}

func readMemoryFile(db *store.Store, hit store.RecordHit) (prompts.MemoryFile, bool) {
	if document, err := db.GetStandingDocument(hit.ID); err == nil {
		return prompts.MemoryFile{ID: document.ID, Title: document.Title, Updated: document.UpdatedAt,
			Text: prompts.StandingText(document)}, true
	}
	title, text, ok := memoryFile(db, hit.ID)
	return prompts.MemoryFile{ID: hit.ID, Title: title, Updated: hit.At, Text: text}, ok
}

func memoryFile(db *store.Store, id string) (string, string, bool) {
	if named := db.ResolveLink(id); named != "" {
		id = named
	}
	if document, err := db.GetStandingDocument(id); err == nil {
		return document.Title, prompts.StandingText(document), true
	}
	if file, raw, err := db.PreferenceFile(id); err == nil {
		return file.ID, strings.TrimRight(raw, "\n"), true
	}
	return "", "", false
}
