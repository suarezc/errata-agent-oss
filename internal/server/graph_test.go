package server

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/graph"
	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

type fixture struct {
	standing, task, step, document   string
	follow, other, otherStep, memory string
}

func plant(t *testing.T, c *client) fixture {
	t.Helper()
	db := c.store
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	standing, err := db.CreateStandingDocument(store.StandingInput{
		Title: "New York, October", Brief: "Two of us, mid budget.",
		Notes: "Nothing booked yet.",
	})
	must(err)
	task, err := db.CreateTask("Find a hotel in New York", store.Constraints{})
	must(err)
	step, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Read the listings",
		Brief: "find three hotels", Inputs: []string{standing.ID},
	})
	must(err)
	read := time.Now().UTC().Format(time.RFC3339)
	document, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, StepID: step.ID, Kind: store.KindEvidence,
		Title: "Three hotels under $300", Body: "The Jane, the Bowery, the Ludlow.",
		Meta: store.WithSources(nil, []store.Source{
			{URL: "https://www.booking.com/new-york?sort=price", Retrieved: read},
			{URL: "https://www.hotels.com/new-york", Retrieved: read},
		}),
	})
	must(err)
	notes := "Three hotels under $300 (seen " + document.ID + ")."
	_, _, err = db.UpdateStandingDocument(standing.ID, store.StandingUpdate{Notes: &notes})
	must(err)

	must(db.Append(store.EventTaskAmended, store.EventIDs{TaskID: task.ID},
		map[string]any{"change": "make it two nights", "when": read, "via": "whatsapp"}))

	follow, err := db.CreateTask("Book the one you found", store.Constraints{})
	must(err)
	must(db.Append(notify.EventRouted, store.EventIDs{TaskID: follow.ID}, map[string]any{
		"kind": "task", "taskId": follow.ID, "followsTaskId": task.ID,
	}))

	other, err := db.CreateTask("Renew the lease", store.Constraints{})
	must(err)
	otherStep, err := db.AddStep(store.StepInput{
		TaskID: other.ID, Kind: store.KindWorker, Title: "Read the lease",
	})
	must(err)

	memory, _, err := db.WritePreferenceFile(store.PreferenceFile{
		ID: "food-and-drink", Text: "Stated by [[user]]: **no seafood.**",
	})
	must(err)

	return fixture{
		standing: standing.ID, task: task.ID, step: step.ID, document: document.ID,
		follow: follow.ID,
		other:  other.ID, otherStep: otherStep.ID, memory: memory.ID,
	}
}

func (c *client) graph(path string) graph.Graph {
	c.t.Helper()
	var out graph.Graph
	c.do(http.MethodGet, path, nil, http.StatusOK, &out)
	return out
}

func kindOf(g graph.Graph, id string) string {
	for _, node := range g.Nodes {
		if node.ID == id {
			return node.Kind
		}
	}
	return ""
}

func hasEdge(g graph.Graph, from, to, kind string) bool {
	for _, edge := range g.Edges {
		if edge.From == from && edge.To == to && edge.Kind == kind {
			return true
		}
	}
	return false
}

