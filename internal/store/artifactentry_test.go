package store

import "testing"

func TestAnArtifactHangsOffTheEntryItWasWrittenUnder(t *testing.T) {
	s := openTestStore(t)
	span, err := s.CreateTask("book the four stays", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := s.OpenEntry(EntryInput{
		Title: "The four stays are booked", Carrier: "the loop", TaskID: span.ID,
	})
	if err != nil {
		t.Fatal(err)
	}

	early, err := s.AddArtifact(ArtifactInput{TaskID: span.ID, Kind: KindSource,
		Title: "The brief", Body: "the ask, as it arrived"})
	if err != nil {
		t.Fatal(err)
	}
	if early.EntryID != "" {
		t.Fatalf("an artifact nothing stamped carries %q", early.EntryID)
	}
	first, err := s.AddArtifact(ArtifactInput{TaskID: span.ID, EntryID: entry.ID,
		Kind: KindDraft, Title: "Aviemore", Body: "the room"})
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.AddArtifact(ArtifactInput{TaskID: span.ID, EntryID: " " + entry.ID + " ",
		Kind: KindAnswer, Title: "Answer", Body: "all four are held"})
	if err != nil {
		t.Fatal(err)
	}
	if first.EntryID != entry.ID || second.EntryID != entry.ID {
		t.Fatalf("stamps: %q and %q, want %s", first.EntryID, second.EntryID, entry.ID)
	}
	read, err := s.GetArtifact(second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if read.EntryID != entry.ID {
		t.Fatalf("read back as %q, want %s", read.EntryID, entry.ID)
	}

	under, err := s.ListArtifactsFor(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(under) != 2 || under[0].ID != first.ID || under[1].ID != second.ID {
		t.Fatalf("under %s: %+v", entry.ID, artifactIDs(under))
	}
	all, err := s.ListArtifacts(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 3 {
		t.Fatalf("the span has %+v", artifactIDs(all))
	}

	source, err := s.AddArtifact(ArtifactInput{Kind: KindSource,
		Title: "The claims sheet", Body: "what the insurer sent"})
	if err != nil {
		t.Fatal(err)
	}
	if source.EntryID != "" {
		t.Fatalf("a library source carries %q", source.EntryID)
	}
	sources, err := s.ListSources()
	if err != nil {
		t.Fatal(err)
	}
	if len(sources) != 1 || sources[0].ID != source.ID {
		t.Fatalf("the library is %+v", artifactIDs(sources))
	}

	other, err := s.OpenEntry(EntryInput{Title: "The flights are booked", TaskID: span.ID})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{other.ID, "", "   ", "entry-01JBNOTHING"} {
		found, err := s.ListArtifactsFor(id)
		if err != nil {
			t.Fatal(err)
		}
		if len(found) != 0 {
			t.Errorf("ListArtifactsFor(%q) gave %+v", id, artifactIDs(found))
		}
	}

	if _, err := s.CloseEntry(entry.ID, EntryCompleted, "all four booked"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetArtifactMeta(first.ID, map[string]any{"read": true}); err != nil {
		t.Fatal(err)
	}
	settled, err := s.ListArtifactsFor(entry.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(settled) != 2 {
		t.Fatalf("after the settle: %+v", artifactIDs(settled))
	}
}

func artifactIDs(artifacts []Artifact) []string {
	out := []string{}
	for _, a := range artifacts {
		out = append(out, a.ID)
	}
	return out
}
