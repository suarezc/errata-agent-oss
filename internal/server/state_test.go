package server

import (
	"encoding/json"
	"net/http"
	"sort"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/store"
)

func TestTheStateIsEverythingGoingOn(t *testing.T) {
	c := newClient(t)
	running, err := c.store.CreateTask("find three apartments under $3,000", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.store.AddStep(store.StepInput{
		TaskID: running.ID, Kind: store.KindWorker, Title: "Search the listings", Brief: "search",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.store.FinishStep(step.ID, store.StepDone, "Four of them.", ""); err != nil {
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

	var state struct {
		Owner store.Owner `json:"owner"`
		Tasks []struct {
			ID    string `json:"id"`
			Goal  string `json:"goal"`
			Steps []struct {
				ID      string `json:"id"`
				Kind    string `json:"kind"`
				Status  string `json:"status"`
				Summary string `json:"summary"`
			} `json:"steps"`
			Questions []struct {
				ID string `json:"id"`
			} `json:"questions"`
		} `json:"tasks"`
		Recent []struct {
			ID       string `json:"id"`
			Answer   string `json:"answer"`
			ClosedAt string `json:"closedAt"`
		} `json:"recent"`
		Messages []struct {
			From string `json:"from"`
			Text string `json:"text"`
		} `json:"messages"`
	}
	c.do(http.MethodGet, "/state", nil, http.StatusOK, &state)

	if len(state.Tasks) != 1 || state.Tasks[0].ID != running.ID {
		t.Fatalf("tasks = %+v", state.Tasks)
	}
	if len(state.Tasks[0].Steps) != 2 || state.Tasks[0].Steps[0].Summary != "Four of them." {
		t.Errorf("steps = %+v", state.Tasks[0].Steps)
	}
	if len(state.Recent) != 1 || state.Recent[0].ID != closed.ID ||
		state.Recent[0].Answer != "It runs out on the 19th." {
		t.Errorf("recent = %+v", state.Recent)
	}

	raw := record(c.server, newRequest(http.MethodGet, "/state")).Body.Bytes()
	var whole map[string]json.RawMessage
	if err := json.Unmarshal(raw, &whole); err != nil {
		t.Fatal(err)
	}
	if got := keysOf(whole); got != "ledger,messages,owner,recent,standing,tasks,wakes" {
		t.Errorf("the state's keys = %s", got)
	}
	var wire struct {
		Tasks  []map[string]json.RawMessage `json:"tasks"`
		Recent []map[string]json.RawMessage `json:"recent"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if got := keysOf(wire.Tasks[0]); got != "createdAt,goal,id,status,steps" {
		t.Errorf("a task's keys = %s", got)
	}
	if got := keysOf(wire.Recent[0]); got != "acts,answer,closedAt,goal,id" {
		t.Errorf("a closed task's keys = %s", got)
	}

	rec := record(c.server, newRequest(http.MethodGet, "/state"))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /state = %d", rec.Code)
	}
	if refused := record(c.server, authless(http.MethodGet, "/state")); refused.Code !=
		http.StatusUnauthorized {
		t.Errorf("GET /state without the token = %d", refused.Code)
	}
}

func TestTheStateCarriesTheStandingWakes(t *testing.T) {
	c := newClient(t)
	morning, err := c.store.AddWake(store.WakeInput{Kind: store.WakeClock,
		At: time.Date(2026, 9, 20, 11, 0, 0, 0, time.UTC), Every: "24h",
		ThresholdMin: 60, Prompt: "Remind him to take his pills.",
		Trigger: "he has not said he took them today"})
	if err != nil {
		t.Fatal(err)
	}
	stopped, err := c.store.AddWake(store.WakeInput{Kind: store.WakeCadence,
		At: time.Date(2026, 9, 20, 15, 0, 0, 0, time.UTC), Every: "2h",
		Prompt: "Check whether the build is green."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.store.EndWake(stopped.ID); err != nil {
		t.Fatal(err)
	}

	var state struct {
		Wakes []store.Wake `json:"wakes"`
	}
	raw := record(c.server, newRequest(http.MethodGet, "/state")).Body.Bytes()
	if err := json.Unmarshal(raw, &state); err != nil {
		t.Fatal(err)
	}
	if len(state.Wakes) != 1 || state.Wakes[0].ID != morning.ID {
		t.Fatalf("the state carries %+v", state.Wakes)
	}
	one := state.Wakes[0]
	if one.Kind != store.WakeClock || one.Every != "24h" || one.ThresholdMin != 60 ||
		one.Prompt != "Remind him to take his pills." ||
		one.Trigger != "he has not said he took them today" {
		t.Fatalf("the wake reads back as %+v", one)
	}
}

func keysOf(object map[string]json.RawMessage) string {
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}
