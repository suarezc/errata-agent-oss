package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/store"
)

func TestConsolidateRefusesTheLiveRecordWithoutBeingTold(t *testing.T) {
	err := consolidate(io.Discard, liveRecord, "2026-09-11", false, false)
	if err == nil {
		t.Fatal("the live record was written without --live")
	}
	if !strings.Contains(err.Error(), "--live") {
		t.Errorf("the refusal does not say how to mean it: %v", err)
	}

	long := filepath.Join(".", "data", "..", "data", store.DBFile)
	if err := consolidate(io.Discard, long, "2026-09-11", false, false); err == nil {
		t.Errorf("%s was written without --live", long)
	}
}

func TestConsolidateNeedsARecordAndADay(t *testing.T) {
	if err := consolidate(io.Discard, "", "2026-09-11", false, false); err == nil {
		t.Error("consolidate ran with no --db")
	}
	if err := consolidate(io.Discard, filepath.Join(t.TempDir(), store.DBFile), "",
		false, false); err == nil {
		t.Error("consolidate ran with no --day")
	}
}

func TestALiveRecordIsKnownByWhateverPathNamesIt(t *testing.T) {
	root := t.TempDir()
	live := filepath.Join(root, "data", store.DBFile)
	instance := filepath.Join(root, "data", "copies", "one", "data", store.DBFile)
	link := filepath.Join(root, "shortcut")
	if err := os.MkdirAll(filepath.Join(root, "data"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(root, "data"), link); err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	for _, path := range []string{live, instance, filepath.Join(link, store.DBFile)} {
		if !isLiveRecord(path) {
			t.Errorf("%s is not known for a live record from another directory", path)
		}
		err := consolidate(io.Discard, path, "2026-09-11", false, false)
		if err == nil || !strings.Contains(err.Error(), "--live") {
			t.Errorf("consolidate on %s: %v, want it refused", path, err)
		}
	}
	for _, path := range []string{filepath.Join(root, "rehearsal", "copy.db"),
		filepath.Join(root, "rehearsal", store.DBFile)} {
		if isLiveRecord(path) {
			t.Errorf("%s is taken for a live record", path)
		}
	}
}

func TestAGateLaneRecordIsNotTheServedRecord(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	t.Setenv(envData, filepath.Join(root, "lane", "data"))
	if !isServedRecord(filepath.Join(root, "data", store.DBFile)) {
		t.Error("data/errata-agent.db under the working directory was not the served record")
	}
	if isServedRecord(filepath.Join(root, "lane", "data", store.DBFile)) {
		t.Error("a lane's own data directory was taken for the served record")
	}
}
