package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func earlier(t *testing.T) (*store.Store, store.Artifact) {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	task, err := db.CreateTask("what's on at the Gershwin in November", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Look up the run",
		Brief: "find the dates and the prices",
	})
	if err != nil {
		t.Fatal(err)
	}
	document, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, StepID: step.ID, Kind: store.KindDraft,
		Title: "What is on at the Gershwin",
		Body: "The theatre is at 222 West 51st Street.\n\n" +
			"Wicked plays Tuesday to Sunday. Orchestra seats are $189 each on a " +
			"weeknight and $249 on a Saturday.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.FinishStep(step.ID, store.StepDone,
		"Found the Gershwin's November run and its seat prices.", ""); err != nil {
		t.Fatal(err)
	}
	return db, document
}

func TestSearchRecordFindsAnEarlierTasksDocument(t *testing.T) {
	db, document := earlier(t)
	later, err := db.CreateTask("book two seats for Wicked", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	set := &Set{Store: db, TaskID: later.ID}

	out, err := set.Call(context.Background(), schema.SearchRecord,
		[]byte(`{"query":"wicked price","about_owner":false}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "$189") {
		t.Errorf("the price the earlier task found is not in the answer:\n%s", out)
	}
	if !hit(found(t, out), document.ID, store.RecordDocument, "") {
		t.Errorf("the hit does not name the document to read:\n%s", out)
	}

	scoped, err := set.Call(context.Background(), schema.SearchRecord,
		[]byte(`{"query":"wicked price","task":"`+later.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if scoped != `{"status":"ok"}` {
		t.Errorf("the task filter reached outside the task:\n%s", scoped)
	}
	own, err := set.Call(context.Background(), schema.SearchRecord,
		[]byte(`{"query":"wicked price","task":"`+*document.TaskID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !hit(found(t, own), document.ID, store.RecordDocument, "") {
		t.Errorf("the task filter lost the task's own document:\n%s", own)
	}
}

func TestSearchRecordReadsEveryPartOfTheRecord(t *testing.T) {
	db, _ := earlier(t)
	document, err := db.CreateStandingDocument(store.StandingInput{
		Title: "New York, September",
		Brief: "Four nights in Manhattan with Dana. Hostel booked.",
		Notes: "The Comedy Attic is booked for the Friday at 9:30pm.",
	})
	if err != nil {
		t.Fatal(err)
	}
	task, err := db.CreateTask("what is the weather doing", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindAnswer, Title: "Answer",
		Body: "There is no reliable forecast for the equinox yet.",
	}); err != nil {
		t.Fatal(err)
	}

	if subjects := found(t, searchFor(db, "attic")).Subjects; len(subjects) != 1 ||
		subjects[0].ID != document.ID {
		t.Errorf("attic did not answer the standing document as a subject: %+v", subjects)
	}
	for query, want := range map[string]schema.RecordHit{
		"equinox":  {Kind: store.RecordAnswer, Task: task.ID},
		"gershwin": {Kind: store.RecordDocument},
		"run":      {Kind: store.RecordStep},
	} {
		out := searchFor(db, query)
		if !hit(found(t, out), want.ID, want.Kind, want.Task) {
			t.Errorf("%q did not find %+v:\n%s", query, want, out)
		}
	}
}

func TestSearchRecordSaysWhenNothingMatches(t *testing.T) {
	db, _ := earlier(t)
	if out := found(t, searchFor(db, "trombone")); out.Found != 0 ||
		len(out.Hits) != 0 || out.Status != schema.StatusOK {
		t.Errorf("search_record = %+v", out)
	}
	if out := found(t, searchFor(db, "   ")); out.Status != schema.StatusRefused ||
		out.Reason != schema.ReasonNothingGiven {
		t.Errorf("an empty query = %+v", out)
	}
}

func searchFor(db *store.Store, query string) string {
	return SearchTheRecord(context.Background(), db, schema.SearchRecordArgs{Query: query})
}

func found(t *testing.T, out string) schema.SearchRecordResult {
	t.Helper()
	var answer schema.SearchRecordResult
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatal(err)
	}
	return answer
}

func hits(t *testing.T, out string) []schema.RecordHit {
	t.Helper()
	answer := found(t, out)
	if len(answer.Hits) == 0 {
		t.Fatalf("the answer carries no hits: %q", out)
	}
	return answer.Hits
}

func hit(answer schema.SearchRecordResult, id, kind, task string) bool {
	for _, one := range answer.Hits {
		named := id == "" || one.ID == id ||
			id == store.RecordMessage && messageKey.MatchString(one.ID)
		if named && (kind == "" || one.Kind == kind) &&
			(task == "" || one.Task == task) {
			return true
		}
	}
	return false
}

func TestARecordHitIsAWindowAndNotTheWhole(t *testing.T) {
	db, _ := earlier(t)
	out := searchFor(db, "gershwin")
	lines := hits(t, out)

	if len(lines) != 2 {
		t.Fatalf("expected the document and its step, and got %d hits:\n%s", len(lines), out)
	}
	for _, one := range lines {
		if one.ID == "" || one.Kind == "" || one.Title == "" || one.Passage == "" {
			t.Errorf("a hit says where it came from and what it said, and this is %+v", one)
		}
		if len([]rune(one.Passage)) > 500 {
			t.Errorf("a passage ran to %d characters: %q", len([]rune(one.Passage)), one.Passage)
		}
	}
}

func TestSearchRecordFindsTheConversation(t *testing.T) {
	db, _ := earlier(t)
	task, err := db.CreateTask("book the seats", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	if err := db.Append(notify.EventInbound, store.EventIDs{TaskID: task.ID},
		map[string]any{"sid": "SM1", "taskId": task.ID,
			"text": "Get two seats, and put them under the Kilbourne booking."}); err != nil {
		t.Fatal(err)
	}
	if err := db.Append(notify.EventOutbound, store.EventIDs{TaskID: task.ID},
		map[string]any{"sid": "SM2", "kind": "ack", "taskId": task.ID,
			"text": "On it — the aisle pair is still there."}); err != nil {
		t.Fatal(err)
	}

	question, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindQuestion, Title: "Question from Book the seats",
		Body: "Which night do you want?",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.SetArtifactMeta(question.ID,
		map[string]any{"answer": "The Thursday, and mind the curfew."}); err != nil {
		t.Fatal(err)
	}

	out := searchFor(db, "kilbourne")
	if !hit(found(t, out), store.RecordMessage, store.RecordFromOwner, task.ID) {
		t.Errorf("the owner's text is not a hit, or does not say who said it:\n%s", out)
	}
	if !strings.Contains(out, "Kilbourne booking") {
		t.Errorf("the passage is not what they wrote:\n%s", out)
	}

	if said := searchFor(db, "aisle"); !hit(found(t, said),
		store.RecordMessage, store.RecordFromAgent, "") {
		t.Errorf("what the agent said is not a hit:\n%s", said)
	}

	if answered := searchFor(db, "curfew"); !hit(found(t, answered),
		question.ID, store.RecordQuestion, "") ||
		!strings.Contains(answered, "curfew") {
		t.Errorf("the answer to a question is not a hit:\n%s", answered)
	}

	for _, one := range hits(t, searchFor(db, "kilbourne")) {
		if one.ID == store.RecordMessage && !strings.HasPrefix(one.Title, "20") {
			t.Errorf("a message hit does not carry when it was said: %+v", one)
		}
	}

	if nothing := found(t, searchFor(db, "trombone")); len(nothing.Hits) != 0 {
		t.Errorf("search_record = %+v", nothing)
	}
}

func TestARecordHitSaysWhenItWasRead(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	task, err := db.CreateTask("who buys wildfire data", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Look", Brief: "look"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, StepID: step.ID, Kind: store.KindEvidence,
		Title: "Who buys wildfire data", Body: "Northlight Labs and Altamira.",
		Meta: store.WithSources(nil, []store.Source{
			{URL: "https://www.northlight.example", Retrieved: "2026-09-01T10:00:00Z"},
		}),
	}); err != nil {
		t.Fatal(err)
	}
	out := searchFor(db, "wildfire")
	if hits(t, out)[0].Read != "2026-09-01T10:00:00Z" {
		t.Errorf("the hit does not say when it was read:\n%s", out)
	}
}

func TestTheHitAboutTheWordBeatsTheOneThatMerelyCarriesIt(t *testing.T) {
	db, _ := earlier(t)
	task, err := db.CreateTask("the weekly order", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Order", Brief: "order it"})
	if err != nil {
		t.Fatal(err)
	}
	mention, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, StepID: step.ID, Kind: store.KindDraft, Title: "The weekly order",
		Body: "Ordered for delivery on Thursday: two loaves of sourdough, a dozen eggs, " +
			"a litre of oat milk, four apples, a bag of carrots, cheddar, a jar of " +
			"olives, two tins of tomatoes, a bunch of parsley, a bottle of vinegar, " +
			"rice, a bag of lentils and a packet of oatcakes. Nothing was out of stock " +
			"and the substitution list came back empty.",
	})
	if err != nil {
		t.Fatal(err)
	}
	about, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, StepID: step.ID, Kind: store.KindEvidence, Title: "The cheddar",
		Body: "The cheddar is the two-year Isle of Mull, cut at the counter.",
	})
	if err != nil {
		t.Fatal(err)
	}

	out := searchFor(db, "cheddar")
	answer := found(t, out)
	if answer.Hits[0].ID != about.ID {
		t.Errorf("the passage that is about cheddar is not first:\n%s", out)
	}

	if !hit(answer, mention.ID, "", "") {
		t.Errorf("the passing mention was dropped rather than outranked:\n%s", out)
	}
}

