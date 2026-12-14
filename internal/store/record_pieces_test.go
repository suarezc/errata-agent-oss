package store

import (
	"context"
	"strings"
	"testing"
	"time"
)

// planUses reports whether an EXPLAIN QUERY PLAN mentions the given index.
func planUses(t *testing.T, s *Store, query, index string, args ...any) bool {
	t.Helper()
	rows, err := s.q.Query("EXPLAIN QUERY PLAN "+query, args...)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var id, parent, notused int64
		var detail string
		if err := rows.Scan(&id, &parent, &notused, &detail); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(detail, index) {
			return true
		}
	}
	return false
}

// A lookup by hit, or by the older root#N form, in hitsAt, fillHeads and
// dropPieces reads record_pieces on record_pieces_hit.
func TestHitLookupsUseTheIndex(t *testing.T) {
	s := openTestStore(t)
	if !planUses(t, s,
		"SELECT hit, id, kind, task, at, retrieved, title, body FROM record_pieces WHERE hit IN (?) ORDER BY seq",
		"record_pieces_hit", "x") {
		t.Fatal("hitsAt's query does not use record_pieces_hit")
	}
	if !planUses(t, s,
		`SELECT hit, coalesce(group_concat(CASE WHEN body = '' THEN title END), ''),
		        min(CASE WHEN body = '' THEN NULL ELSE seq END), body
		 FROM record_pieces WHERE hit IN (?) GROUP BY hit`,
		"record_pieces_hit", "x") {
		t.Fatal("fillHeads's query does not use record_pieces_hit")
	}
	if !planUses(t, s,
		`DELETE FROM record_fts WHERE rowid IN (
		   SELECT seq FROM record_pieces WHERE hit = ? OR (hit >= ? AND hit < ?))`,
		"record_pieces_hit", "x", "x#", "x$") {
		t.Fatal("dropPieces's record_fts delete does not use record_pieces_hit")
	}
	if !planUses(t, s,
		`DELETE FROM record_pieces WHERE hit = ? OR (hit >= ? AND hit < ?)`,
		"record_pieces_hit", "x", "x#", "x$") {
		t.Fatal("dropPieces's record_pieces delete does not use record_pieces_hit")
	}
}

