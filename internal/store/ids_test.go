package store

import (
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

func readTime(t *testing.T, id string) time.Time {
	t.Helper()
	dash := strings.Index(id, "-")
	if dash < 0 || len(id[dash+1:]) != 26 {
		t.Fatalf("%q is not a word and a ULID", id)
	}
	var ms int64
	for _, c := range id[dash+1 : dash+11] {
		at := strings.IndexRune(crockford, c)
		if at < 0 {
			t.Fatalf("%q is not Crockford base32", id)
		}
		ms = ms<<5 | int64(at)
	}
	return time.UnixMilli(ms).UTC()
}

func TestAnIDIsItsKindWordAndAULID(t *testing.T) {
	s := openTestStore(t)
	task, err := s.CreateTask("write the memo", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := s.AddArtifact(ArtifactInput{
		TaskID: task.ID, Kind: KindSource, Title: "Q2", Body: "x"})
	if err != nil {
		t.Fatal(err)
	}
	step, err := s.AddStep(StepInput{
		TaskID: task.ID, Kind: KindWorker, Title: "read", Brief: "b"})
	if err != nil {
		t.Fatal(err)
	}
	entry, err := s.OpenEntry(EntryInput{Title: "tell them when it lands"})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ kind, id string }{
		{"task", task.ID}, {"artifact", artifact.ID},
		{"step", step.ID}, {"entry", entry.ID},
	} {
		if !strings.HasPrefix(c.id, c.kind+"-") || len(c.id) != len(c.kind)+27 {
			t.Errorf("%s id = %q", c.kind, c.id)
		}
	}
}

func TestTheTimeBitsAreThePinnedClock(t *testing.T) {
	pinned := time.Date(2026, 9, 18, 14, 30, 0, 0, time.UTC)
	was := Now
	Now = func() time.Time { return pinned }
	t.Cleanup(func() { Now = was })

	s := openTestStore(t)
	task, err := s.CreateTask("write the memo", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if at := readTime(t, task.ID); !at.Equal(pinned) {
		t.Errorf("the id says %s and the clock says %s", at, pinned)
	}
	if task.CreatedAt != Stamp(pinned) {
		t.Errorf("stamped %s off the same clock", task.CreatedAt)
	}
}

func TestIdsRiseInsideOneMillisecond(t *testing.T) {
	was := Now
	Now = func() time.Time { return time.Date(2026, 9, 18, 14, 30, 0, 0, time.UTC) }
	t.Cleanup(func() { Now = was })

	s := openTestStore(t)
	ids := make([]string, 0, 8)
	for range 8 {
		entry, err := s.OpenEntry(EntryInput{Title: "one"})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, entry.ID)
	}
	for i := 1; i < len(ids); i++ {
		if ids[i] <= ids[i-1] {
			t.Fatalf("%s does not sort after %s", ids[i], ids[i-1])
		}
	}
}

func TestEveryMintIsUniqueUnderConcurrency(t *testing.T) {
	s := openTestStore(t)
	var wg sync.WaitGroup
	seen, mu := map[string]bool{}, sync.Mutex{}
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 25 {
				id, err := s.nextID(seqNote)
				if err != nil {
					t.Error(err)
					return
				}
				mu.Lock()
				if seen[id] {
					t.Errorf("%s was minted twice", id)
				}
				seen[id] = true
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if len(seen) != 200 {
		t.Errorf("%d ids, want 200", len(seen))
	}
}

func TestIDPatternTakesBothGenerations(t *testing.T) {
	entry := regexp.MustCompile(`^` + IDPattern("entry") + `$`)
	for _, id := range []string{"b1", "b204", "entry-01M2TES6J0QK7X3N5R9T4V6W1Y"} {
		if !entry.MatchString(id) {
			t.Errorf("%q is a ledger id", id)
		}
	}
	for _, id := range []string{"t15", "task-01M2TES6J0QK7X3N5R9T4V6W1Y", "b", "entry-01M2"} {
		if entry.MatchString(id) {
			t.Errorf("%q is not a ledger id", id)
		}
	}
}
