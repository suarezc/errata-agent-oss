package store

import (
	"fmt"
	"testing"
	"time"
)

// aged is n word hits in rank order, every one written mid-year, with the hit
// at oldest written first of all and the hit at newest written last.
func aged(n, oldest, newest int) []RecordHit {
	mid := time.Date(2026, 6, 1, 0, 0, 0, 0, time.UTC)
	out := make([]RecordHit, n)
	for i := range out {
		at := mid.Add(time.Duration(i) * time.Second)
		switch i {
		case oldest:
			at = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
		case newest:
			at = time.Date(2026, 12, 31, 0, 0, 0, 0, time.UTC)
		}
		out[i] = RecordHit{ID: fmt.Sprintf("row-%03d", i), hit: fmt.Sprintf("row-%03d", i),
			Title: fmt.Sprintf("Row %03d", i), Body: fmt.Sprintf("passage %03d", i), At: Stamp(at)}
	}
	return out
}

func meaningOf(hits []RecordHit) []Located {
	out := make([]Located, 0, len(hits))
	for _, hit := range hits {
		out = append(out, Located{ID: hit.ID, Hit: hit.hit, N: 1, At: hit.At})
	}
	return out
}

func TestTheNewestHitNeverPassesTheOldestFirstOnTheWords(t *testing.T) {
	s := openTestStore(t)
	for newest := 1; newest < RecordCandidates; newest++ {
		byWords := aged(RecordCandidates, 0, newest)
		out, err := s.fuse(byWords, nil, RecencyWeight)
		if err != nil {
			t.Fatal(err)
		}
		if out[0].hit != byWords[0].hit {
			t.Fatalf("the newest hit, place %d on the words, ranks %s above the oldest first",
				newest+1, out[0].hit)
		}
	}
}

func TestTheNewestHitNeverPassesTheOldestFirstOnBothLists(t *testing.T) {
	s := openTestStore(t)
	for newest := 1; newest < fusionDepth; newest++ {
		byWords := aged(RecordCandidates, 0, newest)
		out, err := s.fuse(byWords, meaningOf(byWords[:fusionDepth]), RecencyWeight)
		if err != nil {
			t.Fatal(err)
		}
		if out[0].hit != byWords[0].hit {
			t.Fatalf("the newest hit, place %d on both lists, ranks %s above the oldest first",
				newest+1, out[0].hit)
		}
	}
}

func TestRecencyPutsTheNewerOfTwoHitsThatMatchAboutAsWellFirst(t *testing.T) {
	s := openTestStore(t)
	// older is third on the words and seventh by meaning; newer is first and tenth.
	const older, newer = 2, 0
	byWords := aged(RecordCandidates, older, newer)
	meaning := append([]RecordHit{}, byWords[20:40]...)
	meaning[6], meaning[9] = byWords[older], byWords[newer]
	position := func(out []RecordHit, key string) int {
		for i, hit := range out {
			if hit.hit == key {
				return i
			}
		}
		return -1
	}
	plain, err := s.fuse(byWords, meaningOf(meaning), 0)
	if err != nil {
		t.Fatal(err)
	}
	if position(plain, byWords[older].hit) > position(plain, byWords[newer].hit) {
		t.Fatalf("by match alone the newer hit already leads: %v", plain[:4])
	}
	weighed, err := s.fuse(byWords, meaningOf(meaning), RecencyWeight)
	if err != nil {
		t.Fatal(err)
	}
	if position(weighed, byWords[newer].hit) > position(weighed, byWords[older].hit) {
		t.Errorf("with recency the older of two hits that match about as well still leads")
	}
}
