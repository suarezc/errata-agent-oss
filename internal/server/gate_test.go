package server

import (
	"net/http"
	"strings"
	"testing"

	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

const spendBrief = "recommend where the Q3 ad budget should go and put the spend to me"

func spendScript() []model.MockRule {
	return []model.MockRule{
		{When: spendBrief, Unless: "<call_output",
			Call: model.Calls("search_record", `{"query":"roas by channel instagram","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`)},
		{When: spendBrief,
			Reply: "Instagram carries the highest paid return on the smallest paid " +
				"budget. Put $500.00 of Q3 ad budget into Instagram Ads, on the " +
				"account already on file — it is spent as the campaign runs. Shall I?"},
	}
}

const readBrief = "read the report and say what it means"

func pausingScript() []model.MockRule {
	return []model.MockRule{

		{When: "The owner answered your question", Reply: "The owner says the budget comes out of Search, so the reading carried on from there."},
		{When: readBrief, Reply: "Which channel should the budget come out of?"},
	}
}

func TestCancelSkipsWhatHasNotStarted(t *testing.T) {
	c := newClient(t, pausingScript()...)
	task := c.ingest(readBrief)
	c.waitFor(task.ID, "the run to end on a question",
		func(th core.Thread) bool {
			return len(th.Steps) == 1 && th.Steps[0].Status == store.StepDone
		})

	if _, err := c.store.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Draft the memo",
		Brief: "draft the memo from what the reading found",
	}); err != nil {
		t.Fatal(err)
	}
	thread := c.thread(task.ID)
	pending := 0
	for _, step := range thread.Steps {
		if step.Status == store.StepPending {
			pending++
		}
	}
	if pending != 1 {
		t.Fatalf("pending steps = %d, want the one still to run", pending)
	}

	if thread.Task.Status != store.TaskOpen {
		t.Fatalf("task = %s over a step it put on the clock", thread.Task.Status)
	}

	var cancelled store.Task
	c.do(http.MethodPost, "/tasks/"+task.ID+"/cancel", nil, http.StatusOK, &cancelled)
	if cancelled.Status != store.TaskCancelled {
		t.Fatalf("task = %s", cancelled.Status)
	}
	after := c.thread(task.ID)
	skipped := 0
	for _, step := range after.Steps {
		if step.Status == store.StepSkipped {
			skipped++
		}
	}
	if skipped != 1 {
		t.Errorf("skipped = %d, want the one that had not started", skipped)
	}
	if !eventTypes(after.Events)[core.EventTaskCancelled] {
		t.Error("no task.cancelled event")
	}

	if !hasKind(after.Artifacts, store.KindReport) {
		t.Error("a cancelled task closed without a report")
	}
}

func TestCredentialsNeverComeBackOutOfTheAPI(t *testing.T) {
	c := newClient(t)
	const secret = "sk-live-do-not-log-me"
	c.do(http.MethodPost, "/credentials", map[string]any{
		"host": "adspend", "username": "Ad account", "secret": secret,
	}, http.StatusOK, nil)

	var listed []store.Account
	c.do(http.MethodGet, "/credentials", nil, http.StatusOK, &listed)
	if len(listed) != 1 || listed[0].Host != "adspend" {
		t.Fatalf("credentials = %+v", listed)
	}

	body := c.raw(http.MethodGet, "/credentials")
	if strings.Contains(body, secret) {
		t.Fatalf("the credential list carries the secret: %s", body)
	}
	if strings.Contains(body, "secret") {
		t.Errorf("the credential list has a secret field at all: %s", body)
	}
}

func TestAnAccountCanBeTakenOffTheFile(t *testing.T) {
	c := newClient(t)
	var stored store.Account
	c.do(http.MethodPost, "/credentials", map[string]any{
		"host": "wanderlog.com", "username": "alex@errata.example", "secret": "hunter2",
	}, http.StatusOK, &stored)

	var removed store.Account
	c.do(http.MethodDelete, "/credentials/"+stored.ID, nil, http.StatusOK, &removed)
	if removed.Host != "wanderlog.com" {
		t.Errorf("what came back = %+v", removed)
	}

	var listed []store.Account
	c.do(http.MethodGet, "/credentials", nil, http.StatusOK, &listed)
	if len(listed) != 0 {
		t.Errorf("the account is still on file: %+v", listed)
	}

	if _, found, err := c.store.NamedLogin(removed.ID); err != nil || found {
		t.Errorf("the login is still readable (found=%v, err=%v)", found, err)
	}
	events, err := c.store.EventsOfType(core.EventCredentialDeleted, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || !strings.Contains(string(events[0].Payload), "wanderlog.com") {
		t.Fatalf("credential.deleted = %+v", events)
	}
	if strings.Contains(string(events[0].Payload), "hunter2") {
		t.Errorf("the event carries the value: %s", events[0].Payload)
	}

	c.do(http.MethodDelete, "/credentials/c99", nil, http.StatusNotFound, nil)
}

func TestTheAPINeedsTheToken(t *testing.T) {
	c := newClient(t)
	rec := record(c.server, authless(http.MethodGet, "/tasks"))
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("an unauthenticated request = %d", rec.Code)
	}

	page := record(c.server, authless(http.MethodGet, "/"))
	if page.Code != http.StatusOK {
		t.Errorf("the approval page = %d", page.Code)
	}
	if !strings.Contains(page.Body.String(), "Server token") {
		t.Error("the page does not ask for a token")
	}
}

func hasKind(artifacts []store.Artifact, kind store.ArtifactKind) bool {
	for _, a := range artifacts {
		if a.Kind == kind {
			return true
		}
	}
	return false
}

func payloadOf(events []store.Event, eventType string) []byte {
	for _, e := range events {
		if e.Type == eventType {
			return e.Payload
		}
	}
	return nil
}

func hasPayload(events []store.Event, eventType, fragment string) bool {
	for _, e := range events {
		if e.Type == eventType && strings.Contains(string(e.Payload), fragment) {
			return true
		}
	}
	return false
}

func countEvents(events []store.Event, eventType string) int {
	n := 0
	for _, e := range events {
		if e.Type == eventType {
			n++
		}
	}
	return n
}
