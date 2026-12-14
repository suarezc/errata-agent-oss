package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func recorded(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.CreateTask("book the flight", store.Constraints{}); err != nil {
		t.Fatal(err)
	}
	for _, body := range []string{"where is the minigolf", "book it", "thanks"} {
		if _, err := db.AddMessage(store.MessageInput{Channel: "whatsapp",
			Author: store.AuthorOwner, Body: body, Origin: store.OriginLive}); err != nil {
			t.Fatal(err)
		}
	}
	return db
}

func TestAQueryComesBackAsJSONInTheColumnsItAskedFor(t *testing.T) {
	set := &Set{Seat: schema.Agent, Store: recorded(t)}
	args, _ := json.Marshal(schema.SQLArgs{
		Query: `SELECT author, body FROM messages ORDER BY observation_id LIMIT 2`})

	out, err := set.Call(context.Background(), schema.SQL, args)
	if err != nil {
		t.Fatal(err)
	}
	var answer struct {
		Status string           `json:"status"`
		Rows   int              `json:"rows"`
		Data   []map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatalf("the answer is not JSON: %v\n%s", err, out)
	}
	if answer.Status != schema.StatusOK || answer.Rows != 2 {
		t.Fatalf("the answer is %q", out)
	}
	if len(answer.Data) != 2 || answer.Data[0]["author"] != "owner" ||
		answer.Data[0]["body"] != "where is the minigolf" {
		t.Errorf("the rows are %v", answer.Data)
	}

	if at := strings.Index(out, `"author"`); at < 0 || at > strings.Index(out, `"body"`) {
		t.Errorf("the columns came back out of order:\n%s", out)
	}
}

func TestTheOneArgumentFormRunsTheStatement(t *testing.T) {
	set := &Set{Seat: schema.Agent, Store: recorded(t)}
	out, err := set.Run(context.Background(), schema.SQL, `SELECT count(*) AS n FROM messages`)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, `"n":3`) {
		t.Errorf("the answer is %q", out)
	}
}

func TestARefusedQueryIsAnsweredInWords(t *testing.T) {
	set := &Set{Seat: schema.Agent, Store: recorded(t)}
	for _, c := range []struct{ statement, want string }{
		{`SELECT * FROM vault_items`, "read surface"},
		{`DELETE FROM messages`, "readonly database"},
		{`SELECT 1; SELECT 2`, "one SELECT"},
	} {
		out, err := set.Run(context.Background(), schema.SQL, c.statement)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, c.want) {
			t.Errorf("%s answered %q", c.statement, out)
		}
	}

	out, _ := (&Set{Seat: schema.Agent}).Run(context.Background(), schema.SQL, `SELECT 1`)
	if !strings.Contains(out, `"no_record"`) {
		t.Errorf("a set with no store answered %q", out)
	}
}

func TestNothingMatchingIsSaidPlainly(t *testing.T) {
	set := &Set{Seat: schema.Agent, Store: recorded(t)}
	out, _ := set.Run(context.Background(), schema.SQL,
		`SELECT body FROM messages WHERE body = 'nothing anybody said'`)
	if out != `{"status":"ok"}` {
		t.Errorf("an empty result answered %q", out)
	}
}

func TestACutAnswerSaysHowMuchWasCut(t *testing.T) {
	out := sqlRows(&store.SQLAnswer{
		Columns: []string{"i"}, Rows: [][]any{{int64(1)}}, Cut: 50})
	if out.Status != schema.StatusCut || out.Rows != 1 || out.More != 50 {
		t.Errorf("the answer is %+v", out)
	}
}

func TestTwoColumnsOfOneNameAreTwoKeys(t *testing.T) {
	out := string(sqlRows(&store.SQLAnswer{
		Columns: []string{"id", "id"}, Rows: [][]any{{"t1", "s1"}}}).Data)
	if !strings.Contains(out, `"id":"t1"`) || !strings.Contains(out, `"id:2":"s1"`) {
		t.Errorf("the answer is %s", out)
	}
}

func TestBothSeatsHoldTheQuery(t *testing.T) {
	for _, seat := range []struct {
		what string
		seat schema.Seat
	}{{"the agent", schema.Agent}, {"a worker", schema.Worker}} {
		if !offers(schema.Names(schema.Seated(seat.seat)), schema.SQL) {
			t.Errorf("%s does not hold `sql`", seat.what)
		}
		if !schema.Seats(seat.seat, schema.SQL) {
			t.Errorf("%s would not dispatch a `sql` call", seat.what)
		}
	}

	if !schema.Flagged(schema.SQL, schema.Reads) {
		t.Error("`sql` does not say it reads")
	}
}

func TestTheDescriptionSketchesTheWholeReadSurface(t *testing.T) {
	text := schema.SQLTool.Text
	for _, table := range store.ReadSurface {
		if !strings.Contains(text, table+"(") {
			t.Errorf("`sql` does not sketch %s, which is on the read surface", table)
		}
	}

	for _, off := range []string{
		"vault_items", "credentials", "provider_keys", "settings", "accounts",
		"owner", "boxes", "tasks", "steps", "proposals", "outbox", "shares",
		"seq", "environments", "ledger",
	} {
		if strings.Contains(text, off+"(") {
			t.Errorf("`sql` sketches %s, which is off the read surface", off)
		}
	}
}

func TestTheTimelineIsReadThroughTheSQLVerb(t *testing.T) {
	set := &Set{Seat: schema.Agent, Store: recorded(t)}
	args, _ := json.Marshal(schema.SQLArgs{
		Query: `SELECT at, layer, id, kind, task_id, summary FROM timeline ORDER BY at, layer, id`})
	out, err := set.Call(context.Background(), schema.SQL, args)
	if err != nil {
		t.Fatal(err)
	}
	var answer struct {
		Status string           `json:"status"`
		Data   []map[string]any `json:"data"`
	}
	if err := json.Unmarshal([]byte(out), &answer); err != nil {
		t.Fatalf("the answer is not JSON: %v\n%s", err, out)
	}
	if answer.Status != schema.StatusOK {
		t.Fatalf("the answer is %q", out)
	}
	said := []string{}
	for _, row := range answer.Data {
		if row["kind"] == store.MessageEvents.Inbound || row["kind"] == store.MessageEvents.Outbound {
			t.Errorf("a message event is on the timeline: %v", row)
		}
		if row["layer"] == store.LayerObservation {
			said = append(said, row["summary"].(string))
		}
	}
	if strings.Join(said, "|") != "owner: where is the minigolf|owner: book it|owner: thanks" {
		t.Errorf("the observations on the timeline say %v\n%s", said, out)
	}
}
