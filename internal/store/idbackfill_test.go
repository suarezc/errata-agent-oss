package store

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	oldStepProse   = "Read t15 back and see what s241 found."
	oldLedgerProse = "Promised on t15: tell them when b2 clears."
	oldLineProse   = "the worker said t15 was already closed"
	oldBodyProse   = "The quote was on a30, not on a33."
	oldSaid        = "what happened with t15 yesterday?"
)

func anOldRecord(t *testing.T) (*Store, string, string) {
	t.Helper()
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	payload, err := json.Marshal(map[string]any{
		"taskId": "t15", "stepId": "s242", "artifact": "a33", "proposal": "p7",
		"entry": "b1", "evidence": []string{"a30", "a33"},
		"image": map[string]any{
			"id": "b1", "anchor": "t15", "blockedBy": []string{"b2"},
			"description": oldLedgerProse,
		},
		"text": oldSaid, "chars": 1000000,
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, statement := range []struct {
		sql  string
		args []any
	}{
		{`INSERT INTO environments (id, name, brief, summary, summary_version, status,
		    created_at, updated_at) VALUES ('e1', 'home', '', '', 0, 'active', ?, ?)`,
			[]any{"2026-08-01T10:00:00.000Z", "2026-08-01T10:00:00.000Z"}},
		{`INSERT INTO standing_documents (id, title, brief, notes, sources, version,
		    archived, created_at, updated_at)
		  VALUES ('d16', 'The flat', '', ?, '["a30"]', 2, 0, ?, ?)`,
			[]any{oldBodyProse, "2026-08-02T09:15:00.000Z", "2026-08-02T09:15:00.000Z"}},
		{`INSERT INTO tasks (id, environment_id, goal, constraints, status, created_at)
		  VALUES ('t14', NULL, 'the earlier one', '{}', 'closed', ?)`,
			[]any{"2026-08-03T08:00:00.000Z"}},
		{`INSERT INTO tasks (id, environment_id, goal, constraints, status,
		    after_task_id, created_at)
		  VALUES ('t15', 'e1', 'book the flight', '{}', 'closed', 't14', ?)`,
			[]any{"2026-08-04T11:22:33.000Z"}},
		{`INSERT INTO proposals (id, task_id, step_id, artifact_id, action_kind,
		    evidence, status, created_at)
		  VALUES ('p6', 't15', 's241', 'a30', 'browser.submit', '[]', 'declined', ?)`,
			[]any{"2026-08-04T12:00:00.000Z"}},
		{`INSERT INTO proposals (id, task_id, step_id, artifact_id, action_kind,
		    evidence, status, reidentifies, created_at)
		  VALUES ('p7', 't15', 's242', 'a33', 'browser.submit', '["a30","a33"]',
		          'accepted', 'p6', ?)`,
			[]any{"2026-08-04T12:30:00.000Z"}},
		{`INSERT INTO steps (id, task_id, kind, title, brief, inputs, depends,
		    proposal_id, log_path, meta, status, summary, created_at)
		  VALUES ('s241', 't15', 'worker', 'find it', ?, '[]', '[]', '', '', '{}',
		          'done', '', ?)`,
			[]any{oldStepProse, "2026-08-04T11:30:00.000Z"}},
		{`INSERT INTO steps (id, task_id, kind, title, brief, inputs, depends,
		    proposal_id, log_path, meta, status, summary, created_at)
		  VALUES ('s242', 't15', 'worker', 'book it', ?, '["d16"]', '["s241"]', 'p7',
		          'tasks/t15/steps/s242.jsonl', '{"proposal":"p7"}', 'done', ?, ?)`,
			[]any{oldStepProse, oldStepProse, "2026-08-04T11:45:00.000Z"}},
		{`INSERT INTO artifacts (id, task_id, step_id, kind, title, body, meta, created_at)
		  VALUES ('a30', 't15', 's241', 'source', 'the fare page', ?, '{}', ?)`,
			[]any{oldBodyProse, "2026-08-04T11:35:00.000Z"}},
		{`INSERT INTO artifacts (id, task_id, step_id, kind, title, body, meta, created_at)
		  VALUES ('a33', 't15', 's242', 'draft', 'the booking', ?,
		          '{"from":"a30","printedFrom":"a30"}', ?)`,
			[]any{oldBodyProse, "2026-08-04T11:50:00.000Z"}},
		{`INSERT INTO credentials (id, integration, label, secret, created_at)
		  VALUES ('c3', 'box', 'errata-box-1', x'00', ?)`,
			[]any{"2026-08-05T10:00:00.000Z"}},
		{`INSERT INTO accounts (id, host, username, secret, created_at)
		  VALUES ('c4', 'airline.example', 'owner', x'00', ?)`,
			[]any{"2026-08-05T10:01:00.000Z"}},
		{`INSERT INTO provider_keys (id, provider, label, secret, created_at)
		  VALUES ('c5', 'openai', 'the key', x'00', ?)`,
			[]any{"2026-08-05T10:02:00.000Z"}},
		{`INSERT INTO vault_items (id, kind, name, fields, created_at, updated_at)
		  VALUES ('v2', 'card', 'the blue one', '{}', ?, ?)`,
			[]any{"2026-08-05T11:00:00.000Z", "2026-08-05T11:00:00.000Z"}},
		{`INSERT INTO memories (id, body, source, environment_id, task_id, status, created_at)
		  VALUES ('m9', 'they fly out of the small airport', 'owner', 'e1', 't15',
		          'active', ?)`,
			[]any{"2026-08-06T07:00:00.000Z"}},
		{`INSERT INTO notes (id, host, task_type, outcome, body, by_who, task_id,
		    step_id, artifact_id, created_at, at)
		  VALUES ('n4', 'airline.example', 'booking', 'blocked', ?, 'worker', 't15',
		          's242', 'a33', ?, ?)`,
			[]any{oldBodyProse, "2026-08-06T08:00:00.000Z", "2026-08-06T08:00:00.000Z"}},
		{`INSERT INTO shares (id, artifact_id, key, created_at)
		  VALUES ('sh2', 'a33', 'abcdef', ?)`, []any{"2026-08-06T09:00:00.000Z"}},
		{`INSERT INTO ledger (id, title, description, status, carrier, blocked_by,
		    anchor, created_at, updated_at, closed_at, closed_how)
		  VALUES ('b2', 'clear the hold', '', 'pending', 'the loop', '[]', '', ?, ?, '', '')`,
			[]any{"2026-08-07T09:00:00.000Z", "2026-08-07T09:00:00.000Z"}},
		{`INSERT INTO ledger (id, title, description, status, carrier, blocked_by,
		    anchor, created_at, updated_at, closed_at, closed_how)
		  VALUES ('b1', 'tell them it is booked', ?, 'pending', 'the loop', '["b2"]',
		          't15', ?, ?, '', '')`,
			[]any{oldLedgerProse, "2026-08-07T09:30:00.000Z", "2026-08-07T09:30:00.000Z"}},
		{`INSERT INTO events (environment_id, standing_id, task_id, step_id,
		    artifact_id, type, payload, at)
		  VALUES ('e1', 'd16', 't15', 's242', 'a33', 'ledger.rewritten', ?, ?)`,
			[]any{string(payload), "2026-08-07T09:31:00.000Z"}},
		{`INSERT INTO boxes (vmid, name, nonce, state, address, task_id, step_id,
		    channel, born)
		  VALUES (101, 'errata-box-101-aa', 'aa', 'gone', '', 't15', 's242', '', ?)`,
			[]any{"2026-08-04T11:40:00.000Z"}},
		{`INSERT INTO outbox (id, envelope_id, task_id, kind, part, parts, body,
		    status, created_at)
		  VALUES ('o3', 'env-1', 't15', 'answer', 1, 1, 'it is booked', 'sent', ?)`,
			[]any{"2026-08-04T12:45:00.000Z"}},
		{`INSERT INTO transcript_lines (log, n, task_id, step_id, at, kind, role, tool, text)
		  VALUES ('tasks/t15/steps/s242.jsonl', 1, 't15', 's242', ?, 'model', 'assistant',
		          '', ?)`,
			[]any{"2026-08-04T11:46:00.000Z", oldLineProse}},
		{`INSERT INTO observations (kind, at) VALUES ('message', ?)`,
			[]any{"2026-08-04T11:20:00.000Z"}},
		{`INSERT INTO messages (observation_id, channel, author, body, pictures, at,
		    task_id, origin)
		  VALUES (1, 'whatsapp', 'owner', ?, 'a33 a30', ?, 't15', 'live')`,
			[]any{oldSaid, "2026-08-04T11:20:00.000Z"}},
	} {
		if _, err := s.q.Exec(statement.sql, statement.args...); err != nil {
			t.Fatalf("%s: %v", strings.SplitN(statement.sql, "(", 2)[0], err)
		}
	}

	log := filepath.Join(dir, "tasks", "t15", "steps", "s242.jsonl")
	if err := os.MkdirAll(filepath.Dir(log), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(log, []byte(`{"n":1,"kind":"model","text":"`+oldLineProse+`"}`+"\n"),
		0o600); err != nil {
		t.Fatal(err)
	}
	return s, dir, log
}

func rewritten(t *testing.T, s *Store, dir string) *Store {
	t.Helper()
	if err := s.SetSetting(IDBackfillDone, ""); err != nil {
		t.Fatal(err)
	}
	for _, trigger := range historyTriggers {
		if _, err := s.q.Exec("DROP TRIGGER " + trigger); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	again, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { again.Close() })
	return again
}

func one(t *testing.T, s *Store, query string, args ...any) string {
	t.Helper()
	var value string
	if err := s.q.QueryRow(query, args...).Scan(&value); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return value
}

func TestTheBackfillRewritesEveryIDAndEveryReferenceToOne(t *testing.T) {
	old, dir, _ := anOldRecord(t)
	s := rewritten(t, old, dir)

	task := one(t, s, "SELECT id FROM tasks WHERE goal = 'book the flight'")
	if want := oldToNewID("task", "t15", stampedAt("2026-08-04T11:22:33.000Z")); task != want {
		t.Fatalf("the task is %s, want %s", task, want)
	}

	t.Logf("tasks: t15 -> %s", task)

	counter := regexp.MustCompile(`^(d|e|t|s|a|p|c|m|v|n|sh|b)[0-9]+$`)
	for _, c := range idColumns {
		if c.table == "outbox" && c.column == "id" {
			continue
		}
		rows, err := s.q.Query("SELECT " + c.column + " FROM " + c.table)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var held *string
			if err := rows.Scan(&held); err != nil {
				rows.Close()
				t.Fatal(err)
			}
			if held != nil && counter.MatchString(*held) {
				rows.Close()
				t.Fatalf("%s.%s still holds %q", c.table, c.column, *held)
			}
		}
		rows.Close()
	}

	step := one(t, s, "SELECT id FROM steps WHERE title = 'book it'")
	if got := one(t, s, "SELECT task_id FROM steps WHERE id = ?", step); got != task {
		t.Errorf("the step's task is %s, want %s", got, task)
	}
	before := one(t, s, "SELECT id FROM steps WHERE title = 'find it'")
	if got := one(t, s, "SELECT depends FROM steps WHERE id = ?", step); got != `["`+before+`"]` {
		t.Errorf("depends = %s, want the new id of s241", got)
	}
	document := one(t, s, "SELECT id FROM standing_documents")
	if got := one(t, s, "SELECT inputs FROM steps WHERE id = ?", step); got != `["`+document+`"]` {
		t.Errorf("inputs = %s, want the new id of d16", got)
	}
	proposal := one(t, s, "SELECT id FROM proposals WHERE status = 'accepted'")
	if got := one(t, s, "SELECT proposal_id FROM steps WHERE id = ?", step); got != proposal {
		t.Errorf("the step's proposal is %s, want %s", got, proposal)
	}
	declined := one(t, s, "SELECT id FROM proposals WHERE status = 'declined'")
	if got := one(t, s, "SELECT reidentifies FROM proposals WHERE id = ?", proposal); got != declined {
		t.Errorf("reidentifies = %s, want %s", got, declined)
	}
	fare := one(t, s, "SELECT id FROM artifacts WHERE title = 'the fare page'")
	booking := one(t, s, "SELECT id FROM artifacts WHERE title = 'the booking'")
	if got := one(t, s, "SELECT evidence FROM proposals WHERE id = ?", proposal); got !=
		`["`+fare+`","`+booking+`"]` {
		t.Errorf("evidence = %s", got)
	}
	if got := one(t, s, "SELECT sources FROM standing_documents"); got != `["`+fare+`"]` {
		t.Errorf("the document's sources are %s, want the new id of a30", got)
	}
	if got := one(t, s, "SELECT meta FROM artifacts WHERE id = ?", booking); got !=
		`{"from":"`+fare+`","printedFrom":"`+fare+`"}` {
		t.Errorf("the artifact's meta is %s", got)
	}
	if got := one(t, s, "SELECT meta FROM steps WHERE id = ?", step); got !=
		`{"proposal":"`+proposal+`"}` {
		t.Errorf("the step's meta is %s", got)
	}
	entry := one(t, s, "SELECT id FROM ledger WHERE title = 'tell them it is booked'")
	blocking := one(t, s, "SELECT id FROM ledger WHERE title = 'clear the hold'")
	if got := one(t, s, "SELECT blocked_by FROM ledger WHERE id = ?", entry); got !=
		`["`+blocking+`"]` {
		t.Errorf("blocked_by = %s", got)
	}
	if got := one(t, s, "SELECT anchor FROM ledger WHERE id = ?", entry); got != task {
		t.Errorf("the entry's anchor is %s, want %s", got, task)
	}
	if got := one(t, s, "SELECT pictures FROM messages"); got != booking+" "+fare {
		t.Errorf("the message's pictures are %s", got)
	}
	if got := one(t, s, "SELECT task_id FROM outbox"); got != task {
		t.Errorf("the outbox part's task is %s, want %s", got, task)
	}
	if got := one(t, s, "SELECT id FROM outbox"); got != "o3" {
		t.Errorf("the outbox's own id is %s: its kind has no word to become", got)
	}
	for _, c := range []struct{ table, column string }{
		{"boxes", "task_id"}, {"transcript_lines", "task_id"}, {"notes", "task_id"},
		{"memories", "task_id"}, {"events", "task_id"},
	} {
		if got := one(t, s, "SELECT "+c.column+" FROM "+c.table); got != task {
			t.Errorf("%s.%s = %s, want %s", c.table, c.column, got, task)
		}
	}
}

func TestTheBackfillRewritesTheIdsInsideAnEventsPayload(t *testing.T) {
	old, dir, _ := anOldRecord(t)
	s := rewritten(t, old, dir)

	task := one(t, s, "SELECT id FROM tasks WHERE goal = 'book the flight'")
	entry := one(t, s, "SELECT id FROM ledger WHERE title = 'tell them it is booked'")
	blocking := one(t, s, "SELECT id FROM ledger WHERE title = 'clear the hold'")
	fare := one(t, s, "SELECT id FROM artifacts WHERE title = 'the fare page'")

	var held map[string]any
	if err := json.Unmarshal([]byte(one(t, s, "SELECT payload FROM events")), &held); err != nil {
		t.Fatal(err)
	}
	if held["taskId"] != task || held["entry"] != entry {
		t.Errorf("the payload names %v and %v", held["taskId"], held["entry"])
	}
	if got, _ := held["evidence"].([]any); len(got) != 2 || got[0] != fare {
		t.Errorf("the payload's evidence is %v", held["evidence"])
	}
	image, _ := held["image"].(map[string]any)
	if image["id"] != entry || image["anchor"] != task {
		t.Errorf("the entry's image names %v and %v", image["id"], image["anchor"])
	}
	if got, _ := image["blockedBy"].([]any); len(got) != 1 || got[0] != blocking {
		t.Errorf("the image's blockedBy is %v", image["blockedBy"])
	}

	if held["text"] != oldSaid || image["description"] != oldLedgerProse {
		t.Errorf("a payload's words were rewritten: %v / %v", held["text"], image["description"])
	}

	if got, _ := held["chars"].(float64); got != 1000000 {
		t.Errorf("chars = %v", held["chars"])
	}
}

func TestTheBackfillLeavesTheProseAndTheLogsAlone(t *testing.T) {
	old, dir, log := anOldRecord(t)
	was, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	s := rewritten(t, old, dir)

	now, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if string(now) != string(was) {
		t.Errorf("the turn log was rewritten:\n%s\n%s", was, now)
	}
	for _, c := range []struct{ query, want string }{
		{"SELECT text FROM transcript_lines", oldLineProse},
		{"SELECT description FROM ledger WHERE description <> ''", oldLedgerProse},
		{"SELECT brief FROM steps WHERE title = 'book it'", oldStepProse},
		{"SELECT body FROM artifacts WHERE title = 'the booking'", oldBodyProse},
		{"SELECT notes FROM standing_documents", oldBodyProse},
		{"SELECT body FROM messages", oldSaid},
		{"SELECT body FROM notes", oldBodyProse},
	} {
		if got := one(t, s, c.query); got != c.want {
			t.Errorf("%s answered %q, want %q", c.query, got, c.want)
		}
	}

	if got := one(t, s, "SELECT log_path FROM steps WHERE title = 'book it'"); got !=
		"tasks/t15/steps/s242.jsonl" {
		t.Errorf("the step's log path is %s", got)
	}

	task := one(t, s, "SELECT id FROM tasks WHERE goal = 'book the flight'")
	if got := s.ResolveID("t15"); got != task {
		t.Errorf("t15 resolves to %s, want %s", got, task)
	}
	if got := s.ResolveID("  s242  "); got != one(t, s, "SELECT id FROM steps WHERE title = 'book it'") {
		t.Errorf("s242 resolves to %s", got)
	}

	if got := s.ResolveID(task); got != task {
		t.Errorf("%s resolves to %s", task, got)
	}
	if got := s.ResolveID("t9999"); got != "t9999" {
		t.Errorf("an id of no row resolves to %s", got)
	}
}

func TestTheDerivationIsTheSameOnEveryRun(t *testing.T) {
	first, firstDir, _ := anOldRecord(t)
	second, secondDir, _ := anOldRecord(t)
	a, b := rewritten(t, first, firstDir), rewritten(t, second, secondDir)

	read := func(s *Store) map[string]string {
		out := map[string]string{}
		rows, err := s.q.Query("SELECT old, new FROM id_aliases")
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var old, id string
			if err := rows.Scan(&old, &id); err != nil {
				t.Fatal(err)
			}
			out[old] = id
		}
		return out
	}
	was, now := read(a), read(b)
	if len(was) != 19 {
		t.Errorf("%d aliases were written: %v", len(was), was)
	}
	for old, id := range was {
		if now[old] != id {
			t.Errorf("%s became %s and then %s", old, id, now[old])
		}
	}

	if err := a.SetSetting(IDBackfillDone, ""); err != nil {
		t.Fatal(err)
	}
	if err := a.backfillIDs(); err != nil {
		t.Fatal(err)
	}
	if again := read(a); len(again) != len(was) {
		t.Errorf("a second pass wrote %d aliases, want %d", len(again), len(was))
	}
}

func TestAFreshRecordIsBackfilledWithNothing(t *testing.T) {
	s := openTestStore(t)
	task, err := s.CreateTask("book the flight", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	var aliases int
	if err := s.q.QueryRow("SELECT count(*) FROM id_aliases").Scan(&aliases); err != nil {
		t.Fatal(err)
	}
	if aliases != 0 {
		t.Errorf("%d aliases were written for a record with no old ids", aliases)
	}
	done, _, err := s.Setting(IDBackfillDone)
	if err != nil {
		t.Fatal(err)
	}
	if version, _, _ := strings.Cut(done, " "); version != IDBackfillVersion {
		t.Errorf("the marker is %q", done)
	}
	if got := s.ResolveID(task.ID); got != task.ID {
		t.Errorf("%s resolves to %s", task.ID, got)
	}
}
