package core

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
)

// rollsUp is a writer pass that writes the occasion's own document and, when
// onePager is not empty, one-pager.md.
func rollsUp(rollup, onePager string) model.MockRule {
	files := map[string]string{}
	if rollup != "" {
		files["$DOC"] = rollup
	}
	if onePager != "" {
		files[OnePagerFile] = onePager
	}
	return model.DeskWrites(files)
}

func needsDesk(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bwrap is not installed")
	}
}

func consolidating(t *testing.T, rollup, onePager string) *Core {
	t.Helper()
	needsDesk(t)
	c := loop(t, rollsUp(rollup, onePager))
	if _, _, err := c.Store.UpdateOwner(store.OwnerUpdate{
		Name: ptr("Alex Rivera"), Timezone: ptr("America/New_York"),
	}); err != nil {
		t.Fatal(err)
	}
	return c
}

func ptr(s string) *string { return &s }

func today(c *Core) string { return c.ownerDay(time.Now()) }

func TestADayBecomesOneDocumentOffTheSpansAndTheDecisions(t *testing.T) {
	const written = "The lease question was answered and the flight was declined."
	c := consolidating(t, written, "Open\n- nothing (2026-09-11)")

	task, err := c.Store.CreateTask("what does the lease say about pets?", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindAnswer, Title: "Pets",
		Body: "The lease allows one cat with the landlord's written consent.",
	}); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.SetTaskStatus(task.ID, store.TaskClosed); err != nil {
		t.Fatal(err)
	}
	_ = c.Store.Append(EventTaskClosed, store.EventIDs{TaskID: task.ID},
		map[string]any{"status": "closed"})

	_ = c.Store.Append("proposal.declined", store.EventIDs{},
		map[string]any{"action": "book the 6am flight"})

	from, to, err := c.dayBounds(today(c))
	if err != nil {
		t.Fatal(err)
	}
	slices, err := c.dayRecord(from, to)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Join(slices, "")
	for _, want := range []string{
		`<span id="` + task.ID + `"`,
		"what does the lease say about pets?",
		"The lease allows one cat with the landlord's written consent.",
		`<decision event=`, "book the 6am flight",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the day the writer reads does not carry %q:\n%s", want, body)
		}
	}

	document, err := c.ConsolidateDay(context.Background(), today(c))
	if err != nil {
		t.Fatal(err)
	}
	if document.Kind != store.KindDay || document.Title != today(c) {
		t.Errorf("document = %+v, want one day titled the date", document)
	}
	if document.Notes != written {
		t.Errorf("notes = %q", document.Notes)
	}

	days, err := c.Store.StandingOfKind(store.KindDay)
	if err != nil || len(days) != 1 {
		t.Fatalf("day documents = %d (%v)", len(days), err)
	}
	listed, err := c.Store.StandingWindow(store.StandingWindowSize)
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range listed {
		if d.Kind == store.KindDay {
			t.Errorf("a day is in the subject index: %+v", d)
		}
	}

	if got := c.OnePager(); got != "Open\n- nothing (2026-09-11)" {
		t.Errorf("the one-pager = %q", got)
	}
}

