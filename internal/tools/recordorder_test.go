package tools

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

// conversation writes count messages a minute apart, the owner's first, each of
// the agent's sent as tell sends it, and answers what each one says in order.
func conversation(t *testing.T, count int) (*store.Store, []string) {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	wall := store.Now
	t.Cleanup(func() { store.Now = wall })
	task, err := db.CreateTask("the ferry", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 14, 0, 19, 0, 0, time.UTC)
	said := []string{}
	for i := 0; i < count; i++ {
		at := start.Add(time.Duration(i) * time.Minute)
		store.Now = func() time.Time { return at }
		kind, text := notify.EventOutbound, fmt.Sprintf("Reply %02d about the ferry.", i)
		if i%2 == 0 {
			kind, text = notify.EventInbound, fmt.Sprintf("Question %02d about the ferry.", i)
		}
		if i == 0 {
			text = "Hello!"
		}
		if i == 7 {
			text = "Reply 07: the vault holds the ferry login."
		}
		var told store.Artifact
		if kind == notify.EventOutbound {
			if told, err = db.AddArtifact(store.ArtifactInput{TaskID: task.ID, Kind: store.KindAnswer,
				Title: text, Body: text}); err != nil {
				t.Fatal(err)
			}
		}
		if err := db.Append(kind, store.EventIDs{TaskID: task.ID},
			map[string]any{"sid": fmt.Sprintf("SM%d", i), "taskId": task.ID, "text": text,
				"channels": []string{"imessage"}}); err != nil {
			t.Fatal(err)
		}
		if kind == notify.EventOutbound {
			if err := db.Append(store.AnswerEvents.Told, store.EventIDs{TaskID: task.ID,
				ArtifactID: told.ID}, map[string]any{"artifact": told.ID, "channels": []map[string]any{
				{"channel": "imessage", "status": store.DeliverySent}}}); err != nil {
				t.Fatal(err)
			}
		}
		said = append(said, text)
	}
	return db, said
}

func ordered(t *testing.T, db *store.Store, in schema.SearchRecordArgs) schema.SearchRecordResult {
	t.Helper()
	return found(t, SearchTheRecord(context.Background(), db, in))
}

func TestSearchRecordReadsTheConversationOldestFirst(t *testing.T) {
	db, said := conversation(t, 25)
	first := ordered(t, db, schema.SearchRecordArgs{Scope: schema.ScopeConversation,
		Order: store.OrderOldest})
	if first.Status != schema.StatusCut || first.Found != 25 || first.Shown != RecordHits {
		t.Fatalf("the first page = %+v", first)
	}
	if first.Hits[0].Passage != "Hello!" || first.Hits[0].Kind != store.RecordFromOwner {
		t.Errorf("the first hit is not the first message: %+v", first.Hits[0])
	}
	got := []string{}
	for page := 1; page <= 3; page++ {
		answer := ordered(t, db, schema.SearchRecordArgs{Scope: schema.ScopeConversation,
			Order: store.OrderOldest, Page: page})
		for _, hit := range answer.Hits {
			got = append(got, hit.Passage)
		}
		if page == 3 && (answer.Status != schema.StatusOK || answer.Shown != 5) {
			t.Errorf("the last page = %+v", answer)
		}
	}
	if strings.Join(got, "\n") != strings.Join(said, "\n") {
		t.Errorf("three pages oldest first read\n%s\nand the conversation is\n%s",
			strings.Join(got, "\n"), strings.Join(said, "\n"))
	}
}

func TestAConversationPageInTimeOrderShowsTenDistinctTurns(t *testing.T) {
	db, said := conversation(t, 25)
	page := ordered(t, db, schema.SearchRecordArgs{Scope: schema.ScopeConversation,
		Order: store.OrderOldest})
	if len(page.Hits) != RecordHits {
		t.Fatalf("the page holds %d hits", len(page.Hits))
	}
	for i, hit := range page.Hits {
		want := store.RecordFromAgent
		if i%2 == 0 {
			want = store.RecordFromOwner
		}
		if hit.Passage != said[i] || hit.Kind != want {
			t.Errorf("turn %d is %s %q, and the conversation says %s %q",
				i+1, hit.Kind, hit.Passage, want, said[i])
		}
	}
}

func TestSearchRecordReadsTheConversationNewestFirst(t *testing.T) {
	db, said := conversation(t, 25)
	answer := ordered(t, db, schema.SearchRecordArgs{Order: store.OrderNewest})
	if answer.Hits[0].Passage != said[len(said)-1] {
		t.Errorf("the first hit newest first is %+v, and the last message is %q",
			answer.Hits[0], said[len(said)-1])
	}
	window := ordered(t, db, schema.SearchRecordArgs{Order: store.OrderNewest,
		Since: "2026-10-14T00:21:00Z", Until: "2026-10-14T00:23:00Z"})
	if window.Found != 3 || window.Hits[0].Passage != said[4] || window.Hits[2].Passage != said[2] {
		t.Errorf("since and until keep %+v", window)
	}
}

func TestSearchRecordInTimeOrderKeepsTheHitsThatHoldAWord(t *testing.T) {
	db, said := conversation(t, 25)
	answer := ordered(t, db, schema.SearchRecordArgs{Query: "vault",
		Order: store.OrderOldest})
	if answer.Found != 1 || answer.Hits[0].Passage != said[7] {
		t.Errorf("vault oldest first = %+v", answer)
	}
	ferry := ordered(t, db, schema.SearchRecordArgs{Query: "ferry", Order: store.OrderOldest})
	if ferry.Found != 24 || ferry.Hits[0].Passage != said[1] {
		t.Errorf("ferry oldest first = %+v", ferry)
	}
}

func TestSearchRecordRefusesAnOrderOrPageItCannotRead(t *testing.T) {
	db, _ := conversation(t, 3)
	for _, in := range []schema.SearchRecordArgs{
		{},
		{Order: "sideways"},
		{Order: store.OrderOldest, Page: -1},
	} {
		if answer := ordered(t, db, in); answer.Status != schema.StatusRefused {
			t.Errorf("%+v answered %+v", in, answer)
		}
	}
}

func TestSearchRecordPagesTheBestMatches(t *testing.T) {
	db, _ := conversation(t, 25)
	seen := map[string]bool{}
	for page := 1; page <= 3; page++ {
		answer := ordered(t, db, schema.SearchRecordArgs{Query: "ferry", Page: page})
		for _, hit := range answer.Hits {
			if seen[hit.ID] {
				t.Errorf("page %d repeats %s", page, hit.ID)
			}
			seen[hit.ID] = true
		}
	}
	if len(seen) != 24 {
		t.Errorf("three pages of ferry hold %d hits and 24 match", len(seen))
	}
}