// hitsAt fills the title and passage of a hit that is on the vector ranking only.
func TestFuseFindsAMeaningOnlyHitByHand(t *testing.T) {
	s, w := stored(t)
	byMeaning := []Located{{ID: w.document.ID, Hit: w.document.ID, N: 1, Kind: RecordStanding}}
	out, err := s.fuse(nil, byMeaning, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(out) != 1 || out[0].ID != w.document.ID {
		t.Fatalf("fuse(nil, %v) = %v", byMeaning, out)
	}
	if out[0].Title == "" || out[0].Body == "" {
		t.Fatalf("fuse did not fill in the title and body: %+v", out[0])
	}
}

// downgradeToSelfContainedFTS rewrites record_fts as a plain fts5 table that
// holds its own copy of every row, the shape Open() migrates from.
func downgradeToSelfContainedFTS(t *testing.T, s *Store) {
	t.Helper()
	rows, err := s.q.Query(
		`SELECT rowid, title, heading, body, hit, id, kind, task, at, retrieved FROM record_fts
		 ORDER BY rowid`)
	if err != nil {
		t.Fatal(err)
	}
	type saved struct {
		rowid                                                    int64
		title, heading, body, hit, id, kind, task, at, retrieved string
	}
	var all []saved
	for rows.Next() {
		var r saved
		if err := rows.Scan(&r.rowid, &r.title, &r.heading, &r.body, &r.hit, &r.id, &r.kind,
			&r.task, &r.at, &r.retrieved); err != nil {
			rows.Close()
			t.Fatal(err)
		}
		all = append(all, r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	for _, statement := range []string{
		"DROP TABLE record_fts",
		"DROP TABLE record_pieces",
		`CREATE VIRTUAL TABLE record_fts USING fts5(title, heading, body, hit UNINDEXED,
		   id UNINDEXED, kind UNINDEXED, task UNINDEXED, at UNINDEXED, retrieved UNINDEXED,
		   tokenize = 'unicode61 remove_diacritics 2')`,
	} {
		if _, err := s.q.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for _, r := range all {
		if _, err := s.q.Exec(
			`INSERT INTO record_fts (rowid, title, heading, body, hit, id, kind, task, at, retrieved)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			r.rowid, r.title, r.heading, r.body, r.hit, r.id, r.kind, r.task, r.at, r.retrieved,
		); err != nil {
			t.Fatal(err)
		}
	}
}

func searchSnapshot(t *testing.T, s *Store, queries []string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	for _, q := range queries {
		answer, err := s.Search(context.Background(), SearchQuery{Text: q, Words: strings.Fields(q)})
		if err != nil {
			t.Fatal(err)
		}
		var keys []string
		for _, hit := range answer.Hits {
			keys = append(keys, hit.ID+":"+hit.Kind+":"+hit.Body)
		}
		for _, hit := range answer.Subjects {
			keys = append(keys, "subject:"+hit.ID+":"+hit.Kind)
		}
		out[q] = keys
	}
	return out
}

// A record whose record_fts holds its own rows answers the same hits in the
// same order after Open() migrates it onto record_pieces.
func TestMigratingRecordPiecesKeepsSearchIdentical(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask("what is on at the Gershwin", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := s.AddStep(StepInput{
		TaskID: task.ID, Kind: KindWorker, Title: "Look up the run", Brief: "the dates"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddArtifact(ArtifactInput{TaskID: task.ID, StepID: step.ID, Kind: KindDraft,
		Title: "The Gershwin in November",
		Body:  "Wicked plays Tuesday to Sunday.\n\nOrchestra seats are $189 on a weeknight."},
	); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddArtifact(ArtifactInput{TaskID: task.ID, StepID: step.ID, Kind: KindSource,
		Title: "Gershwin Theatre — box office",
		Body:  "# Box office\n\nWindow seats sell out first for the Friday show.",
		Meta:  map[string]any{"url": "https://example.com/gershwin"}},
	); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateStandingDocument(StandingInput{
		Title: "New York, September", Brief: "Four nights in Manhattan.",
		Notes: "The Comedy Attic is booked for the Friday.",
	}); err != nil {
		t.Fatal(err)
	}
	if err := s.Append(MessageEvents.Inbound, EventIDs{TaskID: task.ID},
		map[string]any{"text": "Put them under the Kilbourne booking."}); err != nil {
		t.Fatal(err)
	}

	queries := []string{"orchestra", "gershwin", "attic", "kilbourne", "window seats", "wicked tuesday"}
	before := searchSnapshot(t, s, queries)

	downgradeToSelfContainedFTS(t, s)
	if err := s.SetSetting(RecordIndexBuilt, RecordIndexVersion+" 2026-09-10T00:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	s.Close()

	start := time.Now()
	reopened, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("migration took %s", time.Since(start))
	t.Cleanup(func() { reopened.Close() })

	after := searchSnapshot(t, reopened, queries)
	for _, q := range queries {
		if !sameOrder(before[q], after[q]) {
			t.Errorf("%q = %v before the migration and %v after", q, before[q], after[q])
		}
		if len(after[q]) == 0 {
			t.Errorf("%q found nothing either before or after; it proves nothing", q)
		}
	}
}

func recordPiecesRows(t *testing.T, s *Store) int {
	t.Helper()
	var n int
	if err := s.q.QueryRow("SELECT count(*) FROM record_pieces").Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// schemaSQL writes "content = 'record_pieces'" with spaces, and
// migrateRecordPieces reads that form as already migrated.
func TestReopeningAnAlreadyMigratedRecordFTSDoesNotDoubleIt(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.CreateTask("what is on at the Gershwin", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	step, err := s.AddStep(StepInput{
		TaskID: task.ID, Kind: KindWorker, Title: "Look up the run", Brief: "the dates"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddArtifact(ArtifactInput{TaskID: task.ID, StepID: step.ID, Kind: KindDraft,
		Title: "The Gershwin in November",
		Body:  "Wicked plays Tuesday to Sunday.\n\nOrchestra seats are $189 on a weeknight."},
	); err != nil {
		t.Fatal(err)
	}
	downgradeToSelfContainedFTS(t, s)
	if err := s.SetSetting(RecordIndexBuilt, RecordIndexVersion+" 2026-09-10T00:00:00.000Z"); err != nil {
		t.Fatal(err)
	}
	s.Close()

	firstOpen, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	migrated := recordPiecesRows(t, firstOpen)
	firstOpen.Close()

	secondOpen, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer secondOpen.Close()
	reopened := recordPiecesRows(t, secondOpen)

	if reopened != migrated {
		t.Fatalf("record_pieces has %d rows after the migrating open and %d after reopening it again; "+
			"reopening an already-migrated record_fts must not change the row count", migrated, reopened)
	}
}

func sameOrder(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