func TestTheDayPassReadsWhatPassedAndLeavesThePlumbingOut(t *testing.T) {
	c := consolidating(t, "The day.", "Open\n- nothing (2026-09-11)")
	task, err := c.Store.CreateTask("find a plumber", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	on := store.EventIDs{TaskID: task.ID}
	_ = c.Store.Append("browser.opened", on,
		map[string]any{"url": "https://plumbers.example/quotes"})
	_ = c.Store.Append("tool.called", on,
		map[string]any{"tool": "web", "input": "plumbers near the flat"})
	_ = c.Store.Append("request.completed", on, map[string]any{"ms": 4417})
	_ = c.Store.Append("channel.delivered", on, map[string]any{"messageId": "msg-delivered"})
	_ = c.Store.Append("artifact.created", on,
		map[string]any{"kind": "evidence", "title": "Screenshot 13 of the quote form"})
	_ = c.Store.Append("artifact.created", on,
		map[string]any{"kind": "report", "title": "Three plumbers compared"})
	_ = c.Store.Append("step.failed", on,
		map[string]any{"why": "the quote form wanted a postcode"})
	_ = c.Store.Append("vault.filled", on,
		map[string]any{"kind": "card", "name": "0042", "fields": []string{"number", "cvv"}})
	_ = c.Store.Append("ledger.settled", on,
		map[string]any{"what": "the plumber's call-out fee", "amountCents": 8500})

	from, to, err := c.dayBounds(today(c))
	if err != nil {
		t.Fatal(err)
	}
	slices, err := c.dayRecord(from, to)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Join(slices, "")
	for _, want := range []string{"step.failed", "the quote form wanted a postcode",
		"vault.filled", "0042", "ledger.settled", "the plumber's call-out fee",
		"Three plumbers compared"} {
		if !strings.Contains(body, want) {
			t.Errorf("the day does not carry %q:\n%s", want, body)
		}
	}
	for _, gone := range []string{"browser.opened", "plumbers.example", "tool.called",
		"plumbers near the flat", "request.completed", "channel.delivered",
		"msg-delivered", "Screenshot 13"} {
		if strings.Contains(body, gone) {
			t.Errorf("the day carries the plumbing %q:\n%s", gone, body)
		}
	}
}

func TestADayThatFitsIsOneSliceAsItWas(t *testing.T) {
	lines := []string{"<message from=\"owner\">hello</message>\n",
		"<message from=\"agent\">hi</message>\n"}
	slices := sliceDay(lines, RollupChars)
	if len(slices) != 1 || slices[0] != lines[0]+lines[1] {
		t.Errorf("a day that fits was sliced: %q", slices)
	}
}

// A day over the slice size reaches the writer whole, in one pass.
func TestADayOverTheCapReachesTheWriterWholeInOnePass(t *testing.T) {
	c := consolidating(t, "The whole day.", "Open\n- nothing (2026-09-22)")
	filler := strings.Repeat("and then a little more about the flat. ", RollupChars/2/40)
	marks := []string{"MARK-DAWN", "MARK-MORNING", "MARK-NOON", "MARK-EVENING", "MARK-NIGHT"}
	for _, mark := range marks {
		_ = c.Store.Append(store.MessageEvents.Inbound, store.EventIDs{},
			map[string]any{"text": mark + " " + filler})
	}

	document, err := c.ConsolidateDay(context.Background(), today(c))
	if err != nil {
		t.Fatal(err)
	}
	if document.Notes != "The whole day." {
		t.Errorf("the day stands as %q", document.Notes)
	}
	if passes := rollupPasses(t, c); passes != 1 {
		t.Fatalf("the day went out in %d passes, want 1", passes)
	}
	records, err := filepath.Glob(filepath.Join(c.Store.DataDir(), DeskDir, "day-*", "record.md"))
	if err != nil || len(records) != 1 {
		t.Fatalf("records at the desk = %v (%v)", records, err)
	}
	raw, err := os.ReadFile(records[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, mark := range marks {
		if n := strings.Count(string(raw), mark); n != 1 {
			t.Errorf("%s is in the record %d times, want once", mark, n)
		}
	}
	if rolled := events(t, c, EventRolledUp); len(rolled) != 1 {
		t.Errorf("%s events = %d, want 1", EventRolledUp, len(rolled))
	}
}

func TestAWeekIsWrittenOutOfItsDaysAndTheDaysAreKept(t *testing.T) {
	const written = "Two viewings booked; the lease is still unanswered."
	c := consolidating(t, written, "Open\n- the lease (2026-09-13)")

	sunday := "2026-09-13"
	end, err := time.Parse(DayFormat, sunday)
	if err != nil {
		t.Fatal(err)
	}
	for back := 6; back >= 0; back-- {
		date := end.AddDate(0, 0, -back).Format(DayFormat)
		if _, err := c.Store.CreateStandingDocument(store.StandingInput{
			Title: date, Kind: store.KindDay, Notes: "On " + date + ", a viewing.",
		}); err != nil {
			t.Fatal(err)
		}
	}

	week, err := c.ConsolidateWeek(context.Background(), sunday)
	if err != nil {
		t.Fatal(err)
	}
	if week.Kind != store.KindWeek || week.Title != WeekTitle(sunday) {
		t.Errorf("week = %+v", week)
	}
	if week.Notes != written {
		t.Errorf("notes = %q", week.Notes)
	}
	days, err := c.Store.StandingOfKind(store.KindDay)
	if err != nil || len(days) != 7 {
		t.Fatalf("days = %d (%v), want all seven kept", len(days), err)
	}
}

func TestARerunOverADayRewritesItInPlaceWithOneMoreVersion(t *testing.T) {

	first := rollsUp("A first reading.", "Open\n- nothing (2026-09-11)")
	first.Times = 1
	c := loop(t, first,
		rollsUp("A second reading, which is the one that stands.",
			"Open\n- nothing (2026-09-11)"))
	if _, _, err := c.Store.UpdateOwner(store.OwnerUpdate{
		Name: ptr("Alex Rivera"), Timezone: ptr("America/New_York"),
	}); err != nil {
		t.Fatal(err)
	}
	date := today(c)

	one, err := c.ConsolidateDay(context.Background(), date)
	if err != nil {
		t.Fatal(err)
	}
	if one.Version != 1 {
		t.Errorf("version = %d, want the first write", one.Version)
	}

	second, err := c.ConsolidateDay(context.Background(), date)
	if err != nil {
		t.Fatal(err)
	}
	if second.ID != one.ID {
		t.Errorf("a second pass opened %s beside %s", second.ID, one.ID)
	}
	if second.Version != 2 {
		t.Errorf("version = %d, want one more", second.Version)
	}
	if second.Notes != "A second reading, which is the one that stands." {
		t.Errorf("notes = %q", second.Notes)
	}
	days, err := c.Store.StandingOfKind(store.KindDay)
	if err != nil || len(days) != 1 {
		t.Fatalf("day documents = %d (%v)", len(days), err)
	}
	history, err := c.StandingHistory(one.ID)
	if err != nil || len(history) != 2 {
		t.Fatalf("history = %d versions (%v), want both readings", len(history), err)
	}
	if history[0].Notes != "A first reading." {
		t.Errorf("the first reading is not in the history: %+v", history[0])
	}
}

func TestADayWithNothingRememberedLeavesThePreferencesAlone(t *testing.T) {
	c := consolidating(t, "A quiet day.", "Open\n- nothing (2026-09-11)")
	writtenDown(t, c, "the owner books aisle seats")
	before, err := c.Store.PreferenceFiles()
	if err != nil {
		t.Fatal(err)
	}

	if _, err := c.ConsolidateDay(context.Background(), today(c)); err != nil {
		t.Fatal(err)
	}

	after, err := c.Store.PreferenceFiles()
	if err != nil || len(after) != len(before) ||
		store.RenderPreferenceFile(after[0]) != store.RenderPreferenceFile(before[0]) {
		t.Errorf("the preferences moved: %+v → %+v (%v)", before, after, err)
	}
}

func TestADayPassRunTwiceLeavesAFileItDidNotWriteAsItStood(t *testing.T) {
	c := consolidating(t, "A day.", "Open\n- nothing (2026-09-11)")
	writtenDown(t, c, "the owner books aisle seats")
	date := today(c)
	if _, err := c.ConsolidateDay(context.Background(), date); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConsolidateDay(context.Background(), date); err != nil {
		t.Fatal(err)
	}
	if got := fileText(t, c, seededFile); got != seededProse+"\n\nthe owner books aisle seats" {
		t.Errorf("the file reads %q, want its prose once, as it stood", got)
	}
}

func TestTheLoopsFirstItemIsTheOnePager(t *testing.T) {
	c := onWriter(t)
	if _, _, err := c.Store.WriteIndex(store.KindOnePager,
		"Open\n- the lease is unanswered (t1, 2026-09-11)"); err != nil {
		t.Fatal(err)
	}
	first := c.stateBlock()
	if !strings.Contains(first, "<"+prompts.OnePagerBlock) {
		t.Errorf("the loop's first item is not the one-pager:\n%s", first)
	}
	if !strings.Contains(first, "the lease is unanswered") {
		t.Errorf("the one-pager is not in it:\n%s", first)
	}
}

func walkNow() time.Time { return time.Now() }

func daysBack(t *testing.T, c *Core, now time.Time, back int) string {
	t.Helper()
	day, err := time.Parse(DayFormat, c.ownerDay(now))
	if err != nil {
		t.Fatal(err)
	}
	return day.AddDate(0, 0, -back).Format(DayFormat)
}

func saidOn(t *testing.T, c *Core, date, text string) int64 {
	t.Helper()
	place, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	day, err := time.ParseInLocation(DayFormat, date, place)
	if err != nil {
		t.Fatal(err)
	}
	return saidAt(t, c, day.Add(12*time.Hour), store.MessageEvents.Inbound, "", text)
}

func rolledFor(t *testing.T, c *Core, kind string) []string {
	t.Helper()
	found := []string{}
	for _, payload := range events(t, c, EventRolledUp) {
		if payload["kind"] == kind {
			found = append(found, text(payload, "for"))
		}
	}
	return found
}

func rollupPasses(t *testing.T, c *Core) int {
	t.Helper()
	n := 0
	for _, asked := range mockOf(t, c).Asked() {
		if strings.Contains(model.MockPrompt(asked), model.DeskMarker) {
			n++
		}
	}
	return n
}

// failsFor answers the day pass of date once with text and no call.
func failsFor(date string) model.MockRule {
	return model.MockRule{When: store.RollupPath(store.KindDay, date),
		Reply: "No call this time.", Times: 1}
}

func timesIn(list []string, want string) int {
	n := 0
	for _, one := range list {
		if one == want {
			n++
		}
	}
	return n
}

func TestAFailedDayDoesNotStopTheLaterDaysAndIsRetriedOnTheNextRun(t *testing.T) {
	c := consolidating(t, "A day.", "Open")
	now := walkNow()
	early, middle, late := daysBack(t, c, now, 5), daysBack(t, c, now, 4), daysBack(t, c, now, 3)
	for _, date := range []string{early, middle, late} {
		saidOn(t, c, date, "a note on "+date)
	}
	c.Models.MockRules = append([]model.MockRule{failsFor(middle)}, c.Models.MockRules...)

	c.consolidate(context.Background(), now)
	days := rolledFor(t, c, store.KindDay)
	if timesIn(days, early) != 1 || timesIn(days, late) != 1 || timesIn(days, middle) != 0 {
		t.Fatalf("after the first run the days rolled up are %v", days)
	}
	failed := events(t, c, EventConsolidateFailed)
	if len(failed) == 0 || failed[len(failed)-1]["for"] != middle {
		t.Errorf("the failed day was not recorded: %v", failed)
	}

	c.consolidate(context.Background(), now)
	days = rolledFor(t, c, store.KindDay)
	if timesIn(days, middle) != 1 || timesIn(days, early) != 1 || timesIn(days, late) != 1 {
		t.Errorf("after the second run the days rolled up are %v, want the failed day once more", days)
	}
}

func TestADayOlderThanTheWindowIsNeverWritten(t *testing.T) {
	c := consolidating(t, "A day.", "Open")
	now := walkNow()
	old, recent := daysBack(t, c, now, RollupWindow+1), daysBack(t, c, now, 1)
	saidOn(t, c, old, "an old note")
	saidOn(t, c, recent, "a recent note")

	c.consolidate(context.Background(), now)
	c.consolidate(context.Background(), now)
	days := rolledFor(t, c, store.KindDay)
	if timesIn(days, old) != 0 || timesIn(days, recent) != 1 || len(days) != 1 {
		t.Errorf("the days rolled up are %v, want only %s", days, recent)
	}
}

func TestADayWrittenUnderAnEarlierRenderIsWrittenAgain(t *testing.T) {
	c := consolidating(t, "A day.", "Open")
	now := walkNow()
	for back := 1; back <= RollupWindow; back++ {
		date := daysBack(t, c, now, back)
		document, err := c.Store.CreateStandingDocument(store.StandingInput{
			Title: date, Kind: store.KindDay, Notes: "Written under the old render.",
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := c.Store.Append(EventRolledUp, store.EventIDs{StandingID: document.ID},
			map[string]any{"kind": store.KindDay, "for": date, "id": document.ID,
				"version": 1}); err != nil {
			t.Fatal(err)
		}
	}

	c.consolidate(context.Background(), now)
	for back := 1; back <= RollupWindow; back++ {
		date := daysBack(t, c, now, back)
		document, err := c.Store.StandingByTitle(store.KindDay, date)
		if err != nil || document.Notes != "A day." {
			t.Errorf("%s reads %q (%v), want it written again", date, document.Notes, err)
		}
	}
	for _, payload := range events(t, c, EventRolledUp)[RollupWindow:] {
		if render, _ := payload["render"].(float64); int(render) != DayRenderVersion {
			t.Errorf("a new rollup says render %v, want %d", payload["render"], DayRenderVersion)
		}
	}

	passes := rollupPasses(t, c)
	c.consolidate(context.Background(), now)
	if again := rollupPasses(t, c); again != passes {
		t.Errorf("a run over a written window made %d more passes, want none", again-passes)
	}
}

func TestADayWrittenLateRewritesItsWeek(t *testing.T) {
	c := consolidating(t, "A day.", "Open")
	now := walkNow()
	sunday := ""
	for back := 1; back <= RollupWindow; back++ {
		date := daysBack(t, c, now, back)
		if day, _ := time.Parse(DayFormat, date); day.Weekday() == time.Sunday {
			sunday = date
			continue
		}
		if _, err := c.ConsolidateDay(context.Background(), date); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := c.ConsolidateWeek(context.Background(), sunday); err != nil {
		t.Fatal(err)
	}
	saidOn(t, c, sunday, "a note that came in late")

	c.consolidate(context.Background(), now)
	if weeks := rolledFor(t, c, store.KindWeek); timesIn(weeks, WeekTitle(sunday)) != 2 {
		t.Errorf("the week was rolled up %d times, want once more after its late day",
			timesIn(weeks, WeekTitle(sunday)))
	}
	if days := rolledFor(t, c, store.KindDay); timesIn(days, sunday) != 1 {
		t.Errorf("the late day was rolled up %d times, want once", timesIn(days, sunday))
	}

	passes := rollupPasses(t, c)
	c.consolidate(context.Background(), now)
	if again := rollupPasses(t, c); again != passes {
		t.Errorf("a run with nothing changed made %d more passes, want none", again-passes)
	}
}

func TestTheDayLeavesOutWritesToTheDocumentsItIsShownAndCitesTasksAndArtifacts(t *testing.T) {
	c := consolidating(t, "The day.", "Open")
	task, err := c.Store.CreateTask("find a plumber", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	on := store.EventIDs{TaskID: task.ID}
	written := []struct {
		kind    string
		payload map[string]any
	}{
		{EventPreferenceFiled, map[string]any{"id": "WRITE-FILED"}},
		{EventPreferencesTended, map[string]any{"for": "WRITE-TENDED"}},
		{EventStandingUpdated, map[string]any{"by": "system", "notes": "WRITE-SYSTEM-NOTES"}},
		{EventStandingCreated, map[string]any{"by": "system", "title": "WRITE-SYSTEM-TITLE"}},
		{"standing.normalized", map[string]any{"title": "WRITE-NORMALIZED"}},
		{"librarian.updated", map[string]any{"by": "task", "text": "WRITE-LIBRARIAN"}},
		{EventMemoryForgotten, map[string]any{"body": "WRITE-FORGOTTEN"}},
		{"memory.taxonomy", map[string]any{"text": "WRITE-TAXONOMY"}},
		{EventRolledUp, map[string]any{"for": "WRITE-ROLLED"}},
		{EventWriterDropped, map[string]any{"why": "WRITE-DROPPED"}},
		{EventStandingUpdated, map[string]any{"by": ByOwner, "notes": "OWNER-NOTES"}},
		{store.EventStandingHandEdited, map[string]any{"text": "OWNER-HAND-EDIT"}},
		{"note.written", map[string]any{"note": "WORKER-NOTE"}},
	}
	for _, one := range written {
		if err := c.Store.Append(one.kind, on, one.payload); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.Store.Append(store.MessageEvents.Inbound, on,
		map[string]any{"text": "any luck with the plumber?"}); err != nil {
		t.Fatal(err)
	}
	if err := c.Store.Append("artifact.created",
		store.EventIDs{TaskID: task.ID, ArtifactID: "artifact-01M3PLUMBERS000000000000"},
		map[string]any{"kind": "report", "title": "Three plumbers compared"}); err != nil {
		t.Fatal(err)
	}

	from, to, err := c.dayBounds(today(c))
	if err != nil {
		t.Fatal(err)
	}
	slices, err := c.dayRecord(from, to)
	if err != nil {
		t.Fatal(err)
	}
	body := strings.Join(slices, "")
	for _, gone := range []string{"WRITE-FILED", "WRITE-TENDED", "WRITE-SYSTEM-NOTES",
		"WRITE-SYSTEM-TITLE", "WRITE-NORMALIZED", "WRITE-LIBRARIAN", "WRITE-FORGOTTEN",
		"WRITE-TAXONOMY", "WRITE-ROLLED", "WRITE-DROPPED"} {
		if strings.Contains(body, gone) {
			t.Errorf("the day is shown a write to a document it is shown whole (%s):\n%s",
				gone, body)
		}
	}
	for _, kept := range []string{"OWNER-NOTES", "OWNER-HAND-EDIT", "WORKER-NOTE"} {
		if !strings.Contains(body, kept) {
			t.Errorf("the day does not carry %s:\n%s", kept, body)
		}
	}
	for _, want := range []string{
		`<message from="owner" event="`,
		`task="` + task.ID + `">any luck with the plumber?</message>`,
		`<event type="artifact.created" at="`,
		`task="` + task.ID + `" artifact="artifact-01M3PLUMBERS000000000000">`,
		`<event type="note.written" at="`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the day does not carry %s:\n%s", want, body)
		}
	}
}

// writesThePage is the day pass of date writing page as one-pager.md.
func writesThePage(date, page string) model.MockRule {
	rule := model.DeskWrites(map[string]string{"$DOC": "A day.", OnePagerFile: page})
	rule.When = store.RollupPath(store.KindDay, date)
	return rule
}

// A day before the latest one is a replay: its one-pager.md is skipped.
func TestOnlyTheLatestDayChangesTheOnePager(t *testing.T) {
	const (
		then = "Where: Seattle, at the Ace Hotel."
		now  = "Where: New York, at Harbor Hostel."
	)
	c := consolidating(t, "A day.", "")
	at := walkNow()
	old, latest := daysBack(t, c, at, 5), daysBack(t, c, at, 1)
	saidOn(t, c, old, "I'm in Seattle")
	saidOn(t, c, latest, "landed in New York")
	c.Models.MockRules = append([]model.MockRule{
		writesThePage(old, then), writesThePage(latest, now),
	}, c.Models.MockRules...)

	c.consolidate(context.Background(), at)
	if page := c.OnePager(); page != now {
		t.Errorf("the one-pager reads %q, want what the latest day wrote", page)
	}

	if err := c.Store.Append(EventRolledUp, store.EventIDs{}, map[string]any{
		"kind": store.KindDay, "for": old, "render": DayRenderVersion - 1,
	}); err != nil {
		t.Fatal(err)
	}
	c.consolidate(context.Background(), at)
	if n := timesIn(rolledFor(t, c, store.KindDay), old); n != 3 {
		t.Fatalf("%s was rolled up %d times, want once more after its render went stale", old, n)
	}
	if page := c.OnePager(); page != now {
		t.Errorf("a replay of %s put the one-pager back to %q", old, page)
	}
	skipped := 0
	for _, payload := range events(t, c, EventDeskClosed) {
		if payload["for"] == old && strings.Contains(fmt.Sprint(payload["skipped"]), OnePagerFile) {
			skipped++
		}
	}
	if skipped != 2 {
		t.Errorf("the old day's one-pager was skipped on %d passes, want both", skipped)
	}

	var prompt string
	for _, asked := range mockOf(t, c).Asked() {
		if text := model.MockPrompt(asked); strings.Contains(text,
			store.RollupPath(store.KindDay, old)) {
			prompt = text
		}
	}
	if !strings.Contains(prompt, "one-pager.md stays as it is") {
		t.Errorf("the old day was not told the one-pager stays:\n%s", prompt)
	}
}

func saidAt(t *testing.T, c *Core, at time.Time, kind, taskID, text string) int64 {
	t.Helper()
	was := store.Now
	store.Now = func() time.Time { return at }
	defer func() { store.Now = was }()
	id, err := c.Store.AppendID(kind, store.EventIDs{TaskID: taskID},
		map[string]any{"text": text})
	if err != nil {
		t.Fatal(err)
	}
	return id
}
