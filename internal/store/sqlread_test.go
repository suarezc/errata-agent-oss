package store

import (
	"context"
	"slices"
	"strings"
	"testing"
)

func asked(t *testing.T, s *Store, statement string) *SQLAnswer {
	t.Helper()
	answer, err := s.ReadOnlySQL(context.Background(), statement)
	if err != nil {
		t.Fatalf("%s was refused: %v", statement, err)
	}
	return answer
}

func refused(t *testing.T, s *Store, statement string) string {
	t.Helper()
	answer, err := s.ReadOnlySQL(context.Background(), statement)
	if err == nil {
		t.Fatalf("%s was answered with %d rows and should have been refused",
			statement, len(answer.Rows))
	}
	return err.Error()
}

func counted(t *testing.T, s *Store, table string) int {
	t.Helper()
	var n int
	if err := s.q.QueryRow("SELECT count(*) FROM " + table).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTheReadSurfaceCannotWrite(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.AddArtifact(ArtifactInput{
		Kind: KindSource, Title: "the fare", Body: "$412"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddMessage(MessageInput{
		Author: AuthorOwner, Body: "book the flight", Origin: OriginLive}); err != nil {
		t.Fatal(err)
	}

	for _, statement := range []string{
		`INSERT INTO messages (observation_id, author, body, at, origin) ` +
			`VALUES (99, 'owner', 'x', '2026-01-01T00:00:00.000Z', 'live')`,
		`UPDATE artifacts SET title = 'something else'`,
		`DELETE FROM messages`,
		`DROP TABLE messages`,
	} {
		if out := refused(t, s, statement); !strings.Contains(out, "readonly database") {
			t.Errorf("%s was refused with %q, and not by the connection", statement, out)
		}
	}
	if n := counted(t, s, "messages"); n != 1 {
		t.Errorf("the messages table holds %d rows after four writes were refused", n)
	}
	if n := counted(t, s, "artifacts"); n != 1 {
		t.Errorf("the artifacts table holds %d rows", n)
	}
}

func TestOnlyOneStatementRunsAndTheSecondNeverDoes(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.AddMessage(MessageInput{
		Author: AuthorOwner, Body: "keep me", Origin: OriginLive}); err != nil {
		t.Fatal(err)
	}

	if out := refused(t, s, `SELECT 1; DELETE FROM messages`); !strings.Contains(
		out, "readonly database") {
		t.Errorf("a trailing delete was refused with %q", out)
	}
	if n := counted(t, s, "messages"); n != 1 {
		t.Fatalf("the messages table holds %d rows after a trailing delete", n)
	}

	out := refused(t, s, `SELECT 1; SELECT 2`)
	if !strings.Contains(out, "one SELECT") {
		t.Errorf("two reads were refused with %q", out)
	}

	if answer := asked(t, s, `SELECT count(*) AS n FROM messages;`); len(answer.Rows) != 1 {
		t.Errorf("a statement written with its semicolon answered %d rows",
			len(answer.Rows))
	}

	if out := refused(t, s, `PRAGMA table_info(tasks)`); !strings.Contains(out, "one SELECT") {
		t.Errorf("a pragma was refused with %q", out)
	}

	if out := refused(t, s, `ATTACH '`+s.path+`' AS other`); !strings.Contains(
		out, "attached databases") {
		t.Errorf("an attach was refused with %q", out)
	}
}

func TestTheOwnersOwnTablesAreOffTheReadSurface(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.SetVaultItem("card", "visa", map[string]string{"number": "4242"}); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{
		"vault_items", "credentials", "provider_keys", "settings", "accounts", "owner",
	} {
		out := refused(t, s, "SELECT * FROM "+table)
		if !strings.Contains(out, table) || !strings.Contains(out, "read surface") {
			t.Errorf("%s was refused with %q", table, out)
		}
	}

	if out := refused(t, s, `SELECT fields FROM vault_items`); strings.Contains(out, "4242") {
		t.Errorf("the refusal carried the card: %q", out)
	}
}

func TestTheStaleSourcesAndTheMemoriesAreOffTheReadSurface(t *testing.T) {
	s := openTestStore(t)
	document, err := s.CreateStandingDocument(StandingInput{
		Title: "The flat", Kind: KindProject, Notes: "Two bedrooms.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.Exec(`UPDATE standing_documents SET sources = '["STALE"]' WHERE id = ?`,
		document.ID); err != nil {
		t.Fatal(err)
	}

	for _, statement := range []string{
		`SELECT * FROM standing_documents`,
		`SELECT * FROM temp.standing_documents`,
	} {
		answer := asked(t, s, statement)
		if slices.Contains(answer.Columns, "sources") {
			t.Errorf("%s handed out sources: %v", statement, answer.Columns)
		}
		if !slices.Contains(answer.Columns, "notes") || len(answer.Rows) == 0 {
			t.Errorf("%s answered %v with %d rows", statement, answer.Columns, len(answer.Rows))
		}
		for _, row := range answer.Rows {
			for _, value := range row {
				if text, _ := value.(string); strings.Contains(text, "STALE") {
					t.Errorf("%s handed out the stale sources", statement)
				}
			}
		}
	}
	for _, statement := range []string{
		`SELECT sources FROM standing_documents`,
		`SELECT * FROM main.standing_documents`,
		`SELECT sources FROM main.standing_documents`,
		`SELECT * FROM memories`,
	} {
		if out := refused(t, s, statement); strings.Contains(out, "STALE") {
			t.Errorf("%s was refused with the stale sources: %q", statement, out)
		}
	}
}

func TestTheSchemaItselfIsOffTheReadSurface(t *testing.T) {
	s := openTestStore(t)
	for _, statement := range []string{
		`SELECT name, sql FROM sqlite_master`,
		`SELECT name, sql FROM sqlite_schema`,
		`SELECT * FROM pragma_table_list`,
		`SELECT * FROM pragma_table_info('vault_items')`,
	} {
		out := refused(t, s, statement)
		if !strings.Contains(out, "read surface") {
			t.Errorf("%s was refused with %q", statement, out)
		}
	}
}

func TestABoxIsReadThroughTheViewAndCarriesNoToken(t *testing.T) {
	s := openTestStore(t)
	if _, err := s.MintBox(701, "errata-box-701-abcdef", "abcdef",
		"the-exec-token"); err != nil {
		t.Fatal(err)
	}

	if err := s.BuryBox(701, "the host destroyed it"); err != nil {
		t.Fatal(err)
	}
	answer := asked(t, s, `SELECT * FROM boxes_read`)
	if len(answer.Rows) != 1 {
		t.Fatalf("the view holds %d rows", len(answer.Rows))
	}

	for _, column := range answer.Columns {
		switch column {
		case "exec_token", "name", "nonce":
			t.Errorf("boxes_read hands out %s", column)
		}
	}
	for _, secret := range []string{"the-exec-token", "errata-box-701-abcdef", "abcdef"} {
		for at, value := range answer.Rows[0] {
			if text, is := value.(string); is && strings.Contains(text, secret) {
				t.Errorf("%s of boxes_read carries %q", answer.Columns[at], secret)
			}
		}
	}

	for _, column := range []string{"name", "nonce"} {
		if out := refused(t, s, `SELECT `+column+` FROM boxes_read`); !strings.Contains(
			out, "no such column") {
			t.Errorf("%s was refused with %q", column, out)
		}
	}

	if got := answer.Rows[0][1]; got != int64(701) {
		t.Errorf("the view's second column is %v, want the vmid", got)
	}

	for _, statement := range []string{
		`SELECT name FROM boxes`, `SELECT secret FROM credentials`,
	} {
		if out := refused(t, s, statement); !strings.Contains(out, "read surface") {
			t.Errorf("%s was refused with %q", statement, out)
		}
	}
}

func TestTheReadViewsCarryWhatHappenedAndNotWhatIsStillGoingOn(t *testing.T) {
	s := openTestStore(t)

	over, err := s.CreateTask("book the flight", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskStatus(over.ID, TaskClosed); err != nil {
		t.Fatal(err)
	}
	going, err := s.CreateTask("find a hotel", Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	landed, err := s.AddStep(StepInput{TaskID: over.ID, Kind: KindWorker, Title: "the flight"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FinishStep(landed.ID, StepDone, "booked", ""); err != nil {
		t.Fatal(err)
	}
	claimed, err := s.AddStep(StepInput{TaskID: going.ID, Kind: KindWorker, Title: "the hotel"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ClaimStep(claimed.ID); err != nil {
		t.Fatal(err)
	}

	body, err := s.AddArtifact(ArtifactInput{TaskID: over.ID, Kind: KindProposal,
		Title: "the fare", Body: "$412, refundable"})
	if err != nil {
		t.Fatal(err)
	}

	for _, row := range [][]any{
		{"p1", over.ID, landed.ID, "accepted", "2026-09-04T12:30:00.000Z"},
		{"p2", going.ID, claimed.ID, "pending", nil},
	} {
		if _, err := s.q.Exec(`INSERT INTO proposals
			(id, task_id, step_id, artifact_id, action_kind, evidence, status,
			 created_at, decided_at)
			VALUES (?, ?, ?, ?, 'purchase', '[]', ?,
			        '2026-09-04T12:00:00.000Z', ?)`,
			row[0], row[1], row[2], body.ID, row[3], row[4]); err != nil {
			t.Fatal(err)
		}
	}

	for _, row := range [][]any{
		{"o1", "e1", "sent", "2026-09-14T00:00:01.000Z"},
		{"o2", "e2", "pending", nil},
	} {
		if _, err := s.q.Exec(`INSERT INTO outbox
			(id, envelope_id, kind, part, parts, body, status, created_at, sent_at)
			VALUES (?, ?, 'closed', 1, 1, 'it is booked', ?, '2026-09-14T00:00:00.000Z', ?)`,
			row...); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := s.MintBox(701, "errata-box-701-aaaaaa", "aaaaaa", "gone-token"); err != nil {
		t.Fatal(err)
	}
	if err := s.BuryBox(701, "the work was done"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.MintBox(702, "errata-box-702-bbbbbb", "bbbbbb", "live-token"); err != nil {
		t.Fatal(err)
	}

	revoked := share(t, s, body.ID, "revoked-key", "")
	if _, err := s.RevokeShare(revoked.ID); err != nil {
		t.Fatal(err)
	}
	taken, err := s.AddShareOnce(body.ID, "taken-key", "2099-01-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := s.TakeShare(taken.ID); !ok {
		t.Fatal("the one-time share was not taken")
	}
	expired := share(t, s, body.ID, "expired-key", "2026-01-01T00:00:00Z")
	live := share(t, s, body.ID, "live-key", "")

	for _, c := range []struct {
		view     string
		happened []string
		ongoing  []string
	}{
		{"tasks_read", []string{over.ID}, []string{going.ID}},
		{"steps_read", []string{landed.ID}, []string{claimed.ID}},
		{"proposals_read", []string{"p1"}, []string{"p2"}},
		{"outbox_read", []string{"o1"}, []string{"o2"}},
		{"shares_read", []string{revoked.ID, taken.ID, expired.ID}, []string{live.ID}},
	} {
		held := map[string]bool{}
		for _, row := range asked(t, s, `SELECT id FROM `+c.view).Rows {
			id, is := row[0].(string)
			if !is {
				t.Fatalf("%s answered an id of %#v", c.view, row[0])
			}
			held[id] = true
		}
		for _, id := range c.happened {
			if !held[id] {
				t.Errorf("%s does not carry %s, which is over", c.view, id)
			}
		}
		for _, id := range c.ongoing {
			if held[id] {
				t.Errorf("%s carries %s, which is still going on", c.view, id)
			}
		}
	}

	boxes := asked(t, s, `SELECT vmid FROM boxes_read`)
	if len(boxes.Rows) != 1 || boxes.Rows[0][0] != int64(701) {
		t.Errorf("boxes_read is %v, want the box that is gone", boxes.Rows)
	}

	for _, statement := range []string{
		`SELECT key FROM shares_read WHERE key = 'live-key'`,
		`SELECT count(*) AS n FROM shares_read WHERE id = '` + live.ID + `'`,
	} {
		if rows := asked(t, s, statement).Rows; len(rows) == 1 && rows[0][0] != int64(0) {
			t.Errorf("%s answered %v and a live key is not readable", statement, rows)
		}
	}

	for _, table := range []string{
		"tasks", "steps", "proposals", "outbox", "shares", "boxes",
		"seq", "environments", "ledger",
	} {
		out := refused(t, s, "SELECT * FROM "+table)
		if !strings.Contains(out, table) || !strings.Contains(out, "read surface") {
			t.Errorf("%s was refused with %q", table, out)
		}
	}
}

func share(t *testing.T, s *Store, artifactID, key, expires string) Share {
	t.Helper()
	made, err := s.AddShare(artifactID, key, ShareOwner, expires)
	if err != nil {
		t.Fatal(err)
	}
	return made
}

func TestANameTheRecordDoesNotHaveIsSaidToBeMissing(t *testing.T) {
	s := openTestStore(t)
	out := refused(t, s, `SELECT * FROM invoices`)
	if !strings.Contains(out, "there is no invoices") {
		t.Errorf("an invented table was refused with %q", out)
	}
}

func TestTheReadableTablesAnswer(t *testing.T) {
	s := openTestStore(t)
	for _, body := range []string{"where is the minigolf", "book it", "thanks"} {
		if _, err := s.AddMessage(MessageInput{Channel: "whatsapp",
			Author: AuthorOwner, Body: body, Origin: OriginLive}); err != nil {
			t.Fatal(err)
		}
	}
	answer := asked(t, s,
		`SELECT o.kind, count(*) AS n FROM observations o
		 JOIN messages m ON m.observation_id = o.id GROUP BY o.kind`)
	if len(answer.Rows) != 1 || answer.Rows[0][1] != int64(3) {
		t.Fatalf("the aggregate is %v", answer.Rows)
	}

	found := asked(t, s,
		`SELECT body FROM messages_fts WHERE messages_fts MATCH 'minigolf' LIMIT 5`)
	if len(found.Rows) != 1 {
		t.Errorf("the index answered %v", found.Rows)
	}

	if rows := asked(t, s, `SELECT value FROM json_each('[1,2,3]')`); len(rows.Rows) != 3 {
		t.Errorf("json_each answered %d rows", len(rows.Rows))
	}
	for _, table := range ReadSurface {
		if _, err := s.ReadOnlySQL(context.Background(),
			"SELECT * FROM "+table+" LIMIT 1"); err != nil {
			t.Errorf("%s is on the surface and was refused: %v", table, err)
		}
	}
}

func TestTheShapeOfAnAnswerKeepsNullsAndTypes(t *testing.T) {
	s := openTestStore(t)
	task, err := s.CreateTask("book the flight", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetTaskStatus(task.ID, TaskClosed); err != nil {
		t.Fatal(err)
	}
	answer := asked(t, s,
		`SELECT id, not_before, replans FROM tasks_read WHERE id = '`+task.ID+`'`)
	if len(answer.Rows) != 1 {
		t.Fatalf("the task read back as %v", answer.Rows)
	}
	row := answer.Rows[0]
	if row[0] != task.ID {
		t.Errorf("the id came back as %#v", row[0])
	}
	if row[1] != nil {
		t.Errorf("a task that was for now has not_before %#v and not null", row[1])
	}
	if row[2] != int64(0) {
		t.Errorf("a count came back as %#v", row[2])
	}
	if strings.Join(answer.Columns, ",") != "id,not_before,replans" {
		t.Errorf("the columns are %v", answer.Columns)
	}
}

func TestTheRowCapSaysHowMuchItCut(t *testing.T) {
	s := openTestStore(t)

	answer := asked(t, s,
		`WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM n WHERE i < 10050)
		 SELECT i FROM n`)
	if len(answer.Rows) != SQLRowCap {
		t.Fatalf("the answer carries %d rows, want the cap of %d",
			len(answer.Rows), SQLRowCap)
	}
	if answer.Cut != 50 {
		t.Errorf("the answer says %d rows were cut, want 50", answer.Cut)
	}

	small := asked(t, s, `SELECT 1`)
	if small.Cut != 0 || small.CutAtLeast {
		t.Errorf("a one-row answer declares a cut of %d", small.Cut)
	}
}

func TestAQueryThatWillNotFinishIsStopped(t *testing.T) {
	s := openTestStore(t)
	out := refused(t, s,
		`WITH RECURSIVE forever(n) AS (SELECT 1 UNION ALL SELECT n+1 FROM forever)
		 SELECT count(*) FROM forever`)
	if !strings.Contains(out, "longer than") {
		t.Errorf("a runaway query was refused with %q", out)
	}
	for _, instruction := range []string{"Bound", "aggregate", "instead"} {
		if strings.Contains(out, instruction) {
			t.Errorf("the refusal tells the model what to do (%q): %s", instruction, out)
		}
	}

	if answer := asked(t, s, `SELECT 1 AS one`); len(answer.Rows) != 1 {
		t.Error("the surface stopped answering after a query was stopped")
	}
}

func TestAnEmptyQueryIsSaidPlainly(t *testing.T) {
	s := openTestStore(t)
	if out := refused(t, s, "   \n "); !strings.Contains(out, "no query to run") {
		t.Errorf("an empty query was refused with %q", out)
	}
}
