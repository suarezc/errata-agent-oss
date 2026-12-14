package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

type written struct {
	task     Task
	step     Step
	artifact Artifact
	document StandingDocument
}

func stored(t *testing.T) (*Store, written) {
	t.Helper()
	s := openTestStore(t)
	task, err := s.CreateTask("what is on at the Gershwin", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := s.AddStep(StepInput{
		TaskID: task.ID, Kind: KindWorker, Title: "Look up the run", Brief: "the dates"})
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := s.AddArtifact(ArtifactInput{
		TaskID: task.ID, StepID: step.ID, Kind: KindDraft, Title: "The Gershwin in November",
		Body: "Wicked plays Tuesday to Sunday.\n\nOrchestra seats are $189 on a weeknight.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishStep(step.ID, StepDone, "Found the run and the seat prices.", ""); err != nil {
		t.Fatal(err)
	}
	document, err := s.CreateStandingDocument(StandingInput{
		Title: "New York, September", Brief: "Four nights in Manhattan.",
		Notes: "The Comedy Attic is booked for the Friday.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Append(MessageEvents.Inbound, EventIDs{TaskID: task.ID},
		map[string]any{"sid": "SM1", "text": "Put them under the Kilbourne booking."}); err != nil {
		t.Fatal(err)
	}
	return s, written{task: task, step: step, artifact: artifact, document: document}
}

func found(t *testing.T, s *Store, query string) []string {
	t.Helper()
	hits, err := s.SearchRecord(strings.Fields(query))
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, 0, len(hits))
	for _, hit := range hits {
		out = append(out, hit.ID+":"+hit.Kind)
	}
	return out
}

func TestWritingToTheRecordIndexesIt(t *testing.T) {
	s, wrote := stored(t)
	for query, want := range map[string]string{
		"orchestra": wrote.artifact.ID + ":" + RecordDocument,
		"prices":    wrote.step.ID + ":" + RecordStep,
		"attic":     wrote.document.ID + ":" + RecordStanding,
		"kilbourne": RecordMessage + ":" + RecordFromOwner,
		"gershwin":  wrote.artifact.ID + ":" + RecordDocument,
	} {
		hits := found(t, s, query)
		if len(hits) == 0 || !contains(hits, want) {
			t.Errorf("%q did not find %s: %v", query, want, hits)
		}
	}

	if err := s.Append(MessageEvents.Outbound, EventIDs{TaskID: wrote.task.ID},
		map[string]any{"text": "On it — the aisle pair is still there."}); err != nil {
		t.Fatal(err)
	}
	if hits := found(t, s, "aisle"); !contains(hits, RecordMessage+":"+RecordFromAgent) {
		t.Errorf("what the agent said is not indexed: %v", hits)
	}
}

func TestRewritingARowRewritesWhatItIsFoundBy(t *testing.T) {
	s, wrote := stored(t)
	notes := "The Comedy Attic was cancelled; Lucia is booked for the Friday."
	if _, _, err := s.UpdateStandingDocument(wrote.document.ID,
		StandingUpdate{Notes: &notes}); err != nil {
		t.Fatal(err)
	}
	if hits := found(t, s, "lucia"); !contains(hits, wrote.document.ID+":"+RecordStanding) {
		t.Errorf("the rewritten notes are not searchable: %v", hits)
	}

	hits, err := s.SearchRecord([]string{"attic"})
	if err != nil {
		t.Fatal(err)
	}
	for _, hit := range hits {
		if hit.ID == wrote.document.ID && !strings.Contains(hit.Body, "cancelled") {
			t.Errorf("the index still holds the old notes: %q", hit.Body)
		}
	}
}

func TestACompletedDocumentStaysInTheIndex(t *testing.T) {
	s, wrote := stored(t)
	completed := StatusCompleted
	if _, _, err := s.UpdateStandingDocument(wrote.document.ID,
		StandingUpdate{Status: &completed}); err != nil {
		t.Fatal(err)
	}
	if hits := found(t, s, "attic"); !contains(hits, wrote.document.ID+":"+RecordStanding) {
		t.Errorf("a completed document is no longer a hit: %v", hits)
	}
}

func TestTheOnePagerIsHeldALineAtATime(t *testing.T) {
	s := openTestStore(t)
	if _, _, err := s.WriteIndex(KindOnePager,
		"## Accounts\n- The owner's Amtrak login is on file (t12, 2026-09-02).\n"+
			"- The agent's own Google account can see the owner's calendar (t31)."); err != nil {
		t.Fatal(err)
	}
	hits, err := s.SearchRecord([]string{"amtrak"})
	if err != nil {
		t.Fatal(err)
	}
	facts := 0
	for _, hit := range hits {
		if hit.Kind != RecordFact {
			continue
		}
		facts++
		if strings.Contains(hit.Body, "Google") {
			t.Errorf("the one-pager is indexed whole rather than a line at a time: %q", hit.Body)
		}
	}
	if facts == 0 {
		t.Errorf("no line of the one-pager is a hit for a word it carries: %+v", hits)
	}
}

func TestARebuildComesToWhatTheWritingKept(t *testing.T) {
	s, _ := stored(t)
	queries := []string{"orchestra", "prices", "attic", "kilbourne", "gershwin", "wicked"}
	before := map[string][]string{}
	for _, query := range queries {
		before[query] = found(t, s, query)
	}
	var passages int
	if err := s.q.QueryRow(
		"SELECT count(*) FROM record_pieces WHERE body <> ''").Scan(&passages); err != nil {
		t.Fatal(err)
	}

	done, err := s.RebuildIndex()
	if err != nil {
		t.Fatal(err)
	}
	if done.Passages != passages {
		t.Errorf("a rebuild wrote %d passages where writing kept %d", done.Passages, passages)
	}
	if done.Rows == 0 {
		t.Error("a rebuild read nothing of the record")
	}
	for _, query := range queries {
		if after := found(t, s, query); !same(before[query], after) {
			t.Errorf("%q was %v before the rebuild and %v after", query, before[query], after)
		}
	}
}

func TestADatabaseWithNoIndexBuildsOneOnOpen(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddArtifact(ArtifactInput{
		Kind: KindSource, Title: "The reading room", Body: "It closes at nine."}); err != nil {
		t.Fatal(err)
	}

	if _, err := s.q.Exec("DELETE FROM record_fts"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.Exec("DELETE FROM record_pieces"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSetting(RecordIndexBuilt, ""); err != nil {
		t.Fatal(err)
	}
	s.Close()

	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	if hits := found(t, reopened, "reading room"); len(hits) == 0 {
		t.Error("opening a database with no index did not build one")
	}
}

func TestTheBestMatchLeadsAndRecencyOnlyBreaksTies(t *testing.T) {
	s := openTestStore(t)
	cheese, err := s.CreateStandingDocument(StandingInput{
		Title: "The cheese order", Brief: "Cheddar, every fortnight.",
		Notes: "Sharp cheddar from the deli counter. Cheddar is the only one that matters.",
	})
	if err != nil {
		t.Fatal(err)
	}
	said := func(text string) {
		t.Helper()
		time.Sleep(2 * time.Millisecond)
		if err := s.Append(MessageEvents.Inbound, EventIDs{}, map[string]any{"text": text}); err != nil {
			t.Fatal(err)
		}
	}
	said("I have gone off dairy — no cheese in the order any more.")
	words := []string{"cheddar", "cheese"}

	hits, err := s.SearchRecord(words)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].ID != cheese.ID {
		t.Fatalf("the newer owner message outranked the best match: %+v", hits)
	}

	said("Skip the cheese this week.")
	said("Skip the cheese this week.")
	answer, err := s.Search(context.Background(), SearchQuery{Text: "cheddar cheese", Words: words})
	if err != nil {
		t.Fatal(err)
	}
	if len(answer.Subjects) != 1 || answer.Subjects[0].ID != cheese.ID {
		t.Errorf("the cheese order is not the subject: %+v", answer.Subjects)
	}
	if len(answer.Hits) != 3 {
		t.Fatalf("the hits are %+v", answer.Hits)
	}
	for _, hit := range answer.Hits {
		if hit.ID != RecordMessage {
			t.Errorf("a subject is among the hits: %+v", hit)
		}
	}
	if first, second := answer.Hits[0], answer.Hits[1]; first.Body != second.Body ||
		first.At <= second.At {
		t.Errorf("of two equal matches the newer does not lead: %+v", answer.Hits)
	}
}

func contains(list []string, want string) bool {
	for _, got := range list {
		if got == want {
			return true
		}
	}
	return false
}

func same(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func TestARebuildLeavesTheSiteNotesOut(t *testing.T) {
	s, _ := stored(t)
	if _, err := s.WriteNote(NoteInput{
		Host: "kilbourne-hall.org", TaskType: "booking", Outcome: "done",
		Body: "The vestibule seats release at noon, not midnight.", By: NoteByWriter,
	}); err != nil {
		t.Fatal(err)
	}
	if hits := found(t, s, "vestibule"); len(hits) != 0 {
		t.Fatalf("a site note reached the record index: %v", hits)
	}
	if _, err := s.RebuildIndex(); err != nil {
		t.Fatal(err)
	}
	if hits := found(t, s, "vestibule"); len(hits) != 0 {
		t.Fatalf("a rebuild indexed a site note: %v", hits)
	}
}
