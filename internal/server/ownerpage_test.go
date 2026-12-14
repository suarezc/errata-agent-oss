package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/notify"
	"errata-agent/internal/owner"
	"errata-agent/internal/session"
	"errata-agent/internal/store"
)

func ownerKey(t *testing.T, c *client) string {
	t.Helper()
	key, err := owner.Key(c.store)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func post(server *Server, path string, form url.Values) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return record(server, req)
}

func (c *client) postIn(path string, form url.Values) *httptest.ResponseRecorder {
	c.t.Helper()
	cookie, err := session.Mint(c.store)
	if err != nil {
		c.t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.AddCookie(cookie)
	return record(c.server, req)
}

func (c *client) page(path string) *httptest.ResponseRecorder {
	c.t.Helper()
	cookie, err := session.Mint(c.store)
	if err != nil {
		c.t.Fatal(err)
	}
	return record(c.server, with(cookie, http.MethodGet, path))
}

func waiting(t *testing.T, c *client) (store.Task, store.Task, store.Artifact) {
	t.Helper()
	asking, err := c.store.CreateTask(
		"book a table at Lucia for Thursday\n\nAmended Thursday 3:12 PM: make it Friday",
		store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.store.Append(store.EventTaskAmended, store.EventIDs{TaskID: asking.ID},
		map[string]any{"change": "make it Friday", "when": "Thursday 3:12 PM",
			"via": "channel"}); err != nil {
		t.Fatal(err)
	}

	ordering, err := c.store.CreateTask("order the replacement parts", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.store.AddStep(store.StepInput{
		TaskID: ordering.ID, Kind: store.KindWorker, Title: "Fill in the checkout",
		Brief: "order them", Consequential: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.store.FinishStep(step.ID, store.StepDone, "the checkout is filled in", ""); err != nil {
		t.Fatal(err)
	}
	shot, err := c.store.AddArtifact(store.ArtifactInput{
		TaskID: ordering.ID, StepID: step.ID, Kind: store.KindEvidence,
		Title: "The checkout page", Body: "Order total $499.20",
		Meta: map[string]any{"path": "shot.png", "contentType": "image/png"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.dir, "shot.png"), []byte("PNG-BYTES"), 0o600); err != nil {
		t.Fatal(err)
	}
	return asking, ordering, shot
}

func TestTheOwnersSecretIsMadeOnceAndStaysOffEveryAddress(t *testing.T) {
	c := newClient(t)
	key := ownerKey(t, c)
	if len(key) != 2*owner.KeyBytes {
		t.Fatalf("the owner secret is %q", key)
	}
	if again := ownerKey(t, c); again != key {
		t.Fatalf("the owner secret changed from %s to %s", key, again)
	}
	rec := c.page(owner.Path)
	if rec.Code != http.StatusOK {
		t.Fatalf("the owner page = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), key) {
		t.Errorf("the page carries the owner's secret:\n%s", rec.Body.String())
	}
	if url := owner.URL(c.store); strings.Contains(url, key) || !strings.HasSuffix(url, owner.Path) {
		t.Errorf("the owner's address is %q", url)
	}
}

func TestAKeyInTheAddressGoesNowhereAndIsNotHeard(t *testing.T) {
	c := newClient(t)
	asking, _, shot := waiting(t, c)
	wrong := strings.Repeat("0", 2*owner.KeyBytes)
	for _, path := range []string{
		owner.Under + wrong,
		owner.Under + wrong + "/tasks/" + asking.ID,
		owner.Under + wrong + "/artifacts/" + shot.ID + "/file",
	} {
		rec := c.page(path)
		if rec.Code != http.StatusSeeOther {
			t.Errorf("GET %s = %d, want a redirect to the front door", path, rec.Code)
		}
		if got := rec.Header().Get("Location"); got != owner.Path {
			t.Errorf("GET %s went to %q", path, got)
		}
	}
	for _, path := range []string{
		owner.Under + wrong + "/tasks/" + asking.ID + "/answer",
		owner.Under + wrong + "/tasks/" + asking.ID + "/cancel",
	} {
		if rec := post(c.server, path, url.Values{"answer": {"two"}}); rec.Code ==
			http.StatusOK || rec.Code == http.StatusSeeOther {
			t.Errorf("POST %s = %d, want a refusal", path, rec.Code)
		}
	}

	heard, err := c.store.EventsOfType(notify.EventInbound, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(heard) != 0 {
		t.Errorf("a keyed address was heard %d times", len(heard))
	}
}

func TestTheOwnerPageIsWhatIsWaitingAndWhatIsRunning(t *testing.T) {
	c := newClient(t)
	asking, ordering, _ := waiting(t, c)

	running, err := c.store.CreateTask("map the eight apartments", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.store.AddStep(store.StepInput{
		TaskID: running.ID, Kind: store.KindWorker, Title: "Read the listings", Brief: "read",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.store.FinishStep(step.ID, store.StepDone, "Eight of them.", ""); err != nil {
		t.Fatal(err)
	}

	if _, err := c.store.AddStep(store.StepInput{
		TaskID: running.ID, Kind: store.KindWorker, Title: "Write them up",
		Brief: "write them up", Depends: []string{step.ID},
	}); err != nil {
		t.Fatal(err)
	}
	closed, err := c.store.CreateTask("when does my prescription run out", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.store.AddArtifact(store.ArtifactInput{
		TaskID: closed.ID, Kind: store.KindAnswer, Title: "Answer",
		Body: "It runs out on the 19th.",
	}); err != nil {
		t.Fatal(err)
	}

	rec := c.page(owner.Path)
	if rec.Code != http.StatusOK {
		t.Fatalf("the owner page = %d: %s", rec.Code, rec.Body.String())
	}
	page := rec.Body.String()
	for _, want := range []string{

		`action="` + owner.Under + "tasks/" + asking.ID + `/answer"`,
		`action="` + owner.Under + "tasks/" + running.ID + `/answer"`,

		"map the eight apartments",
		"Eight of them.",
		`action="` + owner.Under + "tasks/" + running.ID + `/cancel"`,

		"It runs out on the 19th.",

		"<a href=\"" + owner.Under + "tasks/" + asking.ID + "\">" +
			"book a table at Lucia for Thursday</a>",

		`href="` + owner.Under + "tasks/" + ordering.ID + `"`,
		`href="` + owner.Under + "tasks/" + closed.ID + `"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the owner page does not carry %q:\n%s", want, page)
		}
	}

	for _, never := range []string{testToken, "<script", "Authorization", "fetch(",
		"Thursday Amended"} {
		if strings.Contains(page, never) {
			t.Errorf("the owner page carries %q:\n%s", never, page)
		}
	}
}

func TestTheTaskPageIsOneTaskWholeAndServesItsFiles(t *testing.T) {
	c := newClient(t)
	asking, ordering, _ := waiting(t, c)

	rec := c.page(owner.Under + "tasks/" + asking.ID)
	if rec.Code != http.StatusOK {
		t.Fatalf("the task page = %d: %s", rec.Code, rec.Body.String())
	}
	page := rec.Body.String()
	for _, want := range []string{
		"book a table at Lucia for Thursday",

		"make it Friday",

		`action="` + owner.Under + "tasks/" + asking.ID + `/answer"`,
		`<a href="` + owner.Path + `">`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the task page does not carry %q:\n%s", want, page)
		}
	}

	if strings.Contains(page, "Thursday Amended") {
		t.Errorf("the amendment is written into the goal on the page:\n%s", page)
	}

	for _, never := range []string{testToken, "<script", "tool_call", "turns"} {
		if strings.Contains(page, never) {
			t.Errorf("the task page carries %q:\n%s", never, page)
		}
	}

	other := c.page(owner.Under + "tasks/" + ordering.ID).Body.String()
	if !strings.Contains(other, "The checkout page") {
		t.Errorf("the other task's page does not list what it made:\n%s", other)
	}
	artifacts, err := c.store.ListArtifacts(ordering.ID)
	if err != nil {
		t.Fatal(err)
	}
	served := 0
	for _, artifact := range artifacts {
		if path, _ := artifact.Meta["path"].(string); path == "" {
			continue
		}
		file := c.page(owner.Under + "artifacts/" + artifact.ID + "/file")
		if file.Code != http.StatusOK || file.Body.String() != "PNG-BYTES" {
			t.Fatalf("the file through the owner key = %d %q", file.Code, file.Body.String())
		}
		if got := file.Header().Get("Content-Type"); got != "image/png" {
			t.Errorf("the file's content type = %q", got)
		}
		served++
	}
	if served != 1 {
		t.Fatalf("%d files were served", served)
	}

	if rec := c.page(owner.Under + "tasks/tNope"); rec.Code != http.StatusNotFound {
		t.Errorf("a task that does not exist = %d", rec.Code)
	}
}

func TestCancellingThroughTheOwnerPage(t *testing.T) {
	c := newClient(t)
	asking, _, _ := waiting(t, c)

	stop := c.postIn(owner.Under+"tasks/"+asking.ID+"/cancel",
		url.Values{"back": {"task"}})
	if stop.Code != http.StatusSeeOther {
		t.Fatalf("cancelling = %d: %s", stop.Code, stop.Body.String())
	}
	if got := stop.Header().Get("Location"); got != owner.Under+"tasks/"+asking.ID {
		t.Errorf("it sent the browser to %q", got)
	}
	c.core.Wait()
	cancelled, err := c.store.GetTask(asking.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != store.TaskCancelled {
		t.Fatalf("the task is %s", cancelled.Status)
	}
	if via := viaOf(t, c, "task.cancelled"); via != "owner-page" {
		t.Errorf("the cancel was recorded as via %q", via)
	}
}

func TestStatusSaysWhereTheOwnerPageIs(t *testing.T) {
	c := newClient(t)
	var status struct {
		Owner struct {
			URL string `json:"url"`
		} `json:"owner"`
	}
	c.do(http.MethodGet, "/status", nil, http.StatusOK, &status)
	if !strings.HasSuffix(status.Owner.URL, owner.Path) {
		t.Errorf("status.owner.url = %q", status.Owner.URL)
	}
	if strings.Contains(status.Owner.URL, ownerKey(t, c)) {
		t.Errorf("status.owner.url carries the owner's secret: %q", status.Owner.URL)
	}
}

func viaOf(t *testing.T, c *client, eventType string) string {
	t.Helper()
	events, err := c.store.EventsOfType(eventType, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) == 0 {
		t.Fatalf("no %s event was written", eventType)
	}
	var payload struct {
		Via string `json:"via"`
	}
	if err := json.Unmarshal(events[len(events)-1].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	return payload.Via
}

func TestTheOwnerPageShowsWhatIsOwed(t *testing.T) {
	c := newClient(t)
	asking, _, _ := waiting(t, c)

	empty := c.page(owner.Path).Body.String()
	if !strings.Contains(empty, "Nothing is owed.") {
		t.Error("an empty ledger says nothing at all on the page")
	}
	if !strings.Contains(empty, esc(asking.ID)) {
		t.Error("a span with no entry is not on the page")
	}

	if _, err := c.store.OpenEntry(store.EntryInput{
		Title:   "A table at Lucia is booked for Thursday",
		Carrier: "the loop", TaskID: asking.ID,
	}); err != nil {
		t.Fatal(err)
	}
	settled, err := c.store.OpenEntry(store.EntryInput{
		Title: "The parts question is answered", TaskID: asking.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.store.CloseEntry(settled.ID, store.EntryCompleted, "answered"); err != nil {
		t.Fatal(err)
	}

	body := c.page(owner.Path).Body.String()
	if !strings.Contains(body, "A table at Lucia is booked for Thursday") {
		t.Error("what the agent owes is not on the owner's page")
	}

	if !strings.Contains(body, esc(owner.Under+"tasks/"+asking.ID)) {
		t.Errorf("the entry does not link to the span it was written in: %s", body)
	}
	if !strings.Contains(body, esc(asked(asking.Goal))) {
		t.Error("the link to the work does not say what the work is")
	}
	if !strings.Contains(body, "the loop") {
		t.Error("the page does not say who is carrying it")
	}

	if strings.Contains(body, "The parts question is answered") {
		t.Error("a settled entry is still on the owner's page")
	}

	if owed, running := strings.Index(body, "<h2>Owed</h2>"),
		strings.Index(body, "<h2>Running</h2>"); owed < 0 || owed > running {
		t.Errorf("Owed is at %d and Running at %d", owed, running)
	}
}