func TestAboutTheOwnerTheSubjectLeadsAndTheirWordsAreTheFirstHit(t *testing.T) {
	db, _ := earlier(t)
	cheese, err := db.CreateStandingDocument(store.StandingInput{
		Title: "The cheese order", Brief: "Cheddar, every fortnight.",
		Notes: "Sharp cheddar from the deli counter. Cheddar is what they buy.",
	})
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(2 * time.Millisecond)
	if err := db.Append(notify.EventInbound, store.EventIDs{},
		map[string]any{"text": "I have gone off dairy — no cheese in the order any more."}); err != nil {
		t.Fatal(err)
	}

	asked := SearchRecordCall(context.Background(), db,
		[]byte(`{"query":"cheddar cheese","about_owner":true}`))
	if unasked := searchFor(db, "cheddar cheese"); asked != unasked {
		t.Errorf("about_owner changed the answer:\n%s\n%s", asked, unasked)
	}
	answer := found(t, asked)
	if len(answer.Subjects) != 1 || answer.Subjects[0].ID != cheese.ID {
		t.Errorf("the cheese order is not the subject:\n%s", asked)
	}
	if first := answer.Hits[0]; !messageKey.MatchString(first.ID) ||
		first.Kind != store.RecordFromOwner {
		t.Errorf("the owner's own words are not the first hit:\n%s", asked)
	}
	if hit(answer, cheese.ID, "", "") {
		t.Errorf("a subject is among the hits:\n%s", asked)
	}
}

