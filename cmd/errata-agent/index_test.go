package main

import (
	"bytes"
	"strings"
	"testing"

	"errata-agent/internal/store"
)

func TestIndexRebuildWritesTheIndexAgainFromTheRecord(t *testing.T) {
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	// The body of a KindSource artifact is not word-indexed, so the title carries the
	// term the test searches for.
	page, err := db.AddArtifact(store.ArtifactInput{
		Kind: store.KindSource, Title: "The Larkspur reading room",
		Body: "The Larkspur reading room closes at 21:30 on the second Tuesday.",
	})
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	var out bytes.Buffer
	if err := rebuildRecordIndex(&out, dir, false); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "passages indexed") {
		t.Errorf("the rebuild said %q", out.String())
	}

	reopened, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	hits, err := reopened.SearchRecord([]string{"larkspur"})
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].ID != page.ID {
		t.Errorf("the record is not searchable after a rebuild: %+v", hits)
	}

	if a, err := reopened.GetArtifact(page.ID); err != nil ||
		!strings.Contains(a.Body, "21:30") {
		t.Errorf("the rebuild touched the record: %+v (%v)", a, err)
	}
}

func TestTheIndexCommandSaysItTouchesNothing(t *testing.T) {
	for _, want := range []string{"rebuild", "Nothing in the record is touched", "--data"} {
		if !strings.Contains(indexUsage, want) {
			t.Errorf("the usage does not say %q:\n%s", want, indexUsage)
		}
	}
}
