package tools

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func TestAnOmittedOrNullScopeIsBothSidesAndAnUnknownOneIsRefused(t *testing.T) {
	f := openFunnel(t)
	call := func(args string) schema.SearchRecordResult {
		t.Helper()
		var out schema.SearchRecordResult
		raw := SearchRecordCall(context.Background(), f.db, json.RawMessage(args))
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	kinds := func(answer schema.SearchRecordResult) map[string]bool {
		out := map[string]bool{}
		for _, hit := range answer.Hits {
			out[store.ScopeOf(hit.Kind)] = true
		}
		return out
	}
	omitted := call(`{"query":"Balcones lenses Chicon"}`)
	null := call(`{"query":"Balcones lenses Chicon","scope":null}`)
	if !kinds(omitted)[store.ScopeWork] || !kinds(omitted)[store.ScopeConversation] {
		t.Errorf("an omitted scope found %+v", omitted.Hits)
	}
	if len(null.Hits) != len(omitted.Hits) {
		t.Errorf("a null scope found %d hits and an omitted one %d", len(null.Hits), len(omitted.Hits))
	}
	for _, scope := range []string{schema.ScopeWork, schema.ScopeConversation} {
		got := call(`{"query":"Balcones lenses Chicon","scope":"` + scope + `"}`)
		if len(got.Hits) == 0 {
			t.Errorf("scope %s found nothing", scope)
		}
		for side := range kinds(got) {
			if side != scope {
				t.Errorf("scope %s found a %s hit: %+v", scope, side, got.Hits)
			}
		}
	}
	if got := call(`{"query":"Balcones","scope":"the web"}`); got.Status != schema.StatusRefused ||
		got.Reason != schema.ReasonBadArguments {
		t.Errorf("an unknown scope answered %+v", got)
	}
	for _, args := range []string{`{"query":"Balcones","since":"last week"}`,
		`{"query":"Balcones","until":"2026-13-01"}`} {
		if got := call(args); got.Status != schema.StatusRefused ||
			got.Reason != schema.ReasonBadArguments {
			t.Errorf("%s answered %+v", args, got)
		}
	}
}

func TestAMessageHitIsNamedByItsKeyAndReadWhole(t *testing.T) {
	f := openFunnel(t)
	raw := SearchTheRecord(context.Background(), f.db, schema.SearchRecordArgs{Query: "Balcones"})
	if strings.Contains(raw, `"key"`) {
		t.Errorf("a hit carries a key: %s", raw)
	}
	whole := f.search(t, "Balcones")
	messages := 0
	for _, hit := range whole.Hits {
		if !messageKey.MatchString(hit.ID) {
			continue
		}
		messages++
		if hit.At == "" || hit.At != hit.Title {
			t.Errorf("a message hit is at %q and titled %q", hit.At, hit.Title)
		}
		var read schema.ReadResult
		if err := json.Unmarshal([]byte(ReadRecord(f.db, hit.ID, nil)), &read); err != nil {
			t.Fatal(err)
		}
		if read.Status != schema.StatusOK || read.Kind != readMessage ||
			read.Text != hit.Passage {
			t.Errorf("reading the message %s answered %+v", hit.ID, read)
		}
	}
	if messages == 0 {
		t.Fatalf("no message hit came back: %+v", whole.Hits)
	}
}

func TestAboutOwnerAndWithinChangeNothingAndNoOrderIsNamed(t *testing.T) {
	f := openFunnel(t)
	plain := SearchRecordCall(context.Background(), f.db, json.RawMessage(`{"query":"Balcones"}`))
	for _, args := range []string{`{"query":"Balcones","about_owner":true}`,
		`{"query":"Balcones","within":[]}`} {
		if got := SearchRecordCall(context.Background(), f.db, json.RawMessage(args)); got != plain {
			t.Errorf("%s answered\n%s\nand the plain query\n%s", args, got, plain)
		}
	}
	if strings.Contains(plain, `"order"`) {
		t.Errorf("the answer names an order: %s", plain)
	}
}

func TestTheSQLTextNamesOnlyTablesAndColumnsThatExist(t *testing.T) {
	f := openFunnel(t)
	set := &Set{Seat: schema.Agent, Store: f.db}
	listed := regexp.MustCompile(`(?m)^  ([a-z_]+)\(([^)]*)\)`).FindAllStringSubmatch(schema.SQLTool.Text, -1)
	if len(listed) < 10 {
		t.Fatalf("the sql Text lists %d tables", len(listed))
	}
	for _, table := range listed {
		args, _ := json.Marshal(schema.SQLArgs{Query: "SELECT " + table[2] + " FROM " + table[1] +
			" LIMIT 0"})
		out, err := set.Call(context.Background(), schema.SQL, args)
		if err != nil {
			t.Fatal(err)
		}
		var answer schema.SQLResult
		if err := json.Unmarshal([]byte(out), &answer); err != nil || answer.Status != schema.StatusOK {
			t.Errorf("the sql Text names %s(%s) and reading it answered %s", table[1], table[2], out)
		}
	}
}

func TestTheSQLTextDescribesTheRecordIndexAsItIsStored(t *testing.T) {
	f := openFunnel(t)
	set := &Set{Seat: schema.Agent, Store: f.db}
	rows := func(query string) []map[string]any {
		t.Helper()
		args, _ := json.Marshal(schema.SQLArgs{Query: query})
		out, err := set.Call(context.Background(), schema.SQL, args)
		if err != nil {
			t.Fatal(err)
		}
		var answer schema.SQLResult
		if err := json.Unmarshal([]byte(out), &answer); err != nil || answer.Status != schema.StatusOK {
			t.Fatalf("%s answered %s (%v)", query, out, err)
		}
		found := []map[string]any{}
		raw, _ := json.Marshal(answer.Data)
		_ = json.Unmarshal(raw, &found)
		return found
	}

	listed := regexp.MustCompile(`record_fts\(([^)]*)\)`).FindStringSubmatch(schema.SQLTool.Text)
	if listed == nil {
		t.Fatal("the sql Text does not list record_fts")
	}
	first := rows("SELECT * FROM record_fts LIMIT 1")
	if len(first) != 1 {
		t.Fatal("the record index is empty")
	}
	columns := strings.Split(listed[1], ", ")
	if len(columns) != len(first[0]) {
		t.Errorf("the Text lists %v and the table has %v", columns, first[0])
	}
	for _, column := range columns {
		if _, held := first[0][column]; !held {
			t.Errorf("the Text lists the column %q, which record_fts does not have", column)
		}
	}

	ferris := f.where["d-ferris"]
	heads, passages := 0, 0
	for _, row := range rows("SELECT hit, title, heading, body FROM record_fts WHERE hit = '" +
		ferris + "'") {
		switch {
		case row["body"] == "" && row["title"] != "":
			heads++
		case row["body"] != "" && row["title"] == "" && row["heading"] == "":
			passages++
		default:
			t.Errorf("a row of %s is neither a head nor a passage: %v", ferris, row)
		}
	}
	if heads != 1 || passages == 0 {
		t.Errorf("%s has %d head rows and %d passage rows", ferris, heads, passages)
	}
	for _, row := range rows("SELECT DISTINCT id FROM record_fts WHERE hit LIKE 'msg%'") {
		if row["id"] != store.RecordMessage {
			t.Errorf("a message row has the id %v", row["id"])
		}
	}
}

func TestReadAnswersEveryKindOfIDTheSearchReturnsWhole(t *testing.T) {
	f := openFunnel(t)
	seen := map[string]bool{}
	check := func(id, kind, passage string) {
		t.Helper()
		var read schema.ReadResult
		if err := json.Unmarshal([]byte(ReadRecord(f.db, id, nil)), &read); err != nil {
			t.Fatal(err)
		}
		shown := strings.Trim(passage, "…")
		if read.Status != schema.StatusOK || !strings.Contains(oneLine(read.Text), shown) {
			t.Errorf("%s %s read as %+v, without %q", kind, id, read, shown)
		}
		seen[kind] = true
	}
	for _, query := range []string{"Balcones", "Kaltenbach", "Saturday box", "rail legs",
		"cortado oat milk", "week", "glovebox readers", "curfew", "Nozomi", "salad", "Uchiko"} {
		answer := f.search(t, query)
		for _, one := range answer.Subjects {
			check(one.ID, "subject", one.Passage)
		}
		for _, hit := range answer.Hits {
			check(hit.ID, hit.Kind, hit.Passage)
		}
	}
	for _, kind := range []string{"subject", store.RecordFromOwner, store.RecordFromAgent,
		store.RecordQuestion, store.RecordAnswer, store.RecordStep, store.RecordDocument,
		store.RecordRollup, store.RecordFact} {
		if !seen[kind] {
			t.Errorf("no %s came back to read", kind)
		}
	}
	for _, id := range []string{"owner", "user", f.where["p-readers"]} {
		var read schema.ReadResult
		if err := json.Unmarshal([]byte(ReadRecord(f.db, id, nil)), &read); err != nil ||
			read.Status != schema.StatusOK || read.Text == "" {
			t.Errorf("%s read as %+v", id, read)
		}
	}
}