func TestTheGraphCarriesTheRecord(t *testing.T) {
	c := newClient(t)
	f := plant(t, c)
	g := c.graph("/graph.json")

	for id, kind := range map[string]string{
		graph.OwnerID: graph.KindOwner,
		f.standing:    graph.KindStanding,
		f.task:        graph.KindTask,
		f.follow:      graph.KindTask,
		f.step:        graph.KindStep,
		f.document:    graph.KindDocument,
		f.memory:      graph.KindMemory,
	} {
		if got := kindOf(g, id); got != kind {
			t.Errorf("%s is %q, want a %s node", id, got, kind)
		}
	}

	booking := "source:www.booking.com/new-york"
	hotels := "source:www.hotels.com/new-york"
	for _, id := range []string{booking, hotels} {
		if kindOf(g, id) != graph.KindSource {
			t.Errorf("no source node for %s", id)
		}
	}
	for _, node := range g.Nodes {
		if node.ID == booking && node.Label != "www.booking.com" {
			t.Errorf("a source is labelled %q, want its host", node.Label)
		}
	}

	for _, want := range []graph.Edge{
		{From: f.step, To: f.task, Kind: graph.EdgeStepOf},
		{From: f.standing, To: f.step, Kind: graph.EdgeInput},
		{From: f.step, To: f.document, Kind: graph.EdgeWrote},
		{From: f.document, To: booking, Kind: graph.EdgeReadFrom},
		{From: f.document, To: hotels, Kind: graph.EdgeReadFrom},
		{From: f.standing, To: f.document, Kind: graph.EdgeDrawsOn},
		{From: f.follow, To: f.task, Kind: graph.EdgeFollows},
		{From: graph.OwnerID, To: f.task, Kind: graph.EdgeAmended},
		{From: graph.OwnerID, To: f.memory, Kind: graph.EdgeRemembers},
	} {
		if !hasEdge(g, want.From, want.To, want.Kind) {
			t.Errorf("no %s edge %s → %s", want.Kind, want.From, want.To)
		}
	}
}

func TestTheGraphCountsWhatItAnsweredWith(t *testing.T) {
	c := newClient(t)
	plant(t, c)
	g := c.graph("/graph.json")

	for kind, want := range map[string]int{
		graph.KindOwner: 1, graph.KindStanding: 1, graph.KindTask: 3,
		graph.KindStep: 2, graph.KindDocument: 1,
		graph.KindSource: 2, graph.KindMemory: 1,
	} {
		if got := g.Summary.Kinds[kind]; got != want {
			t.Errorf("%d %s nodes, want %d", got, kind, want)
		}
	}
	for kind, want := range map[string]int{
		graph.EdgeStepOf: 2, graph.EdgeInput: 1, graph.EdgeWrote: 1,
		graph.EdgeReadFrom: 2, graph.EdgeDrawsOn: 1, graph.EdgeFollows: 1,
		graph.EdgeAmended: 1, graph.EdgeRemembers: 1,
	} {
		if got := g.Summary.EdgeKinds[kind]; got != want {
			t.Errorf("%d %s edges, want %d", got, kind, want)
		}
	}
	if g.Summary.Nodes != len(g.Nodes) || g.Summary.Edges != len(g.Edges) {
		t.Errorf("the summary counts %d/%d and the graph has %d/%d",
			g.Summary.Nodes, g.Summary.Edges, len(g.Nodes), len(g.Edges))
	}
	if g.Summary.Truncated {
		t.Error("a graph this size was truncated")
	}

	ids := map[string]bool{}
	for _, node := range g.Nodes {
		ids[node.ID] = true
	}
	for _, edge := range g.Edges {
		if !ids[edge.From] || !ids[edge.To] {
			t.Errorf("edge %s %s → %s has an end that is not a node", edge.Kind, edge.From, edge.To)
		}
	}
}

func TestTheGraphNarrowsToOneTask(t *testing.T) {
	c := newClient(t)
	f := plant(t, c)
	g := c.graph("/graph.json?task=" + f.task)

	for _, id := range []string{f.task, f.step, f.document,
		f.standing, graph.OwnerID} {
		if kindOf(g, id) == "" {
			t.Errorf("%s is not in its own task's graph", id)
		}
	}

	if kindOf(g, f.follow) == "" {
		t.Error("the task that follows this one is not in its graph")
	}
	if kindOf(g, f.other) != "" || kindOf(g, f.otherStep) != "" {
		t.Error("an unrelated task is in a filtered graph")
	}
}

