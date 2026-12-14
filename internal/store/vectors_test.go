package store

import (
	"context"
	"errors"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/embed"
)

func settle(t *testing.T, s *Store) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := s.WaitVectors(ctx); err != nil {
		t.Fatal(err)
	}
}

func vectorRows(t *testing.T, s *Store, model string) int {
	t.Helper()
	var n int
	if err := s.q.QueryRow("SELECT count(*) FROM record_vectors WHERE model = ?",
		model).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func located(t *testing.T, s *Store, q LocateQuery) []string {
	t.Helper()
	answer, err := s.Locate(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, row := range answer.Rows {
		out = append(out, row.ID)
	}
	return out
}

func TestAnUnchangedParagraphIsNotEmbeddedTwice(t *testing.T) {
	s := openTestStore(t)
	fake := &embed.Fake{Name: "fake-a"}
	s.AttachEmbedder(fake)
	d, err := s.CreateStandingDocument(StandingInput{
		Title: "The flat", Brief: "Two bedrooms on the east side.",
		Notes: "The lease ends in March.\n\nThe agent is Kaltenbach Property.",
	})
	if err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	first := len(fake.Embedded())
	if first != 3 {
		t.Fatalf("three paragraphs were embedded as %d texts: %q", first, fake.Embedded())
	}
	notes := "The lease ends in April.\n\nThe agent is Kaltenbach Property."
	if _, _, err := s.UpdateStandingDocument(d.ID, StandingUpdate{Notes: &notes}); err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	again := fake.Embedded()[first:]
	if len(again) != 1 || !strings.Contains(again[0], "April") {
		t.Fatalf("a one-paragraph rewrite embedded %q", again)
	}
	if got := vectorRows(t, s, "fake-a"); got != 4 {
		t.Errorf("record_vectors holds %d rows for the model, want 4", got)
	}
}

func TestTheSameTextIsEmbeddedOnce(t *testing.T) {
	s := openTestStore(t)
	fake := &embed.Fake{Name: "fake-a"}
	s.AttachEmbedder(fake)
	for range 3 {
		if err := s.Append(MessageEvents.Inbound, EventIDs{},
			map[string]any{"text": "Thanks, that works."}); err != nil {
			t.Fatal(err)
		}
	}
	settle(t, s)
	if got := fake.Embedded(); len(got) != 1 {
		t.Fatalf("three identical messages were embedded %d times", len(got))
	}
	status, _ := s.Vectors()
	if status.Passages != 3 || status.Embedded != 3 || status.Pending != 0 {
		t.Errorf("the index reads %+v", status)
	}
}

func TestAReopenReadsTheStoredVectorsAndASwapRebuilds(t *testing.T) {
	dir := t.TempDir()
	open := func(fake *embed.Fake) *Store {
		s, err := OpenFile(filepath.Join(dir, DBFile))
		if err != nil {
			t.Fatal(err)
		}
		s.AttachEmbedder(fake)
		return s
	}
	first := &embed.Fake{Name: "fake-a"}
	s := open(first)
	if _, err := s.CreateStandingDocument(StandingInput{
		Title: "Dentist", Notes: "Dr. Ferris on Lamar.\n\nCleaning every six months."}); err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	if len(first.Embedded()) != 2 {
		t.Fatalf("embedded %q", first.Embedded())
	}
	s.Close()

	again := &embed.Fake{Name: "fake-a"}
	s = open(again)
	settle(t, s)
	if len(again.Embedded()) != 0 {
		t.Errorf("a reopen under the same model embedded %q", again.Embedded())
	}
	s.Close()

	swapped := &embed.Fake{Name: "fake-b"}
	s = open(swapped)
	settle(t, s)
	if len(swapped.Embedded()) != 2 {
		t.Errorf("a model swap embedded %d texts, want 2", len(swapped.Embedded()))
	}
	if n := vectorRows(t, s, "fake-a"); n != 0 {
		t.Errorf("%d rows of the old model are left", n)
	}
	if n := vectorRows(t, s, "fake-b"); n != 2 {
		t.Errorf("the new model holds %d rows", n)
	}
	s.Close()
}

func TestPendingIsWhatTheRecordHoldsWithoutAVector(t *testing.T) {
	s := openTestStore(t)
	fake := &embed.Fake{Name: "fake-a"}
	fake.Fail(errors.New("the sidecar is down"))
	if _, err := s.CreateStandingDocument(StandingInput{
		Title: "Bank", Notes: "Frost checking ends 0017.\n\nStatements on the first."}); err != nil {
		t.Fatal(err)
	}
	s.AttachEmbedder(fake)
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, _ := s.Vectors()
		if status.Err != "" {
			if status.Pending != 2 || status.Embedded != 0 {
				t.Fatalf("with the embedder down the index reads %+v", status)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the failure never showed")
		}
		time.Sleep(10 * time.Millisecond)
	}
	answer, err := s.Locate(context.Background(), LocateQuery{About: "bank balance"})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Pending != 2 || len(answer.Rows) != 0 {
		t.Errorf("locate answered %+v while nothing was embedded", answer)
	}
	fake.Fail(nil)
	s.NudgeVectors()
	settle(t, s)
	if status, _ := s.Vectors(); status.Pending != 0 || status.Embedded != 2 {
		t.Errorf("after the embedder came back the index reads %+v", status)
	}
}

func TestNothingEmbedsOnTheWritePath(t *testing.T) {
	s := openTestStore(t)
	fake := &embed.Fake{Name: "fake-a"}
	fake.Hold()
	defer fake.Release()
	s.AttachEmbedder(fake)
	done := make(chan error, 1)
	go func() {
		_, err := s.CreateStandingDocument(StandingInput{Title: "Gym", Notes: "Castle Hill."})
		done <- err
	}()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a write waited on the embedder")
	}
}

func TestLocateRanksByMeaningAndDedupesPerDocument(t *testing.T) {
	s := openTestStore(t)
	s.AttachEmbedder(&embed.Fake{Name: "fake-a", Same: map[string]string{
		"sushi": "uchiko", "omakase": "uchiko", "restaurant": "uchiko",
	}})
	uchiko, err := s.CreateStandingDocument(StandingInput{
		Title: "Uchiko", Notes: "The chef's tasting at the counter.\n\n" +
			"Omakase on Fridays.\n\nThe counter seats eight."})
	if err != nil {
		t.Fatal(err)
	}
	comcast, err := s.CreateStandingDocument(StandingInput{
		Title: "Comcast", Notes: "The data line renews in May."})
	if err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	got := located(t, s, LocateQuery{About: "sushi place"})
	if len(got) != 2 || got[0] != uchiko.ID {
		t.Fatalf("sushi place located %v, want %s first", got, uchiko.ID)
	}
	seen := map[string]int{}
	for _, id := range got {
		seen[id]++
	}
	if seen[uchiko.ID] != 1 {
		t.Errorf("Uchiko came back %d times", seen[uchiko.ID])
	}
	every := located(t, s, LocateQuery{About: "sushi place", Limit: 0})
	if len(every) != 2 || every[1] != comcast.ID {
		t.Errorf("a limit of zero located %v", every)
	}
	one := located(t, s, LocateQuery{About: "sushi place", Limit: 1})
	if len(one) != 1 {
		t.Errorf("limit 1 located %v", one)
	}
}

func TestLocateAnswersTheHitAndItsClosestPassage(t *testing.T) {
	s := openTestStore(t)
	s.AttachEmbedder(&embed.Fake{Name: "fake-a"})
	long := strings.Repeat("A very long title for the move to the east side ", 4)
	d, err := s.CreateStandingDocument(StandingInput{Title: long,
		Notes: "First paragraph about the lease.\n\nSecond paragraph about the lease agent."})
	if err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	answer, err := s.Locate(context.Background(), LocateQuery{About: "lease agent"})
	if err != nil {
		t.Fatal(err)
	}
	if len(answer.Rows) != 1 {
		t.Fatalf("located %+v", answer.Rows)
	}
	row := answer.Rows[0]
	if row.ID != d.ID || row.Hit != d.ID || row.Kind != RecordStanding || row.N != 2 {
		t.Errorf("the row reads %+v", row)
	}
}

func TestOnlyWritingIsEmbedded(t *testing.T) {
	s := openTestStore(t)
	fake := &embed.Fake{Name: "fake-a"}
	s.AttachEmbedder(fake)
	task, err := s.CreateTask("find a flat", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := s.AddStep(StepInput{TaskID: task.ID, Kind: KindWorker, Title: "Look", Brief: "b"})
	if err != nil {
		t.Fatal(err)
	}
	add := func(kind ArtifactKind, body string) Artifact {
		a, err := s.AddArtifact(ArtifactInput{TaskID: task.ID, StepID: step.ID, Kind: kind,
			Title: string(kind), Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	source := add(KindSource, "zebra listing page text")
	evidence := add(KindEvidence, "zebra evidence page text")
	draft := add(KindDraft, "zebra draft the worker wrote")
	if err := s.FinishStep(step.ID, StepDone, "zebra step summary", ""); err != nil {
		t.Fatal(err)
	}
	subject, err := s.CreateStandingDocument(StandingInput{Title: "Zebra", Notes: "zebra subject"})
	if err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	for _, text := range fake.Embedded() {
		if strings.Contains(text, "page text") {
			t.Errorf("a raw page was embedded: %q", text)
		}
	}
	got := located(t, s, LocateQuery{About: "zebra", Limit: 50})
	sort.Strings(got)
	for _, id := range got {
		if id == source.ID || id == evidence.ID {
			t.Errorf("locate reached the raw page %s", id)
		}
	}
	want := map[string]bool{draft.ID: false, step.ID: false, subject.ID: false}
	for _, id := range got {
		if _, ok := want[id]; ok {
			want[id] = true
		}
	}
	for id, held := range want {
		if !held {
			t.Errorf("%s is not located: %v", id, got)
		}
	}
	subjects := located(t, s, LocateQuery{About: "zebra", Scope: LocateSubjects})
	if len(subjects) != 1 || subjects[0] != subject.ID {
		t.Errorf("the subjects scope located %v", subjects)
	}
}

func TestARemovedDocumentLeavesTheIndex(t *testing.T) {
	s := openTestStore(t)
	s.AttachEmbedder(&embed.Fake{Name: "fake-a"})
	document, err := s.CreateStandingDocument(StandingInput{Title: PreferencesTitle,
		Kind: KindPreferences, Notes: "Lap swim at six."})
	if err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	if got := located(t, s, LocateQuery{About: "lap swim"}); len(got) == 0 {
		t.Fatal("the preferences document is not located before it is retired")
	}
	completed := StatusCompleted
	if _, _, err := s.UpdateStandingDocument(document.ID,
		StandingUpdate{Status: &completed}); err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	if got := located(t, s, LocateQuery{About: "lap swim"}); len(got) != 0 {
		t.Errorf("the retired preferences document is still located: %v", got)
	}
}

func searched(t *testing.T, s *Store, q SearchQuery) SearchAnswer {
	t.Helper()
	q.Text = strings.Join(q.Words, " ")
	answer, err := s.Search(context.Background(), q)
	if err != nil {
		t.Fatal(err)
	}
	return answer
}

func kindsOf(hits []RecordHit) []string {
	out := []string{}
	for _, hit := range hits {
		out = append(out, hit.Kind)
	}
	sort.Strings(out)
	return out
}

func TestTheScopeNarrowsTheHitsAndNotTheSubjects(t *testing.T) {
	s, wrote := stored(t)
	words := []string{"gershwin", "attic", "kilbourne", "prices"}
	for scope, want := range map[string]string{
		"":                "document,owner,step",
		ScopeWork:         "document,step",
		ScopeConversation: "owner",
	} {
		answer := searched(t, s, SearchQuery{Words: words, Scope: scope})
		if got := strings.Join(kindsOf(answer.Hits), ","); got != want {
			t.Errorf("scope %q found %s, want %s", scope, got, want)
		}
		if len(answer.Subjects) != 1 || answer.Subjects[0].ID != wrote.document.ID {
			t.Errorf("scope %q answered the subjects %+v", scope, answer.Subjects)
		}
	}
	for _, kind := range []string{RecordStep, RecordDocument, RecordRollup, RecordFact} {
		if ScopeOf(kind) != ScopeWork {
			t.Errorf("%s is not work", kind)
		}
	}
	for _, kind := range []string{RecordFromOwner, RecordFromAgent, RecordQuestion, RecordAnswer} {
		if ScopeOf(kind) != ScopeConversation {
			t.Errorf("%s is not conversation", kind)
		}
	}
	if ScopeOf(RecordStanding) != "" {
		t.Error("a subject is on a side")
	}
}

func TestLocateWithoutAnEmbedderSaysSo(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.Locate(context.Background(), LocateQuery{About: "x"}); !errors.Is(err, ErrNoVectors) {
		t.Errorf("locate with no embedder answered %v", err)
	}
}

func TestTheBetterMatchLeadsAndATieGoesToTheNewer(t *testing.T) {
	s := openTestStore(t)
	add := func(title, notes string) string {
		time.Sleep(2 * time.Millisecond)
		d, err := s.CreateStandingDocument(StandingInput{Title: title, Notes: notes})
		if err != nil {
			t.Fatal(err)
		}
		return d.ID
	}
	add("Alpha", "The counter opens at five and the bakery counter at six on the weekend.")
	exact := add("Beta", "Counter.")
	add("Gamma", "The kiln runs hot.")
	newer := add("Delta", "The kiln runs hot.")
	hits, err := s.SearchRecord([]string{"counter"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].ID != exact {
		t.Errorf("the better match did not lead: %+v", hits)
	}
	hits, err = s.SearchRecord([]string{"kiln"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].ID != newer {
		t.Errorf("a tie led with the older: %+v", hits)
	}
}

func TestSinceAndUntilKeepTheHitsInTheWindowAndEverySubject(t *testing.T) {
	s := openTestStore(t)
	was := Now
	t.Cleanup(func() { Now = was })
	at := func(day int) string {
		when := time.Date(2026, 9, day, 12, 0, 0, 0, time.UTC)
		Now = func() time.Time { return when }
		return Stamp(when)
	}
	at(1)
	kiln, err := s.CreateStandingDocument(StandingInput{Title: "Kiln", Notes: "The kiln in the garage."})
	if err != nil {
		t.Fatal(err)
	}
	for day, text := range map[int]string{2: "The kiln fired at noon.", 9: "The kiln cracked."} {
		at(day)
		if err := s.Append(MessageEvents.Inbound, EventIDs{}, map[string]any{"text": text}); err != nil {
			t.Fatal(err)
		}
	}
	Now = was
	for _, c := range []struct {
		since, until string
		want         []string
	}{
		{"", "", []string{"The kiln cracked.", "The kiln fired at noon."}},
		{Stamp(time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)), "", []string{"The kiln cracked."}},
		{"", Stamp(time.Date(2026, 9, 5, 0, 0, 0, 0, time.UTC)), []string{"The kiln fired at noon."}},
		{Stamp(time.Date(2026, 9, 3, 0, 0, 0, 0, time.UTC)),
			Stamp(time.Date(2026, 9, 8, 0, 0, 0, 0, time.UTC)), nil},
	} {
		answer := searched(t, s, SearchQuery{Words: []string{"kiln"}, Since: c.since, Until: c.until})
		got := []string{}
		for _, hit := range answer.Hits {
			got = append(got, hit.Body)
		}
		if strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("since %q until %q found %v", c.since, c.until, got)
		}
		if len(answer.Subjects) != 1 || answer.Subjects[0].ID != kiln.ID {
			t.Errorf("since %q until %q answered the subjects %+v", c.since, c.until, answer.Subjects)
		}
	}
}

func TestFusionRanksByWordsAndMeaningAndKeepsSubjectsApart(t *testing.T) {
	s := openTestStore(t)
	s.AttachEmbedder(&embed.Fake{Name: "fake-a", Same: map[string]string{
		"optometrist": "eye", "doctor": "eye",
	}})
	task, err := s.CreateTask("book the eye test", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	ferris, err := s.CreateStandingDocument(StandingInput{Title: "Dr. Ferris",
		Notes: "The optometrist on Lamar."})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Append(MessageEvents.Inbound, EventIDs{TaskID: task.ID},
		map[string]any{"taskId": task.ID, "text": "Book me with the optometrist in March."}); err != nil {
		t.Fatal(err)
	}
	page, err := s.AddArtifact(ArtifactInput{TaskID: task.ID, Kind: KindSource,
		Title: "Eye doctor — Lamar Vision", Body: "Eye doctor appointments, Lamar Boulevard."})
	if err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	answer := searched(t, s, SearchQuery{Words: []string{"eye", "doctor"}})
	if len(answer.Subjects) != 1 || answer.Subjects[0].ID != ferris.ID {
		t.Errorf("the subjects are %+v", answer.Subjects)
	}
	ids := []string{}
	for _, hit := range answer.Hits {
		ids = append(ids, hit.ID)
	}
	if len(ids) != 2 || !contains(ids, RecordMessage) || !contains(ids, page.ID) {
		t.Errorf("eye doctor found %v: the message by meaning and the page by its words", ids)
	}
	embedded := strings.Join(s.vec.p.Load().embedder.(*embed.Fake).Embedded(), "\n")
	if !strings.Contains(embedded, "— book the eye test") {
		t.Errorf("the message was not embedded with its date and its task's goal: %q", embedded)
	}
}

func TestAPendingPassageDoesNotFailTheSearch(t *testing.T) {
	s := openTestStore(t)
	fake := &embed.Fake{Name: "fake-a"}
	fake.Fail(errors.New("the sidecar is down"))
	s.AttachEmbedder(fake)
	if _, err := s.CreateStandingDocument(StandingInput{
		Title: "Bank", Notes: "Frost checking ends 0017."}); err != nil {
		t.Fatal(err)
	}
	answer, err := s.Search(context.Background(), SearchQuery{Text: "frost", Words: []string{"frost"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(answer.Subjects) != 1 {
		t.Errorf("with every passage pending the words found %+v", answer.Subjects)
	}
}

func TestARollupRanksBelowTheOriginalItSummarises(t *testing.T) {
	s := openTestStore(t)
	task, err := s.CreateTask("the boiler", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := s.AddStep(StepInput{TaskID: task.ID, Kind: KindWorker, Title: "Boiler", Brief: "b"})
	if err != nil {
		t.Fatal(err)
	}
	original, err := s.AddArtifact(ArtifactInput{TaskID: task.ID, StepID: step.ID, Kind: KindDraft,
		Title: "Booked", Body: "The boiler service is booked for Tuesday."})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateStandingDocument(StandingInput{Title: "Boiler service", Kind: KindDay,
		Notes: "The boiler service is booked for Tuesday."}); err != nil {
		t.Fatal(err)
	}
	answer := searched(t, s, SearchQuery{Words: []string{"boiler", "service"}})
	if len(answer.Hits) != 2 || answer.Hits[0].ID != original.ID ||
		answer.Hits[1].Kind != RecordRollup {
		t.Errorf("the hits are %+v", answer.Hits)
	}
	if len(answer.Subjects) != 0 {
		t.Errorf("a rollup is a subject: %+v", answer.Subjects)
	}
}

func TestTheSameTitleAndPassageShowOnce(t *testing.T) {
	s := openTestStore(t)
	for range 3 {
		if _, err := s.AddArtifact(ArtifactInput{Kind: KindSource, Title: "Reading room hours",
			Body: "The reading room closes at nine."}); err != nil {
			t.Fatal(err)
		}
	}
	answer := searched(t, s, SearchQuery{Words: []string{"reading", "room"}})
	if len(answer.Hits) != 1 {
		t.Errorf("three captures of one page answered %d hits", len(answer.Hits))
	}
}

func TestOnePoisonTextDoesNotBlockTheRest(t *testing.T) {
	s := openTestStore(t)
	fake := &embed.Fake{Name: "fake-a"}
	fake.Refuse("POISON")
	for i := range 80 {
		text := "note number " + strconv.Itoa(i) + " about the week"
		if i == 37 {
			text = "POISON " + text
		}
		if err := s.Append(MessageEvents.Inbound, EventIDs{}, map[string]any{"text": text}); err != nil {
			t.Fatal(err)
		}
	}
	s.AttachEmbedder(fake)
	settle(t, s)
	status, _ := s.Vectors()
	if status.Embedded != 79 || status.Skipped != 1 || status.Pending != 0 {
		t.Fatalf("with one poison text the index reads %+v", status)
	}
	poisoned := func() int {
		n := 0
		for _, text := range fake.Tried() {
			if strings.Contains(text, "POISON") {
				n++
			}
		}
		return n
	}
	if n := poisoned(); n != 2 {
		t.Errorf("the poison text was tried %d times, want once in its batch and once alone", n)
	}
	var events int
	var payload string
	if err := s.q.QueryRow(`SELECT count(*), max(payload) FROM events WHERE type = ?`,
		EventVectorSkipped).Scan(&events, &payload); err != nil {
		t.Fatal(err)
	}
	if events != 1 || !strings.Contains(payload, `"root":"msg`) || !strings.Contains(payload, "fake-a") {
		t.Errorf("%d skip events, the last %s", events, payload)
	}
	before := s.VectorAttempts()
	for range 10 {
		if err := s.Append(MessageEvents.Inbound, EventIDs{}, map[string]any{"text": "and one more"}); err != nil {
			t.Fatal(err)
		}
		s.NudgeVectors()
	}
	settle(t, s)
	if n := poisoned(); n != 2 {
		t.Errorf("later nudges tried the poison text again: %d tries", n)
	}
	if extra := s.VectorAttempts() - before; extra > 10 {
		t.Errorf("ten appends of one text cost %d embed calls", extra)
	}
}

func TestASkippedTextStaysSkippedAcrossARestart(t *testing.T) {
	dir := t.TempDir()
	s, err := OpenFile(filepath.Join(dir, DBFile))
	if err != nil {
		t.Fatal(err)
	}
	fake := &embed.Fake{Name: "fake-a"}
	fake.Refuse("POISON")
	if err := s.Append(MessageEvents.Inbound, EventIDs{}, map[string]any{"text": "POISON pill"}); err != nil {
		t.Fatal(err)
	}
	s.AttachEmbedder(fake)
	settle(t, s)
	s.Close()
	again := &embed.Fake{Name: "fake-a"}
	s, err = OpenFile(filepath.Join(dir, DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	s.AttachEmbedder(again)
	settle(t, s)
	if tried := again.Tried(); len(tried) != 0 {
		t.Errorf("a restart tried %q again", tried)
	}
}

func TestADownEmbedderIsRetriedOnTheTimerNotOnEveryNudge(t *testing.T) {
	s := openTestStore(t)
	fake := &embed.Fake{Name: "fake-a"}
	fake.Fail(errors.New("the embedding endpoint refused the connection"))
	if _, err := s.CreateStandingDocument(StandingInput{Title: "Bank",
		Notes: "Frost checking.\n\nStatements on the first."}); err != nil {
		t.Fatal(err)
	}
	s.AttachEmbedder(fake)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if status, _ := s.Vectors(); status.Err != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the failure never showed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	before := s.VectorAttempts()
	for i := range 25 {
		if err := s.Append(MessageEvents.Inbound, EventIDs{},
			map[string]any{"text": "ping " + strconv.Itoa(i)}); err != nil {
			t.Fatal(err)
		}
		s.NudgeVectors()
		time.Sleep(20 * time.Millisecond)
	}
	if extra := s.VectorAttempts() - before; extra != 0 {
		t.Errorf("25 nudges inside the backoff cost %d embed calls", extra)
	}
	if status, _ := s.Vectors(); status.Pending != 27 || status.Skipped != 0 {
		t.Errorf("a down embedder left %+v", status)
	}
}

func TestAStaleVectorIsPrunedOnAFullRefresh(t *testing.T) {
	s := openTestStore(t)
	s.AttachEmbedder(&embed.Fake{Name: "fake-a"})
	d, err := s.CreateStandingDocument(StandingInput{Title: "Gym", Notes: "Castle Hill.",
		Aliases: []string{"the pool"}})
	if err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	aliases := []string{"the gym"}
	if _, _, err := s.UpdateStandingDocument(d.ID, StandingUpdate{Aliases: &aliases}); err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	if n := vectorRows(t, s, "fake-a"); n != 2 {
		t.Fatalf("an alias change left %d rows before the refresh", n)
	}
	if _, err := s.RebuildIndex(); err != nil {
		t.Fatal(err)
	}
	settle(t, s)
	if n := vectorRows(t, s, "fake-a"); n != 1 {
		t.Errorf("a full refresh left %d rows for one paragraph", n)
	}
}

func TestARolledBackWriteDoesNotReachTheIndex(t *testing.T) {
	s := openTestStore(t)
	fake := &embed.Fake{Name: "fake-a"}
	s.AttachEmbedder(fake)
	settle(t, s)
	boom := errors.New("roll it back")
	err := s.Tx(func(tx *Store) error {
		if _, err := tx.CreateStandingDocument(StandingInput{Title: "Ghost",
			Notes: "Never committed."}); err != nil {
			return err
		}
		return boom
	})
	if !errors.Is(err, boom) {
		t.Fatal(err)
	}
	settle(t, s)
	if status, _ := s.Vectors(); status.Passages != 0 || len(fake.Tried()) != 0 {
		t.Errorf("a rolled-back write reached the index: %+v, %q", status, fake.Tried())
	}
}
