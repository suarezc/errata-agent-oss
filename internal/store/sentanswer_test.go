package store

import (
	"sort"
	"testing"
)

func indexedHits(t *testing.T, s *Store) []string {
	t.Helper()
	rows, err := s.q.Query("SELECT hit FROM record_pieces WHERE body = '' ORDER BY hit")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var hit string
		if err := rows.Scan(&hit); err != nil {
			t.Fatal(err)
		}
		out = append(out, hit)
	}
	return out
}

func holds(hits []string, want string) bool {
	i := sort.SearchStrings(hits, want)
	return i < len(hits) && hits[i] == want
}

// answer writes an answer the way tell does, then the event that says how it went.
func answer(t *testing.T, s *Store, task, text, eventType string, payload map[string]any,
	undelivered bool) Artifact {
	t.Helper()
	a, err := s.AddArtifact(ArtifactInput{TaskID: task, Kind: KindAnswer, Title: text, Body: text,
		Meta: map[string]any{MetaTold: true}})
	if err != nil {
		t.Fatal(err)
	}
	if undelivered {
		if err := s.SetArtifactMeta(a.ID, map[string]any{MetaUndelivered: true}); err != nil {
			t.Fatal(err)
		}
	}
	if eventType != "" {
		payload["artifact"] = a.ID
		if err := s.Append(eventType, EventIDs{TaskID: task, ArtifactID: a.ID}, payload); err != nil {
			t.Fatal(err)
		}
	}
	return a
}

func TestASentAnswerIsIndexedOnceAsTheMessageTheOwnerSaw(t *testing.T) {
	s := openTestStore(t)
	task, err := s.CreateTask("the ferry", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	sent := func(status string) map[string]any {
		return map[string]any{"channels": []map[string]any{{"channel": "imessage", "status": status}}}
	}
	told := answer(t, s, task.ID, "The ferry leaves at nine.", AnswerEvents.Told, sent(DeliverySent), false)
	if err := s.Append(MessageEvents.Outbound, EventIDs{TaskID: task.ID},
		map[string]any{"channels": []string{"imessage"}, "taskId": task.ID,
			"text": "The ferry leaves at nine."}); err != nil {
		t.Fatal(err)
	}
	older := answer(t, s, task.ID, "The ferry is cash only.", AnswerEvents.Told, map[string]any{}, false)
	said := answer(t, s, task.ID, "The ferry has a cafe.", AnswerEvents.Said,
		map[string]any{"sent": true}, false)
	refused := answer(t, s, task.ID, "The ferry takes bikes.", AnswerEvents.Told,
		sent("refused"), true)
	failed := answer(t, s, task.ID, "The ferry runs hourly.", AnswerEvents.Said,
		map[string]any{"sent": true}, false)
	if err := s.SetArtifactMeta(failed.ID, map[string]any{MetaUndelivered: true}); err != nil {
		t.Fatal(err)
	}
	unsent := answer(t, s, task.ID, "The ferry is late.", "", nil, false)

	live := indexedHits(t, s)
	for _, gone := range []Artifact{told, older, said} {
		if holds(live, gone.ID) {
			t.Errorf("the sent answer %q is indexed beside its message", gone.Body)
		}
	}
	for _, kept := range []Artifact{refused, failed, unsent} {
		if !holds(live, kept.ID) {
			t.Errorf("the answer %q, which no message holds, is not indexed", kept.Body)
		}
	}
	if _, err := s.RebuildIndex(); err != nil {
		t.Fatal(err)
	}
	rebuilt := indexedHits(t, s)
	if len(rebuilt) != len(live) {
		t.Fatalf("the live index holds %v and the rebuilt one %v", live, rebuilt)
	}
	for i := range live {
		if live[i] != rebuilt[i] {
			t.Fatalf("the live index holds %v and the rebuilt one %v", live, rebuilt)
		}
	}
}
