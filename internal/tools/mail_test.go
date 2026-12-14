package tools

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/google"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func sampleMessages(zone *time.Location) []google.Message {
	return []google.Message{
		{
			ID: "m2", ThreadID: "t2", Mailbox: google.Agent,
			From: "Alex <alex.rivera@example.com>", To: "agent@errata.example",
			Subject: "Fwd: Your United flight confirmation",
			At:      time.Date(2026, 9, 3, 16, 40, 0, 0, zone),
			Snippet: "forwarding this so you have it",
		},
		{
			ID: "m1", ThreadID: "t1", Mailbox: google.Owner,
			From:    "United Airlines <confirmation@united.com>",
			To:      "alex.rivera@example.com",
			Subject: "Your United flight confirmation — ABC123",
			At:      time.Date(2026, 9, 1, 9, 14, 0, 0, zone),
			Snippet: "Confirmation ABC123. EWR 6:15 PM to SFO 9:40 PM.",
		},
	}
}

func TestTheMailAnswersOneBlockPerMessageWithTheIdTheMailboxAndTheLink(t *testing.T) {
	zone := easternZone(t)
	text := MailSearchText(sampleMessages(zone), zone)
	for _, want := range []string{
		`<message id="m1" mailbox="owner">`,
		`<message id="m2" mailbox="agent">`,
		"Tue Sep 1 2026, 9:14 AM EDT",
		"from: United Airlines <confirmation@united.com>",
		"to: alex.rivera@example.com",
		"Your United flight confirmation — ABC123",

		"https://mail.google.com/mail/u/0/#all/m1",
		"Confirmation ABC123. EWR 6:15 PM to SFO 9:40 PM.",
		"</message>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}

	if strings.Index(text, `id="m2"`) > strings.Index(text, `id="m1"`) {
		t.Errorf("the list is not newest first:\n%s", text)
	}
}

func TestAnEmptySearchSaysWhereItLookedAndWhatFor(t *testing.T) {
	if text := MailSearchText(nil, time.UTC); text != "" {
		t.Errorf("empty = %q", text)
	}
}

func TestReadingAMessageShowsTheHeadersTheBodyAndWhatCameWithIt(t *testing.T) {
	zone := easternZone(t)
	full := google.Full{
		Message: google.Message{
			ID: "m1", Mailbox: google.Owner,
			From:    "United Airlines <confirmation@united.com>",
			To:      "alex.rivera@example.com",
			Subject: "Your United flight confirmation — ABC123",
			At:      time.Date(2026, 9, 1, 9, 14, 0, 0, zone),
		},
		Cc:          "someone@example.com",
		Body:        "Confirmation ABC123\n\nEWR 6:15 PM -> SFO 9:40 PM",
		Attachments: []google.Attachment{{Name: "boarding-pass.pdf", MIME: "application/pdf", Size: 52111}},
	}
	text := MailReadText(full, zone)
	for _, want := range []string{
		`<message id="m1" mailbox="owner">`,
		"Tue Sep 1 2026, 9:14 AM EDT",
		"cc: someone@example.com",
		"https://mail.google.com/mail/u/0/#all/m1",
		"attachments: boarding-pass.pdf (50 KB)",
		"Confirmation ABC123\n\nEWR 6:15 PM -> SFO 9:40 PM",
		"</message>",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in:\n%s", want, text)
		}
	}
}

func TestALongBodyIsClippedAndSaysHowMuchWasNotShown(t *testing.T) {
	full := google.Full{
		Message: google.Message{ID: "m1", Mailbox: google.Agent, Subject: "Long one"},
		Body:    strings.Repeat("x", google.BodyChars+500),
	}
	text := MailReadText(full, time.UTC)
	if strings.Contains(text, strings.Repeat("x", google.BodyChars+1)) {
		t.Error("the body was not clipped")
	}
	if !strings.Contains(text, "[clipped: 6000 of 6500 characters shown]") {
		t.Errorf("the clip is not said:\n%s", text[len(text)-200:])
	}

	full.Body, full.FromHTML = "United Airlines\nConfirmation ABC123", true
	if !strings.Contains(MailReadText(full, time.UTC), "read off the HTML part") {
		t.Error("an HTML-only body did not say where it came from")
	}

	full.Body, full.FromHTML = "", false
	if !strings.Contains(MailReadText(full, time.UTC), "no readable body") {
		t.Error("an empty body read as an empty answer")
	}
}

func TestTheMailboxDefaultsToEveryOneThereIsAndAMissingOneIsSaidPlainly(t *testing.T) {
	both := google.Mailboxes{google.Agent: {}, google.Owner: {}}
	which, err := mailboxesNamed(both, "")
	if err != nil || len(which) != 2 {
		t.Errorf("nothing named = %v, %v", which, err)
	}
	if which, err := mailboxesNamed(both, "both"); err != nil || len(which) != 2 {
		t.Errorf("both = %v, %v", which, err)
	}
	if which, err := mailboxesNamed(both, "owner"); err != nil ||
		len(which) != 1 || which[0] != google.Owner {
		t.Errorf("owner = %v, %v", which, err)
	}

	one := google.Mailboxes{google.Agent: {}}
	if which, err := mailboxesNamed(one, ""); err != nil ||
		len(which) != 1 || which[0] != google.Agent {
		t.Errorf("one mailbox, nothing named = %v, %v", which, err)
	}

	_, err = mailboxesNamed(one, "owner")
	if err == nil || !strings.Contains(err.Error(), "no Google sign-in for the owner") {
		t.Errorf("a mailbox with no sign-in = %v", err)
	}
	if !strings.Contains(err.Error(), "there is agent") {
		t.Errorf("the refusal does not say what there is: %v", err)
	}
	if _, err := mailboxesNamed(both, "alex"); err == nil ||
		!strings.Contains(err.Error(), "no mailbox called") {
		t.Errorf("a third mailbox = %v", err)
	}
}