func TestTheGraphNarrowsToWhatCameAfterAMoment(t *testing.T) {
	c := newClient(t)
	f := plant(t, c)
	tomorrow := time.Now().UTC().Add(24 * time.Hour).Format(time.RFC3339)
	g := c.graph("/graph.json?since=" + tomorrow)

	if kindOf(g, f.task) != "" || kindOf(g, f.document) != "" {
		t.Error("work written before the moment asked for is still in the graph")
	}

	if kindOf(g, graph.OwnerID) != graph.KindOwner {
		t.Error("the owner fell out of a graph filtered by time")
	}
	if c.errorFrom(http.MethodGet, "/graph.json?since=the%20other%20day", nil,
		http.StatusBadRequest) == "" {
		t.Error("a since that is not a time was accepted")
	}
}

func TestTheGraphNeedsTheTokenAndItsPageDoesNot(t *testing.T) {
	c := newClient(t)
	if rec := record(c.server, authless(http.MethodGet, "/graph.json")); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /graph.json without a token = %d", rec.Code)
	}
	rec := record(c.server, authless(http.MethodGet, "/graph.html"))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /graph.html = %d", rec.Code)
	}
	body := rec.Body.String()
	for what, fragment := range map[string]string{
		"it is the graph page": "<title>errata-agent · the record</title>",
		"d3 is pinned to one version and comes off the one CDN": "https://cdnjs.cloudflare.com/ajax/libs/d3/7.9.0/d3.min.js",
		"it reads the route this server serves":                 "/graph.json",
		"and takes its token where the page put it":             `"errata-agent-token"`,
	} {
		if !strings.Contains(body, fragment) {
			t.Errorf("%s: the page does not carry %q", what, fragment)
		}
	}
}

func TestTheGraphPageParses(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	body := record(New(&Context{Config: Config{Token: testToken}}),
		authless(http.MethodGet, "/graph.html")).Body.String()
	open := strings.LastIndex(body, "<script>")
	shut := strings.LastIndex(body, "</script>")
	if open < 0 || shut < open {
		t.Fatal("the page carries no script")
	}
	path := filepath.Join(t.TempDir(), "graph.js")
	if err := os.WriteFile(path, []byte(body[open+len("<script>"):shut]), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, "--check", path).CombinedOutput(); err != nil {
		t.Fatalf("node --check: %v\n%s", err, out)
	}
}

func TestTheGraphDrawsTheLedgerOverTheWork(t *testing.T) {
	c := newClient(t)
	f := plant(t, c)

	owed, err := c.store.OpenEntry(store.EntryInput{
		Title: "A hotel is booked for October", Carrier: "the loop", TaskID: f.task,
	})
	if err != nil {
		t.Fatal(err)
	}
	settled, err := c.store.OpenEntry(store.EntryInput{
		Title: "The lease question is answered", TaskID: f.other,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.store.CloseEntry(settled.ID, store.EntryCompleted, "answered"); err != nil {
		t.Fatal(err)
	}

	loose, err := c.store.OpenEntry(store.EntryInput{Title: "Renew the passport"})
	if err != nil {
		t.Fatal(err)
	}

	g := c.graph("/graph.json")
	for _, id := range []string{owed.ID, settled.ID, loose.ID} {
		if got := kindOf(g, id); got != graph.KindEntry {
			t.Errorf("%s is %q, want an %s node", id, got, graph.KindEntry)
		}
	}
	if !hasEdge(g, owed.ID, f.task, graph.EdgeWrittenIn) {
		t.Errorf("no %s edge %s → %s", graph.EdgeWrittenIn, owed.ID, f.task)
	}
	if hasEdge(g, loose.ID, "", graph.EdgeWrittenIn) {
		t.Error("an entry written in no span was drawn over one")
	}

	if kindOf(g, f.follow) != graph.KindTask {
		t.Error("a span with no entry fell out of the picture")
	}

	narrowed := c.graph("/graph.json?task=" + f.task)
	if kindOf(narrowed, owed.ID) != graph.KindEntry {
		t.Error("the entry is not in its own span's graph")
	}
	if kindOf(narrowed, loose.ID) != "" {
		t.Error("an unrelated entry is in a filtered graph")
	}
}