func TestASearchSaysHowManyItDidNotShow(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	task, err := db.CreateTask("read the filings", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := db.AddStep(store.StepInput{
		TaskID: task.ID, Kind: store.KindWorker, Title: "Read", Brief: "read them"})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < RecordHits+5; i++ {
		if _, err := db.AddArtifact(store.ArtifactInput{
			TaskID: task.ID, StepID: step.ID, Kind: store.KindEvidence,
			Title: fmt.Sprintf("Filing %02d", i),
			Body:  fmt.Sprintf("The hydrofoil registry lists hull %02d.", i),
		}); err != nil {
			t.Fatal(err)
		}
	}
	out := searchFor(db, "hydrofoil")
	answer := found(t, out)
	if len(answer.Hits) != RecordHits {
		t.Errorf("the answer carries %d hits and should carry %d:\n%s",
			len(answer.Hits), RecordHits, out)
	}
	if answer.Status != schema.StatusCut || answer.Found != RecordHits+5 ||
		answer.Shown != RecordHits {
		t.Errorf("the answer does not say what it did not show: %s", out)
	}
}

func TestTheRecordIndexesTheChannelsOwnMessageEvents(t *testing.T) {
	if store.MessageEvents.Inbound != notify.EventInbound {
		t.Errorf("the record indexes %q and the channel writes %q",
			store.MessageEvents.Inbound, notify.EventInbound)
	}
	if store.MessageEvents.Outbound != notify.EventOutbound {
		t.Errorf("the record indexes %q and the channel writes %q",
			store.MessageEvents.Outbound, notify.EventOutbound)
	}
}