func TestWithoutAMailboxTheToolsAreStillOfferedAndACallToOneIsRefused(t *testing.T) {
	offered := map[string]bool{}
	for _, def := range schema.Seated(schema.Agent) {
		offered[def.Name] = true
	}
	if !offered[schema.MailSearch] || !offered[schema.MailRead] {
		t.Fatal("the mail is not in the main thread's table")
	}

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	set := &Set{Store: db, TaskID: "t1"}
	for _, name := range []string{schema.MailSearch, schema.MailRead} {
		out, err := set.Call(context.Background(), name, json.RawMessage(`{"query":"x","id":"y"}`))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(out, schema.ReasonNotOnThisServer) ||
			!strings.Contains(out, "no Google sign-in") {
			t.Errorf("%s refusal = %q", name, out)
		}
	}
	set.Seat = schema.Agent
	out, err := set.Run(context.Background(), "nonsense", "")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, schema.MailSearch) {
		t.Errorf("a server with no mailbox left the mail tools out of the list: %q", out)
	}
	set.Mail = google.Mailboxes{google.Owner: {}}
	out, _ = set.Run(context.Background(), "nonsense", "")
	if !strings.Contains(out, schema.MailSearch) || !strings.Contains(out, schema.MailRead) {
		t.Errorf("a server with a mailbox did not name the mail tools: %q", out)
	}
}

func TestASearchWithNothingToLookForIsRefusedRatherThanRun(t *testing.T) {
	boxes := google.Mailboxes{google.Owner: {}}
	out := SearchMail(context.Background(), boxes, "", schema.MailSearchArgs{Query: "  "})
	if !strings.Contains(out, schema.ReasonNothingGiven) {
		t.Errorf("out = %q", out)
	}
	out = ReadMail(context.Background(), boxes, "", schema.MailReadArgs{})
	if !strings.Contains(out, schema.ReasonNothingGiven) {
		t.Errorf("out = %q", out)
	}
}

func TestTheMailDefinitionsAreStrictValidAndTheirArgumentsAreTheOnesRead(t *testing.T) {
	for _, def := range []model.ToolDef{schema.MailSearchTool.ToolDef(), schema.MailReadTool.ToolDef()} {
		var shape struct {
			Type                 string         `json:"type"`
			AdditionalProperties *bool          `json:"additionalProperties"`
			Required             []string       `json:"required"`
			Properties           map[string]any `json:"properties"`
		}
		if err := json.Unmarshal(def.Parameters, &shape); err != nil {
			t.Fatalf("%s: %v", def.Name, err)
		}
		if shape.Type != "object" || shape.AdditionalProperties == nil ||
			*shape.AdditionalProperties {
			t.Errorf("%s: the object is not closed: %s", def.Name, def.Parameters)
		}
		if len(shape.Required) != len(shape.Properties) {
			t.Errorf("%s: required %v against properties %v",
				def.Name, shape.Required, shape.Properties)
		}
		if len(model.Strictify(def.Parameters)) == 0 {
			t.Errorf("%s: the schema did not strictify", def.Name)
		}
	}

	var search schema.MailSearchArgs
	if err := json.Unmarshal([]byte(
		`{"query":"from:united.com","mailbox":"owner","max":5}`), &search); err != nil {
		t.Fatal(err)
	}
	if search.Query != "from:united.com" || search.Mailbox != "owner" || search.Max != 5 {
		t.Errorf("search args = %+v", search)
	}
	var read schema.MailReadArgs
	if err := json.Unmarshal([]byte(`{"id":"m1","mailbox":"agent"}`), &read); err != nil {
		t.Fatal(err)
	}
	if read.ID != "m1" || read.Mailbox != "agent" {
		t.Errorf("read args = %+v", read)
	}

	var nulls schema.MailSearchArgs
	if err := json.Unmarshal([]byte(
		`{"query":"x","mailbox":null,"max":null}`), &nulls); err != nil {
		t.Fatal(err)
	}
	if nulls.Query != "x" || nulls.Mailbox != "" || nulls.Max != 0 {
		t.Errorf("nulls = %+v", nulls)
	}
}

func TestAFileSizeIsSaidTheWayAPersonReadsOne(t *testing.T) {
	for _, c := range []struct {
		in   int
		want string
	}{{400, "400 bytes"}, {52111, "50 KB"}, {3 << 20, "3.0 MB"}} {
		if got := size(c.in); got != c.want {
			t.Errorf("size(%d) = %q, want %q", c.in, got, c.want)
		}
	}
}

func TestACutSearchSaysWhatWasAskedForAndWhatWasShown(t *testing.T) {
	_, asked := google.Served(50)
	note := mailCutNote(asked, 37, 20)
	for _, want := range []string{
		"[merged: 20 of 37 messages shown", "asked for 50 messages", "20 shown",
	} {
		if !strings.Contains(note, want) {
			t.Errorf("the note %q does not carry %q", note, want)
		}
	}
	if note := mailCutNote("", 5, 5); note != "" {
		t.Errorf("a search that cut nothing said %q", note)
	}
	if note := mailCutNote("", 9, 5); !strings.Contains(note, "5 of 9") {
		t.Errorf("a merge that dropped four said %q", note)
	}
}
