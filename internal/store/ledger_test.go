package store

import (
	"strings"
	"testing"
)

func TestALedgerEntryIsOwedUntilItIsSettledAndKeptAfter(t *testing.T) {
	s := openTestStore(t)
	first, err := s.OpenEntry(EntryInput{
		Title: "Tell the owner the moment export controls exist",
		Description: "Promised 2026-09-12 22:09 (m41). He declined filing feedback " +
			"twice — do not re-offer.",
		Carrier: "the loop", Anchor: "m41",
	})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.OpenEntry(EntryInput{Title: "Verify the Wanderlog itinerary",
		BlockedBy: []string{first.ID, " ", ""}, TaskID: "task-01JBQ9"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first.ID, "entry-") || second.ID <= first.ID {
		t.Fatalf("ids: %s, %s", first.ID, second.ID)
	}
	if first.Status != EntryPending || len(second.BlockedBy) != 1 ||
		second.BlockedBy[0] != first.ID {
		t.Fatalf("opened as %+v and %+v", first, second)
	}

	if first.TaskID != "" || second.TaskID != "task-01JBQ9" {
		t.Fatalf("spans: %q and %q", first.TaskID, second.TaskID)
	}

	status, text := EntryInProgress, "Checked the release notes 2026-09-20: nothing yet."
	updated, err := s.UpdateEntry(first.ID, EntryPatch{Status: &status, Description: &text})
	if err != nil {
		t.Fatal(err)
	}
	if updated.Status != EntryInProgress || updated.Description != text || updated.Anchor != "m41" {
		t.Fatalf("updated to %+v", updated)
	}
	if updated.TaskID != "" {
		t.Errorf("a rewrite gave %s a span: %q", first.ID, updated.TaskID)
	}
	open, err := s.OpenEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 2 || open[0].ID != first.ID || open[1].ID != second.ID ||
		open[1].TaskID != "task-01JBQ9" {
		t.Fatalf("owed: %+v", open)
	}

	its, err := s.OpenEntriesFor("task-01JBQ9")
	if err != nil || len(its) != 1 || its[0].ID != second.ID {
		t.Fatalf("owed out of task-01JBQ9: %+v (%v)", its, err)
	}
	if none, err := s.OpenEntriesFor(" "); err != nil || len(none) != 0 {
		t.Fatalf("owed out of no span: %+v (%v)", none, err)
	}

	closed, err := s.CloseEntry(first.ID, EntryCompleted, "told him, release 4.2")
	if err != nil {
		t.Fatal(err)
	}
	if closed.Status != EntryCompleted || closed.ClosedAt == "" || closed.ClosedHow != "told him, release 4.2" {
		t.Fatalf("closed as %+v", closed)
	}
	if open, _ = s.OpenEntries(); len(open) != 1 || open[0].ID != second.ID {
		t.Fatalf("after settling: %+v", open)
	}
	kept, err := s.GetEntry(first.ID)
	if err != nil || kept.Status != EntryCompleted || kept.Description != text {
		t.Fatalf("%s after closing: %+v, %v", first.ID, kept, err)
	}

	if _, err := s.UpdateEntry(first.ID, EntryPatch{Description: &text}); err == nil {
		t.Fatal("a closed entry was rewritten")
	}
	if _, err := s.CloseEntry(first.ID, EntryDeleted, "again"); err == nil {
		t.Fatal("a closed entry was closed again")
	}
	if _, err := s.CloseEntry(second.ID, EntryPending, ""); err == nil {
		t.Fatal("an entry closed as pending")
	}

	if _, err := s.GetEntry("b9"); err == nil {
		t.Fatal("an entry nobody wrote was found")
	}
}

func TestADeletedLedgerEntryIsKept(t *testing.T) {
	s := openTestStore(t)
	e, err := s.OpenEntry(EntryInput{Title: "Book the tasting menu"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CloseEntry(e.ID, EntryDeleted, "the owner said never mind"); err != nil {
		t.Fatal(err)
	}
	kept, err := s.GetEntry(e.ID)
	if err != nil || kept.Status != EntryDeleted || kept.ClosedHow != "the owner said never mind" {
		t.Fatalf("deleted entry: %+v, %v", kept, err)
	}
	if open, _ := s.OpenEntries(); len(open) != 0 {
		t.Fatalf("still owed: %+v", open)
	}
}

func TestListEntriesIsTheLedgerWholeOldestFirst(t *testing.T) {
	s := openTestStore(t)
	first, err := s.OpenEntry(EntryInput{Title: "The room is booked", TaskID: "t1"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.OpenEntry(EntryInput{Title: "The lease question is answered"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CloseEntry(first.ID, EntryCompleted, "booked"); err != nil {
		t.Fatal(err)
	}

	open, err := s.OpenEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(open) != 1 || open[0].ID != second.ID {
		t.Fatalf("what is owed = %+v", open)
	}
	all, err := s.ListEntries()
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 2 || all[0].ID != first.ID || all[1].ID != second.ID {
		t.Fatalf("the ledger whole = %+v", all)
	}
	if all[0].Status != EntryCompleted || all[0].ClosedHow != "booked" {
		t.Errorf("the settled entry reads %+v", all[0])
	}
	if all[0].TaskID != "t1" || all[1].TaskID != "" {
		t.Errorf("the spans read %q and %q", all[0].TaskID, all[1].TaskID)
	}
}
