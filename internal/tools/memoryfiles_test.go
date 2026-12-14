package tools

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/store"
)

func TestMemoryFilesAreHandedBestFirstAndCutFromTheBottomAtTheCap(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, in := range []store.StandingInput{
		{Title: "Kyoto ryokan stay", Notes: "Kyoto ryokan: Yanagiya, Kyoto, private bath. Kyoto."},
		{Title: "Kyoto temples", Notes: "Kyoto temples to see: " + strings.Repeat("Kinkaku-ji. ", 40)},
		{Title: "Denver lap lanes", Notes: "Waterworks Aquatics opens at 8 AM."},
	} {
		if _, err := db.CreateStandingDocument(in); err != nil {
			t.Fatal(err)
		}
	}

	files, left := MemoryFiles(context.Background(), db, "a Kyoto ryokan with a private bath",
		MemoryFilesHanded, MemoryCharsHanded)
	if len(files) != 2 || files[0].Title != "Kyoto ryokan stay" || left != 0 {
		t.Fatalf("files = %+v, left %d", files, left)
	}
	if files[0].Updated == "" || !strings.Contains(files[0].Text, "private bath") {
		t.Errorf("the first file came without its date or its text: %+v", files[0])
	}

	files, left = MemoryFiles(context.Background(), db, "a Kyoto ryokan with a private bath",
		MemoryFilesHanded, len(files[0].Text)+10)
	if len(files) != 1 || files[0].Title != "Kyoto ryokan stay" || left != 1 {
		t.Errorf("at the cap, files = %+v, left %d; want the best one and one left out", files, left)
	}

	if files, _ := MemoryFiles(context.Background(), db, "", MemoryFilesHanded,
		MemoryCharsHanded); len(files) != 0 {
		t.Errorf("an empty query was handed %d files", len(files))
	}
}
