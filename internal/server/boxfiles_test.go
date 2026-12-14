package server

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"errata-agent/internal/boxes"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

const (
	boxAddress = "192.0.2.1"
	boxChannel = "channel/main.jsonl"
)

type boxCall struct {
	c     *client
	task  store.Task
	token string
	done  func()
}

// openBoxCall leases a box to boxChannel and opens a call for one command on it.
func openBoxCall(t *testing.T, c *client) *boxCall {
	t.Helper()
	name := boxes.DefaultNames.Name(9300, "abcdef012345")
	if _, err := c.store.MintBox(9300, name, "abcdef012345", "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.store.BoxReady(name, "abcdef012345", boxAddress); err != nil {
		t.Fatal(err)
	}
	if _, taken, err := c.store.LeaseBoxTo(boxChannel, "", ""); err != nil || !taken {
		t.Fatalf("the lease: %v %v", taken, err)
	}
	task, err := c.store.CreateTask("keep a food diary of the New York trip", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.store.AddStep(store.StepInput{TaskID: task.ID, Kind: store.KindWorker,
		Title: "Make the diary", Brief: "make the diary"})
	if err != nil {
		t.Fatal(err)
	}
	_, token, done, err := c.core.Runner.OpenBoxCall(task, step, boxChannel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(done)
	return &boxCall{c: c, task: task, token: token, done: done}
}

func (b *boxCall) ask(method, path, token, remote string, body []byte) *httptest.ResponseRecorder {
	b.c.t.Helper()
	req := httptest.NewRequest(method, path, bytes.NewReader(body))
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.RemoteAddr = remote
	rec := httptest.NewRecorder()
	b.c.server.ServeHTTP(rec, req)
	return rec
}

func (b *boxCall) fromBox(method, path string, body []byte) *httptest.ResponseRecorder {
	return b.ask(method, path, b.token, boxAddress+":40000", body)
}

func TestBoxRoutesRefuseEveryRequestThatIsNotFromTheLeasedBox(t *testing.T) {
	c := newClient(t)
	call := openBoxCall(t, c)
	for _, tc := range []struct {
		what, token, remote string
	}{
		{"no token", "", boxAddress + ":40000"},
		{"the admin token", testToken, boxAddress + ":40000"},
		{"a made-up token", "0123456789abcdef0123456789abcdef", boxAddress + ":40000"},
		{"another address", call.token, "192.0.2.99:40000"},
	} {
		if rec := call.ask(http.MethodGet, "/box/files", tc.token, tc.remote, nil); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: GET /box/files = %d: %s", tc.what, rec.Code, rec.Body.String())
		}
	}
	if rec := call.fromBox(http.MethodGet, "/box/files", nil); rec.Code != http.StatusOK {
		t.Fatalf("the box: GET /box/files = %d: %s", rec.Code, rec.Body.String())
	}
	call.done()
	if rec := call.fromBox(http.MethodGet, "/box/files", nil); rec.Code != http.StatusUnauthorized {
		t.Errorf("after the command returned: GET /box/files = %d", rec.Code)
	}
}

func TestABoxTokenReachesOnlyTheRoutesTheCLINeeds(t *testing.T) {
	c := newClient(t)
	call := openBoxCall(t, c)
	if rec := call.fromBox(http.MethodGet, "/status", nil); rec.Code != http.StatusOK {
		t.Errorf("GET /status = %d: %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/vault", "/tasks", "/owner"} {
		if rec := call.fromBox(http.MethodGet, path, nil); rec.Code != http.StatusForbidden {
			t.Errorf("GET %s = %d", path, rec.Code)
		}
	}
	if rec := call.fromBox(http.MethodPost, "/tasks", []byte(`{"goal":"x"}`)); rec.Code != http.StatusForbidden {
		t.Errorf("POST /tasks = %d", rec.Code)
	}
}

func TestABoxPutsGetsFindsAndSendsAFile(t *testing.T) {
	c := newClient(t)
	heard := watchMoments(t, c)
	call := openBoxCall(t, c)

	pdf := []byte("%PDF-1.4\n%%EOF\n")
	rec := call.fromBox(http.MethodPost, "/box/files?"+url.Values{
		"name": {"nyc food diary.pdf"}, "description": {"What was eaten in New York"}}.Encode(), pdf)
	if rec.Code != http.StatusOK {
		t.Fatalf("put = %d: %s", rec.Code, rec.Body.String())
	}
	var put boxFileRow
	if err := json.Unmarshal(rec.Body.Bytes(), &put); err != nil || put.ID == "" ||
		put.Name != "nyc food diary.pdf" || put.Type != "application/pdf" {
		t.Fatalf("put answered %s (%v)", rec.Body.String(), err)
	}

	rec = call.fromBox(http.MethodGet, "/box/files/"+put.ID, nil)
	if rec.Code != http.StatusOK || !bytes.Equal(rec.Body.Bytes(), pdf) ||
		!strings.Contains(rec.Header().Get("Content-Disposition"), `filename="nyc food diary.pdf"`) ||
		rec.Header().Get("X-Errata-Id") != put.ID {
		t.Fatalf("get = %d %v: %q", rec.Code, rec.Header(), rec.Body.String())
	}
	if rec := call.fromBox(http.MethodGet, "/box/files/artifact-NOSUCH", nil); rec.Code != http.StatusNotFound {
		t.Errorf("get of no file = %d", rec.Code)
	}

	rec = call.fromBox(http.MethodGet, "/box/files?q=eaten+york", nil)
	var found struct{ Files []boxFileRow }
	if err := json.Unmarshal(rec.Body.Bytes(), &found); err != nil || len(found.Files) != 1 || found.Files[0].ID != put.ID {
		t.Fatalf("find = %d: %s", rec.Code, rec.Body.String())
	}

	rec = call.fromBox(http.MethodPost, "/box/files/"+put.ID+"/send", []byte(`{"text":"The diary"}`))
	if rec.Code != http.StatusOK {
		t.Fatalf("send = %d: %s", rec.Code, rec.Body.String())
	}
	var sent map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &sent)
	if sent["attached"] != runner.AttachedFile {
		t.Errorf("send answered %s", rec.Body.String())
	}
	moment := heard.next(t)
	if moment.Body != "The diary" || moment.Media == "" {
		t.Fatalf("the owner heard %+v", moment)
	}

	link, err := url.Parse(moment.Media)
	if err != nil {
		t.Fatal(err)
	}
	shared := httptest.NewRequest(http.MethodGet, link.RequestURI(), nil)
	served := httptest.NewRecorder()
	c.server.ServeHTTP(served, shared)
	if served.Code != http.StatusOK || !bytes.Equal(served.Body.Bytes(), pdf) ||
		!strings.Contains(served.Header().Get("Content-Disposition"), `filename="nyc food diary.pdf"`) {
		t.Errorf("the carrier's link %s = %d %v", link.RequestURI(), served.Code, served.Header())
	}

	events, err := c.store.EventsForTask(call.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, event := range events {
		kinds[event.Type]++
	}
	if kinds[runner.EventFilePut] != 1 || kinds[runner.EventFileSent] != 1 {
		t.Errorf("the task's events are %v", kinds)
	}
}

func TestABoxPictureIsKeptForTheCommandThatShowedIt(t *testing.T) {
	c := newClient(t)
	call := openBoxCall(t, c)
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	rec := call.fromBox(http.MethodPost, "/box/pictures?note=eggs.png", picture.Bytes())
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"shown":1`) {
		t.Fatalf("pictures = %d: %s", rec.Code, rec.Body.String())
	}
	rec = call.fromBox(http.MethodPost, "/box/pictures?note=notes.txt", []byte("not a picture"))
	if rec.Code == http.StatusOK {
		body, _ := io.ReadAll(rec.Body)
		t.Errorf("text was shown as a picture: %s", body)
	}
}
