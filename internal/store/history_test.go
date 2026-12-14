package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheDatabaseRefusesToUpdateOrDeleteAnEvent(t *testing.T) {
	s := openTestStore(t)
	id, err := s.AppendID("owner.updated", EventIDs{}, map[string]any{"fields": []string{"name"}})
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"UPDATE events SET type = 'owner.rewritten' WHERE id = ?",
		"UPDATE events SET observation_id = 7 WHERE id = ?",
		"DELETE FROM events WHERE id = ?",
	} {
		_, err := s.q.Exec(statement, id)
		if err == nil || !strings.Contains(err.Error(), "append-only") {
			t.Errorf("%s: err = %v, want the append-only abort", statement, err)
		}
	}
	event, err := s.EventAt(id)
	if err != nil {
		t.Fatal(err)
	}
	if event.Type != "owner.updated" {
		t.Errorf("the event reads %q after the refused writes", event.Type)
	}
}

func TestAMessageAndItsEventAreWrittenTogetherAndLinked(t *testing.T) {
	s := openTestStore(t)
	id, err := s.AppendMessage(MessageEvents.Inbound, EventIDs{TaskID: "task-1"},
		map[string]any{"text": "book the table"},
		MessageInput{Channel: "imessage", Author: AuthorOwner, Body: "book the table",
			TaskID: "task-1"})
	if err != nil {
		t.Fatal(err)
	}
	var observation int64
	if err := s.q.QueryRow("SELECT observation_id FROM events WHERE id = ?", id).
		Scan(&observation); err != nil {
		t.Fatal(err)
	}
	messages, err := s.Messages("task-1", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(messages) != 1 || messages[0].ObservationID != observation {
		t.Fatalf("messages = %+v, event links %d", messages, observation)
	}
}

func TestAMessageWhoseEventFailsLeavesNoRow(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.q.Exec(`CREATE TRIGGER refuse_messages BEFORE INSERT ON events
		WHEN NEW.type = 'channel.outbound' BEGIN SELECT RAISE(ABORT, 'refused'); END`); err != nil {
		t.Fatal(err)
	}
	_, err := s.AppendMessage(MessageEvents.Outbound, EventIDs{},
		map[string]any{"text": "it is booked"},
		MessageInput{Author: AuthorAgent, Body: "it is booked"})
	if err == nil {
		t.Fatal("the write succeeded with its event refused")
	}
	n, err := s.MessageCount()
	if err != nil {
		t.Fatal(err)
	}
	if n != 0 {
		t.Errorf("%d message rows stand without their event", n)
	}
	var observations int
	if err := s.q.QueryRow("SELECT COUNT(*) FROM observations").Scan(&observations); err != nil {
		t.Fatal(err)
	}
	if observations != 0 {
		t.Errorf("%d observations stand without their event", observations)
	}
}

func TestAMessageWithNothingInItStillRecordsItsEventUnlinked(t *testing.T) {
	s := openTestStore(t)
	id, err := s.AppendMessage(MessageEvents.Inbound, EventIDs{}, map[string]any{"text": ""},
		MessageInput{Author: AuthorOwner, Body: "  "})
	if err != nil {
		t.Fatal(err)
	}
	var observation *int64
	if err := s.q.QueryRow("SELECT observation_id FROM events WHERE id = ?", id).
		Scan(&observation); err != nil {
		t.Fatal(err)
	}
	if observation != nil {
		t.Errorf("the event links observation %d", *observation)
	}
}

func legacyRecord(t *testing.T) (*Store, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"DROP TRIGGER events_never_updated",
		"DROP TRIGGER events_never_deleted",
		"DROP VIEW timeline",
		"DROP INDEX events_observation",
		"ALTER TABLE events DROP COLUMN observation_id",
		"DELETE FROM settings WHERE key = '" + HistoryJoined + "'",
	} {
		if _, err := s.q.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	return s, dir
}

func legacyMessage(t *testing.T, s *Store, author, body, at, origin string) int64 {
	t.Helper()
	written, err := s.insertMessage(MessageInput{Author: author, Body: body, At: at,
		Origin: origin})
	if err != nil {
		t.Fatal(err)
	}
	return written.ObservationID
}

func legacyEvent(t *testing.T, s *Store, eventType, body, at string) int64 {
	t.Helper()
	result, err := s.q.Exec(`INSERT INTO events (type, payload, at) VALUES (?, ?, ?)`,
		eventType, jsonText(map[string]any{"text": body}), at)
	if err != nil {
		t.Fatal(err)
	}
	id, err := result.LastInsertId()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func linksOf(t *testing.T, s *Store) (map[int64]int64, int) {
	t.Helper()
	rows, err := s.q.Query("SELECT id, observation_id FROM events ORDER BY id")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	linked := map[int64]int64{}
	unlinked := 0
	for rows.Next() {
		var id int64
		var observation *int64
		if err := rows.Scan(&id, &observation); err != nil {
			t.Fatal(err)
		}
		if observation == nil {
			unlinked++
			continue
		}
		linked[id] = *observation
	}
	return linked, unlinked
}

func sameLinks(got, want map[int64]int64) bool {
	if len(got) != len(want) {
		return false
	}
	for id, observation := range want {
		if got[id] != observation {
			return false
		}
	}
	return true
}

func TestTheMigrationLinksOnlyUniqueMessagesInsideTheWindowAndIsIdempotent(t *testing.T) {
	s, dir := legacyRecord(t)
	in, out := MessageEvents.Inbound, MessageEvents.Outbound
	want := map[int64]int64{}
	exact := legacyMessage(t, s, AuthorOwner, "dinner at eight", "2026-09-20T10:00:00.000Z",
		OriginLive)
	want[legacyEvent(t, s, in, "dinner at eight", "2026-09-20T10:00:00.000Z")] = exact
	near := legacyMessage(t, s, AuthorAgent, "booked", "2026-09-20T10:01:00.000Z", OriginLive)
	want[legacyEvent(t, s, out, "booked", "2026-09-20T10:01:00.400Z")] = near
	edge := legacyMessage(t, s, AuthorOwner, "thanks", "2026-09-20T10:02:01.000Z", OriginLive)
	want[legacyEvent(t, s, in, "thanks", "2026-09-20T10:02:00.000Z")] = edge

	legacyMessage(t, s, AuthorOwner, "too late", "2026-09-20T10:03:00.000Z", OriginLive)
	legacyEvent(t, s, in, "too late", "2026-09-20T10:03:01.500Z")
	legacyMessage(t, s, AuthorOwner, "a longer message", "2026-09-20T10:04:00.000Z", OriginLive)
	legacyEvent(t, s, in, "a longer mess…", "2026-09-20T10:04:00.000Z")
	legacyMessage(t, s, AuthorOwner, "later", "2026-09-20T10:05:00.000Z", OriginBackfill)
	legacyEvent(t, s, in, "later", "2026-09-20T10:05:00.000Z")
	legacyMessage(t, s, AuthorOwner, "yes", "2026-09-20T10:06:00.000Z", OriginLive)
	legacyMessage(t, s, AuthorOwner, "yes", "2026-09-20T10:06:00.300Z", OriginLive)
	legacyEvent(t, s, in, "yes", "2026-09-20T10:06:00.100Z")
	legacyEvent(t, s, in, "yes", "2026-09-20T10:06:00.350Z")
	legacyMessage(t, s, AuthorAgent, "on it", "2026-09-20T10:07:00.000Z", OriginLive)
	legacyEvent(t, s, out, "on it", "2026-09-20T10:07:00.200Z")
	legacyEvent(t, s, out, "on it", "2026-09-20T10:07:00.600Z")
	legacyMessage(t, s, AuthorOwner, "ok", "2026-09-20T10:08:00.000Z", OriginLive)
	legacyMessage(t, s, AuthorOwner, "ok", "2026-09-20T10:08:00.700Z", OriginLive)
	legacyEvent(t, s, in, "ok", "2026-09-20T10:08:00.300Z")
	legacyMessage(t, s, AuthorAgent, "wrong way", "2026-09-20T10:09:00.000Z", OriginLive)
	legacyEvent(t, s, in, "wrong way", "2026-09-20T10:09:00.000Z")
	if _, err := s.q.Exec(`INSERT INTO events (type, payload, at) VALUES (?, ?, ?)`,
		"owner.updated", "{}", "2026-09-20T10:10:00.000Z"); err != nil {
		t.Fatal(err)
	}
	s.Close()

	for open := 0; open < 2; open++ {
		reopened, err := OpenFile(filepath.Join(dir, DBFile))
		if err != nil {
			t.Fatalf("open %d: %v", open+1, err)
		}
		linked, unlinked := linksOf(t, reopened)
		if !sameLinks(linked, want) {
			t.Errorf("open %d linked %v, want %v", open+1, linked, want)
		}
		if unlinked != 10 {
			t.Errorf("open %d left %d events unlinked, want 10", open+1, unlinked)
		}
		held, err := reopened.historyGuarded()
		if err != nil || !held {
			t.Errorf("open %d: triggers held = %v, %v", open+1, held, err)
		}
		reopened.Close()
	}
}

func TestARecordJoinedByTheExactRuleGainsTheWindowLinksAndKeepsItsOwn(t *testing.T) {
	s, dir := legacyRecord(t)
	exact := legacyMessage(t, s, AuthorOwner, "dinner at eight", "2026-09-20T10:00:00.000Z",
		OriginLive)
	first := legacyEvent(t, s, MessageEvents.Inbound, "dinner at eight",
		"2026-09-20T10:00:00.000Z")
	near := legacyMessage(t, s, AuthorAgent, "booked", "2026-09-20T10:01:00.000Z", OriginLive)
	second := legacyEvent(t, s, MessageEvents.Outbound, "booked", "2026-09-20T10:01:00.400Z")
	for _, statement := range []string{
		"ALTER TABLE events ADD COLUMN observation_id INTEGER",
		"UPDATE events SET observation_id = " + fmt.Sprint(exact) + " WHERE id = " +
			fmt.Sprint(first),
		historyTriggerSQL,
	} {
		if _, err := s.q.Exec(statement); err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
	}
	s.Close()

	reopened, err := OpenFile(filepath.Join(dir, DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	linked, unlinked := linksOf(t, reopened)
	if want := map[int64]int64{first: exact, second: near}; !sameLinks(linked, want) {
		t.Errorf("linked %v, want %v", linked, want)
	}
	if unlinked != 0 {
		t.Errorf("%d events left unlinked, want 0", unlinked)
	}
	held, err := reopened.historyGuarded()
	if err != nil || !held {
		t.Errorf("triggers held = %v, %v", held, err)
	}
	if _, err := reopened.q.Exec("UPDATE events SET observation_id = NULL WHERE id = ?",
		first); err == nil || !strings.Contains(err.Error(), "append-only") {
		t.Errorf("an UPDATE after the join: err = %v, want the append-only abort", err)
	}
}

func TestTheTimelineOrdersTheThreeLayersAndLeavesMessageEventsOut(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.insertMessage(MessageInput{Author: AuthorOwner, Body: "find a flight",
		At: "2026-09-20T09:00:00.000Z", TaskID: "task-1", Origin: OriginLive}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.Exec(`INSERT INTO events (type, payload, at, task_id) VALUES
		('channel.inbound', '{"text":"find a flight"}', '2026-09-20T09:00:00.000Z', 'task-1'),
		('task.created', '{"goal":"find a flight"}', '2026-09-20T09:00:01.000Z', 'task-1')`); err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.Exec(`INSERT INTO transcript_lines (log, n, task_id, at, kind, tool, text)
		VALUES ('tasks/task-1.jsonl', 1, 'task-1', '2026-09-20T09:00:02.000Z', 'tool',
		        'search_web', 'flights')`); err != nil {
		t.Fatal(err)
	}
	rows, err := s.q.Query("SELECT at, layer, kind, task_id, summary FROM timeline")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	got := []string{}
	for rows.Next() {
		var at, layer, kind, task, summary string
		if err := rows.Scan(&at, &layer, &kind, &task, &summary); err != nil {
			t.Fatal(err)
		}
		got = append(got, strings.Join([]string{layer, kind, task, summary}, "|"))
	}
	want := []string{
		"observation|message|task-1|owner: find a flight",
		`event|task.created|task-1|{"goal":"find a flight"}`,
		"transcript|tool|task-1|search_web: flights",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("timeline:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAStandingWriteRolledBackPutsItsFileBack(t *testing.T) {
	s := openTestStore(t)
	document, err := s.CreateStandingDocument(StandingInput{Title: "Trip", Notes: "first"})
	if err != nil {
		t.Fatal(err)
	}
	path := s.StandingPath(document.ID)
	if path == "" {
		t.Skip("this store keeps no memory tree")
	}
	before := readTreeFile(t, s, path)
	notes := "second"
	err = s.Tx(func(tx *Store) error {
		if _, _, err := tx.UpdateStandingDocument(document.ID,
			StandingUpdate{Notes: &notes}); err != nil {
			return err
		}
		return errRolledBack
	})
	if err != errRolledBack {
		t.Fatalf("err = %v", err)
	}
	if after := readTreeFile(t, s, path); after != before {
		t.Errorf("the file reads\n%s\nafter the rollback, want\n%s", after, before)
	}
	row, err := s.GetStandingDocument(document.ID)
	if err != nil {
		t.Fatal(err)
	}
	if row.Notes != "first" {
		t.Errorf("the row reads %q after the rollback", row.Notes)
	}
}

var errRolledBack = errors.New("rolled back on purpose")

func readTreeFile(t *testing.T, s *Store, path string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.memoryRoot(), filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}
