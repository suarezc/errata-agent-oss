package trial

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/store"
)

func TestARecordSaysWhatTheRunLeftOwed(t *testing.T) {
	fake := newAgent(t)
	fake.owed = []store.Entry{
		{ID: "e1", Title: "The tickets are booked", Status: store.EntryInProgress,
			Carrier: "s2", TaskID: "t1"},

		{ID: "e2", Title: "The lease question is answered",
			Status: store.EntryPending, TaskID: "t9"},

		{ID: "e3", Title: "Renew the passport", Status: store.EntryPending},
	}
	dir := t.TempDir()
	at := &clock{at: time.Date(2026, 9, 3, 10, 0, 0, 0, time.UTC)}

	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Token: "errata-dev", Out: dir, Root: t.TempDir(),
		Poll: time.Millisecond, Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{Name: "tonight", Goal: "What's a fun activity I can do near me tonight?"}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("records = %d", len(records))
	}

	raw, err := os.ReadFile(filepath.Join(dir, "20260903-100000-tonight.json"))
	if err != nil {
		t.Fatal(err)
	}
	var record Record
	if err := json.Unmarshal(raw, &record); err != nil {
		t.Fatal(err)
	}

	if record.TaskID != "t1" {
		t.Fatalf("the record is filed under %q", record.TaskID)
	}
	if len(record.Owed) != 1 {
		t.Fatalf("owed = %+v, want this span's one entry", record.Owed)
	}
	owed := record.Owed[0]
	if owed.ID != "e1" || owed.Title != "The tickets are booked" ||
		owed.Status != string(store.EntryInProgress) || owed.Carrier != "s2" {
		t.Errorf("owed = %+v", owed)
	}
}

func TestARunThatPromisedNothingCarriesNoLedger(t *testing.T) {
	fake := newAgent(t)
	dir := t.TempDir()
	at := &clock{at: time.Date(2026, 9, 3, 10, 0, 0, 0, time.UTC)}

	records, err := Run(context.Background(), Options{
		Server: fake.server.URL, Token: "errata-dev", Out: dir, Root: t.TempDir(),
		Poll: time.Millisecond, Stdout: &strings.Builder{}, Now: at.now,
	}, []Trial{{Name: "tonight", Goal: "What's a fun activity I can do near me tonight?"}})
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	if len(records) != 1 || len(records[0].Owed) != 0 {
		t.Fatalf("owed = %+v", records[0].Owed)
	}

	raw, err := os.ReadFile(filepath.Join(dir, "20260903-100000-tonight.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "\"owed\"") {
		t.Error("a record with nothing owed carries an empty ledger")
	}
}
