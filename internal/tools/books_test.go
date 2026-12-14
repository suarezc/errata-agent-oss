package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func books(t *testing.T) *Set {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return &Set{Store: db, Seat: schema.Agent}
}

func call[T any](t *testing.T, set *Set, name string, into *T) {
	t.Helper()
	out, err := set.Run(context.Background(), name, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal([]byte(out), into); err != nil {
		t.Fatalf("%s answered %q: %v", name, out, err)
	}
}

func TestLedgerListIsTheOpenEntriesOwnerFirst(t *testing.T) {
	set := books(t)
	span, err := set.Store.CreateTask("book the flights", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	mine, err := set.Store.OpenEntry(store.EntryInput{
		Title: "Tell the owner the moment the refund lands", Description: "the whole of it",
		Carrier: "this conversation", TaskID: span.ID})
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := set.Store.OpenEntry(store.EntryInput{
		Title:   strings.Repeat("a very long outcome ", 10),
		Carrier: "the owner themselves"})
	if err != nil {
		t.Fatal(err)
	}
	settled, err := set.Store.OpenEntry(store.EntryInput{Title: "Done with", Carrier: "me"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := set.Store.CloseEntry(settled.ID, store.EntryCompleted, "told him"); err != nil {
		t.Fatal(err)
	}

	var got schema.LedgerListResult
	call(t, set, schema.LedgerList, &got)
	if got.Status != schema.StatusOK || got.Open != 2 || len(got.Entries) != 2 {
		t.Fatalf("ledger_list = %+v", got)
	}

	if got.Entries[0].Entry != theirs.ID || got.Entries[1].Entry != mine.ID {
		t.Errorf("the rows are %s then %s", got.Entries[0].Entry, got.Entries[1].Entry)
	}
	if got.Entries[1].Task != span.ID || got.Entries[1].Status != string(store.EntryPending) {
		t.Errorf("the row is %+v", got.Entries[1])
	}

	if n := len([]rune(got.Entries[0].Title)); n != RowChars+1 {
		t.Errorf("the clipped outcome is %d runes, want %d and an ellipsis", n, RowChars+1)
	}
	if strings.Contains(got.Entries[1].Title, "the whole of it") {
		t.Error("the list carries the description")
	}
	if settled.ID == got.Entries[0].Entry || settled.ID == got.Entries[1].Entry {
		t.Error("a settled entry is on the open list")
	}
}

func TestLedgerListIdsReadBackAndAnEntrySaysWhatItBlocks(t *testing.T) {
	set := books(t)
	first, err := set.Store.OpenEntry(store.EntryInput{
		Title: "Get the visa dates", Description: "he asked on Tuesday", Carrier: "me"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := set.Store.OpenEntry(store.EntryInput{
		Title: "Book the flights", Carrier: "me", BlockedBy: []string{first.ID}})
	if err != nil {
		t.Fatal(err)
	}

	var got schema.ReadResult
	out := ReadRecord(set.Store, first.ID, nil)
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatal(err)
	}
	if got.Status != schema.StatusOK || got.Kind != readEntry {
		t.Fatalf("standing_read = %+v", got)
	}
	if !strings.Contains(got.Text, "he asked on Tuesday") {
		t.Errorf("the entry came back without its description: %q", got.Text)
	}
	if len(got.Blocks) != 1 || got.Blocks[0] != second.ID {
		t.Errorf("blocks = %v, want the entry waiting on this one", got.Blocks)
	}

	out = ReadRecord(set.Store, second.ID, nil)
	var other schema.ReadResult
	if err := json.Unmarshal([]byte(out), &other); err != nil {
		t.Fatal(err)
	}
	if len(other.Blocks) != 0 {
		t.Errorf("blocks = %v on the entry that is itself blocked", other.Blocks)
	}
}

func TestWakeListIsTheStandingClockAndItsIdsReadBackWhole(t *testing.T) {
	set := books(t)
	later, err := set.Store.AddWake(store.WakeInput{
		Kind: store.WakeExact, At: time.Now().Add(48 * time.Hour),
		Prompt: "Check whether the drop went live"})
	if err != nil {
		t.Fatal(err)
	}
	soon, err := set.Store.AddWake(store.WakeInput{
		Kind: store.WakeCadence, At: time.Now().Add(time.Hour), Every: "24h",
		Prompt:  strings.Repeat("read the invoice page again ", 8),
		Trigger: "the invoice shows paid"})
	if err != nil {
		t.Fatal(err)
	}
	ended, err := set.Store.AddWake(store.WakeInput{
		Kind: store.WakeClock, At: time.Now().Add(time.Minute), Prompt: "over already"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := set.Store.EndWake(ended.ID); err != nil {
		t.Fatal(err)
	}

	var got schema.WakeListResult
	call(t, set, schema.WakeList, &got)
	if got.Status != schema.StatusOK || got.Standing != 2 || len(got.Wakes) != 2 {
		t.Fatalf("wake_list = %+v", got)
	}
	if got.Wakes[0].Wake != soon.ID || got.Wakes[1].Wake != later.ID {
		t.Errorf("the clock is %s then %s", got.Wakes[0].Wake, got.Wakes[1].Wake)
	}
	if got.Wakes[0].Every != "24h" || got.Wakes[0].Trigger != "the invoice shows paid" {
		t.Errorf("the row is %+v", got.Wakes[0])
	}
	if got.Wakes[1].Every != "" || got.Wakes[1].Trigger != "" {
		t.Errorf("a one-shot with no trigger is written %+v", got.Wakes[1])
	}
	if n := len([]rune(got.Wakes[0].Prompt)); n != RowChars+1 {
		t.Errorf("the clipped prompt is %d runes, want %d and an ellipsis", n, RowChars+1)
	}

	var whole schema.ReadResult
	if err := json.Unmarshal([]byte(ReadRecord(set.Store, soon.ID, nil)), &whole); err != nil {
		t.Fatal(err)
	}
	if whole.Status != schema.StatusOK || whole.Kind != readWake {
		t.Fatalf("standing_read on a wake = %+v", whole)
	}
	if !strings.Contains(whole.Text, strings.TrimSpace(soon.Prompt)) ||
		!strings.Contains(whole.Text, "the invoice shows paid") {
		t.Errorf("the wake came back as %q", whole.Text)
	}

	var gone schema.ReadResult
	if err := json.Unmarshal([]byte(ReadRecord(set.Store, ended.ID, nil)), &gone); err != nil {
		t.Fatal(err)
	}
	if gone.Status != schema.StatusOK || !strings.Contains(gone.Text, "over already") {
		t.Errorf("an ended wake reads back as %+v", gone)
	}

	var missing schema.ReadResult
	if err := json.Unmarshal([]byte(ReadRecord(set.Store,
		"wake-00000000000000000000000000", nil)), &missing); err != nil {
		t.Fatal(err)
	}
	if missing.Status != schema.StatusNotFound || missing.Kind != readWake {
		t.Errorf("an unknown wake id reads %+v", missing)
	}
}

func TestWorkerListIsTheRunningWorkersAndNotTheLoopsOwnStep(t *testing.T) {
	set := books(t)
	span, err := set.Store.CreateTask("find a flat", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	add := func(kind store.StepKind, title string) store.Step {
		t.Helper()
		step, err := set.Store.AddStep(store.StepInput{
			TaskID: span.ID, Kind: kind, Title: title, Brief: "b"})
		if err != nil {
			t.Fatal(err)
		}
		return step
	}
	loop := add(store.KindLoop, "find a flat")
	running := add(store.KindWorker, strings.Repeat("search the listings ", 9))
	landed := add(store.KindWorker, "already done")
	pending := add(store.KindWorker, "not started")
	for _, id := range []string{loop.ID, running.ID, landed.ID} {
		if claimed, err := set.Store.ClaimStep(id); err != nil || !claimed {
			t.Fatalf("claiming %s: %v", id, err)
		}
	}
	if err := set.Store.FinishStep(landed.ID, store.StepDone, "found three", ""); err != nil {
		t.Fatal(err)
	}

	var got schema.WorkerListResult
	call(t, set, schema.WorkerList, &got)
	if got.Status != schema.StatusOK || got.Running != 1 || len(got.Workers) != 1 {
		t.Fatalf("worker_list = %+v", got)
	}
	row := got.Workers[0]
	if row.Worker != running.ID || row.Task != span.ID ||
		row.Status != string(store.StepClaimed) {
		t.Errorf("the row is %+v", row)
	}
	if n := len([]rune(row.Title)); n != RowChars+1 {
		t.Errorf("the clipped title is %d runes, want %d and an ellipsis", n, RowChars+1)
	}
	for _, gone := range []string{loop.ID, landed.ID, pending.ID} {
		if strings.Contains(schema.Answer(got), gone) {
			t.Errorf("%s is on the list of running workers", gone)
		}
	}
}

func TestStandingListIsTitlesOnlyAndItsIdsReadBackWhole(t *testing.T) {
	set := books(t)
	first, err := set.Store.CreateStandingDocument(store.StandingInput{
		Title: "New York, October", Brief: "two of us, mid budget",
		Notes: "the Thursday flight is held"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := set.Store.CreateStandingDocument(store.StandingInput{
		Title: "Two-bed in Cambridge", Notes: "three viewings booked"})
	if err != nil {
		t.Fatal(err)
	}

	var got schema.StandingListResult
	call(t, set, schema.StandingList, &got)
	if got.Status != schema.StatusOK || got.Held != len(got.Documents) {
		t.Fatalf("standing_list = %+v", got)
	}
	held := map[string]schema.StandingRow{}
	for _, row := range got.Documents {
		held[row.Document] = row
	}
	if held[first.ID].Title != "New York, October" || held[second.ID].Title != "Two-bed in Cambridge" {
		t.Errorf("the documents came back as %+v", got.Documents)
	}
	if held[first.ID].Updated == "" {
		t.Error("a row says nothing about when it was last written")
	}

	whole := schema.Answer(got)
	for _, body := range []string{"two of us, mid budget", "the Thursday flight is held",
		"three viewings booked"} {
		if strings.Contains(whole, body) {
			t.Errorf("the list carries %q", body)
		}
	}
	var read schema.ReadResult
	if err := json.Unmarshal([]byte(ReadRecord(set.Store, first.ID, nil)), &read); err != nil {
		t.Fatal(err)
	}
	if read.Status != schema.StatusOK || read.Kind != readStanding ||
		!strings.Contains(read.Text, "the Thursday flight is held") {
		t.Errorf("standing_read = %+v", read)
	}
}

func TestTheListsAnswerOkOnEmptyBooks(t *testing.T) {
	set := books(t)
	for _, name := range []string{schema.LedgerList, schema.WakeList,
		schema.WorkerList, schema.StandingList} {
		out, err := set.Run(context.Background(), name, "")
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			Status string `json:"status"`
		}
		if err := json.Unmarshal([]byte(out), &got); err != nil {
			t.Fatal(err)
		}
		if got.Status != schema.StatusOK {
			t.Errorf("%s on empty books = %q", name, out)
		}
	}
}

func TestWorkerListNamesParkedWorkersWithWhenTheyRetire(t *testing.T) {
	set := books(t)
	span, err := set.Store.CreateTask("get a car", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	add := func(title string) store.Step {
		step, err := set.Store.AddStep(store.StepInput{
			TaskID: span.ID, Kind: store.KindWorker, Title: title, Brief: title,
		})
		if err != nil {
			t.Fatal(err)
		}
		if claimed, err := set.Store.ClaimStep(step.ID); err != nil || !claimed {
			t.Fatalf("claim = %v, %v", claimed, err)
		}
		return step
	}
	quoting := add("Price the ride")
	add("Check the flight")
	if parked, err := set.Store.ParkStep(quoting.ID, "$18.40, 4 min away", time.Now()); err != nil || !parked {
		t.Fatalf("park = %v, %v", parked, err)
	}

	var got schema.WorkerListResult
	call(t, set, schema.WorkerList, &got)
	if got.Running != 1 || got.Parked != 1 || len(got.Workers) != 2 {
		t.Fatalf("running %d, parked %d, rows %d; want 1, 1, 2", got.Running, got.Parked, len(got.Workers))
	}
	row := got.Workers[0]
	if row.Worker != quoting.ID || row.Status != string(store.StepParked) {
		t.Fatalf("first row = %+v, want the parked quote", row)
	}
	if row.ParkedAt == "" || row.Retires == "" || row.ParkedAt == row.Retires {
		t.Errorf("parked row gives parkedAt %q and retires %q", row.ParkedAt, row.Retires)
	}
	if running := got.Workers[1]; running.ParkedAt != "" || running.Retires != "" {
		t.Errorf("a running worker carries park times: %+v", running)
	}
}

func TestWorkerListSaysWhoHasABrowserAndWhoGotNone(t *testing.T) {
	set := books(t)
	span, err := set.Store.CreateTask("book a room", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	add := func(title string, meta map[string]any) store.Step {
		step, err := set.Store.AddStep(store.StepInput{
			TaskID: span.ID, Kind: store.KindWorker, Title: title, Brief: title,
		})
		if err != nil {
			t.Fatal(err)
		}
		if claimed, err := set.Store.ClaimStep(step.ID); err != nil || !claimed {
			t.Fatalf("claim = %v, %v", claimed, err)
		}
		if err := set.Store.SetStepMeta(step.ID, meta); err != nil {
			t.Fatal(err)
		}
		return step
	}
	since := time.Date(2026, 9, 30, 8, 0, 0, 0, time.UTC).Format(time.RFC3339)
	checkout := add("Hold the checkout", map[string]any{store.MetaBrowserKind: store.BrowserWritable})
	reader := add("Read the timetable", map[string]any{store.MetaBrowserKind: store.BrowserReadCopy})
	fare := add("Price the fare", map[string]any{
		store.MetaBrowserWait: store.BrowserNone, store.MetaBrowserWaitSince: since,
		store.MetaBrowserMisses: 2,
		store.MetaBrowserHeldBy: []map[string]any{
			{"step": checkout.ID, "kind": store.BrowserWritable, "since": since},
			{"step": reader.ID, "kind": store.BrowserReadCopy, "since": since},
		},
	})
	if parked, err := set.Store.ParkStep(fare.ID, "no browser came free", time.Now()); err != nil || !parked {
		t.Fatalf("park = %v, %v", parked, err)
	}

	var got schema.WorkerListResult
	call(t, set, schema.WorkerList, &got)
	rows := map[string]schema.WorkerRow{}
	for _, row := range got.Workers {
		rows[row.Worker] = row
	}
	if rows[checkout.ID].Browser != store.BrowserWritable || rows[reader.ID].Browser != store.BrowserReadCopy {
		t.Errorf("browsers = %q and %q, want writable and read_copy",
			rows[checkout.ID].Browser, rows[reader.ID].Browser)
	}
	row := rows[fare.ID]
	if row.BrowserWait != store.BrowserNone || row.Misses != 2 || row.WaitSince == "" {
		t.Errorf("browserless row = %+v", row)
	}
	if len(row.HeldBy) != 2 || row.HeldBy[0].Worker != checkout.ID ||
		row.HeldBy[1].Browser != store.BrowserReadCopy || row.HeldBy[0].Since == "" {
		t.Errorf("heldBy = %+v", row.HeldBy)
	}
}
