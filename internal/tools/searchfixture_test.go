package tools

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"errata-agent/internal/store"
)

type fixture struct {
	Standing []fixtureStanding `json:"standing"`
	Tasks    []fixtureTask     `json:"tasks"`
	Messages []fixtureMessage  `json:"messages"`
	Notes    []fixtureNote     `json:"notes"`
}

type fixtureStanding struct {
	Ref     string   `json:"ref"`
	ID      string   `json:"id"`
	Kind    string   `json:"kind"`
	Title   string   `json:"title"`
	Aliases []string `json:"aliases"`
	At      string   `json:"at"`
	Brief   string   `json:"brief"`
	Notes   string   `json:"notes"`
}

type fixtureTask struct {
	Ref       string            `json:"ref"`
	Goal      string            `json:"goal"`
	At        string            `json:"at"`
	Steps     []fixtureStep     `json:"steps"`
	Artifacts []fixtureArtifact `json:"artifacts"`
}

type fixtureStep struct {
	Ref     string `json:"ref"`
	Title   string `json:"title"`
	Brief   string `json:"brief"`
	Summary string `json:"summary"`
	At      string `json:"at"`
}

type fixtureArtifact struct {
	Ref   string `json:"ref"`
	Kind  string `json:"kind"`
	Step  string `json:"step"`
	Title string `json:"title"`
	At    string `json:"at"`

	Retrieved string `json:"retrieved"`
	Body      string `json:"body"`

	Answer string `json:"answer"`
}

type fixtureMessage struct {
	Ref  string `json:"ref"`
	From string `json:"from"`
	Task string `json:"task"`
	At   string `json:"at"`
	Text string `json:"text"`
}

type fixtureNote struct {
	Ref      string `json:"ref"`
	Host     string `json:"host"`
	TaskType string `json:"task_type"`
	Outcome  string `json:"outcome"`
	At       string `json:"at"`
	Body     string `json:"body"`
}

type record struct {
	db    *store.Store
	where map[string]string
	tasks map[string]string

	// recency is the weight run searches with; loadRecord sets the shipped one.
	recency float64
}

func loadRecord(t *testing.T) *record {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "searchrecord.json"))
	if err != nil {
		t.Fatal(err)
	}
	var in fixture
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	wall := store.Now
	t.Cleanup(func() { store.Now = wall })
	r := &record{db: db, where: map[string]string{}, tasks: map[string]string{},
		recency: store.RecencyWeight}

	for _, d := range in.Standing {
		at(t, d.At)
		written, err := db.CreateStandingDocument(store.StandingInput{
			ID: d.ID, Kind: d.Kind, Title: d.Title, Aliases: d.Aliases,
			Brief: d.Brief, Notes: d.Notes,
		})
		if err != nil {
			t.Fatalf("%s: %v", d.Ref, err)
		}
		r.where[d.Ref] = written.ID
	}
	for _, task := range in.Tasks {
		at(t, task.At)
		written, err := db.CreateTask(task.Goal, store.Constraints{})
		if err != nil {
			t.Fatalf("%s: %v", task.Ref, err)
		}
		r.tasks[task.Ref] = written.ID
		steps := map[string]string{}
		for _, step := range task.Steps {
			at(t, step.At)
			added, err := db.AddStep(store.StepInput{
				TaskID: written.ID, Kind: store.KindWorker,
				Title: step.Title, Brief: step.Brief,
			})
			if err != nil {
				t.Fatalf("%s: %v", step.Ref, err)
			}
			steps[step.Ref] = added.ID
			r.where[step.Ref] = added.ID
		}
		for _, a := range task.Artifacts {
			at(t, a.At)
			meta := map[string]any{}
			if a.Retrieved != "" {
				meta[store.MetaRetrievedAt] = a.Retrieved
			}
			added, err := db.AddArtifact(store.ArtifactInput{
				TaskID: written.ID, StepID: steps[a.Step], Kind: store.ArtifactKind(a.Kind),
				Title: a.Title, Body: a.Body, Meta: meta,
			})
			if err != nil {
				t.Fatalf("%s: %v", a.Ref, err)
			}
			r.where[a.Ref] = added.ID

			if a.Answer != "" {
				if err := db.SetArtifactMeta(added.ID,
					map[string]any{"answer": a.Answer}); err != nil {
					t.Fatalf("%s: %v", a.Ref, err)
				}
			}
		}

		for _, step := range task.Steps {
			at(t, step.At)
			if err := db.FinishStep(steps[step.Ref], store.StepDone, step.Summary, ""); err != nil {
				t.Fatalf("%s: %v", step.Ref, err)
			}
		}
	}
	for _, m := range in.Messages {
		at(t, m.At)
		event := store.MessageEvents.Outbound
		if m.From == store.RecordFromOwner {
			event = store.MessageEvents.Inbound
		}
		task := r.tasks[m.Task]
		if err := db.Append(event, store.EventIDs{TaskID: task},
			map[string]any{"taskId": task, "text": m.Text}); err != nil {
			t.Fatalf("%s: %v", m.Ref, err)
		}
		r.where[m.Ref] = store.RecordMessage + ":" + store.Stamp(moment(t, m.At))
	}
	for _, n := range in.Notes {
		at(t, n.At)
		written, err := db.WriteNote(store.NoteInput{
			Host: n.Host, TaskType: n.TaskType, Outcome: n.Outcome, Body: n.Body,
		})
		if err != nil {
			t.Fatalf("%s: %v", n.Ref, err)
		}
		r.where[n.Ref] = written.ID
	}
	store.Now = wall
	return r
}

func at(t *testing.T, stamp string) {
	t.Helper()
	when := moment(t, stamp)
	store.Now = func() time.Time { return when }
}

func moment(t *testing.T, stamp string) time.Time {
	t.Helper()
	when, err := time.Parse(time.RFC3339, stamp)
	if err != nil {
		t.Fatalf("%q is not a moment: %v", stamp, err)
	}
	return when
}

func addressOf(hit store.RecordHit) string {
	if hit.ID == store.RecordMessage {
		return store.RecordMessage + ":" + hit.At
	}
	return hit.ID
}

func (r *record) ref(address string) string {
	for ref, where := range r.where {
		if where == address {
			return ref
		}
	}
	return address
}

func TestTheSearchFixtureIsTheRecordItClaims(t *testing.T) {
	r := loadRecord(t)
	if len(r.where) < 30 || len(r.where) > 60 {
		t.Errorf("the fixture writes %d rows, and the suite is built on a record of 30 to 60",
			len(r.where))
	}
	for ref, where := range r.where {
		if where == "" {
			t.Errorf("%s was written to no address", ref)
		}
	}
}
