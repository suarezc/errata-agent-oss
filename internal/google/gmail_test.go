package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"
)

func b64(text string) string { return base64.URLEncoding.EncodeToString([]byte(text)) }

func fakeMail(t *testing.T, identity Identity,
	handler func(w http.ResponseWriter, r *http.Request)) *Mail {

	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" {
			w.Header().Set("content-type", "application/json")
			_, _ = w.Write([]byte(`{"access_token":"access-1","expires_in":3600}`))
			return
		}
		if r.Header.Get("authorization") != "Bearer access-1" {
			t.Errorf("%s went out without the bearer", r.URL.Path)
		}
		w.Header().Set("content-type", "application/json")
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return &Mail{Client: &Client{
		Identity:   identity,
		Credential: Credential{RefreshToken: "refresh-value"},
		OAuth:      OAuthClient{ID: "test-client"},
		TokenURL:   server.URL + "/token",
		APIBase:    server.URL,
		HTTP:       server.Client(),
	}}
}

func metadataFor(id, from, subject, snippet string, at int64) string {
	body, _ := json.Marshal(map[string]any{
		"id": id, "threadId": "thread-" + id, "snippet": snippet,
		"internalDate": strconv.FormatInt(at, 10),
		"payload": map[string]any{"headers": []map[string]string{
			{"name": "From", "value": from},
			{"name": "To", "value": "alex.rivera@example.com"},
			{"name": "Date", "value": "Wed, 2 Sep 2026 09:14:00 -0400"},
			{"name": "Subject", "value": subject},
		}},
	})
	return string(body)
}

func TestASearchPassesGmailsOwnGrammarThroughAndAnswersNewestFirst(t *testing.T) {
	var listed url.Values
	asked := []string{}
	mail := fakeMail(t, Owner, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gmail/v1/users/me/messages" {
			listed = r.URL.Query()
			_, _ = w.Write([]byte(`{"messages":[{"id":"m1"},{"id":"m2"}],` +
				`"resultSizeEstimate":2}`))
			return
		}
		id := strings.TrimPrefix(r.URL.Path, "/gmail/v1/users/me/messages/")
		asked = append(asked, id+"?"+r.URL.Query().Get("format"))
		switch id {
		case "m1":

			_, _ = w.Write([]byte(metadataFor("m1", "United Airlines <confirmation@united.com>",
				"Your United flight confirmation", "Confirmation ABC123 — EWR to SFO",
				1788268440000)))
		default:
			_, _ = w.Write([]byte(metadataFor("m2", "Someone <someone@example.com>",
				"Re: the deck", "Sorry for the delay", 1788453600000)))
		}
	})

	found, err := mail.Search(context.Background(), "from:united.com newer_than:30d", 5)
	if err != nil {
		t.Fatal(err)
	}

	if listed.Get("q") != "from:united.com newer_than:30d" || listed.Get("maxResults") != "5" {
		t.Errorf("the list call = %v", listed)
	}

	if strings.Join(asked, ",") != "m1?metadata,m2?metadata" {
		t.Errorf("the per-message calls = %v", asked)
	}

	if len(found) != 2 || found[0].ID != "m2" || found[1].ID != "m1" {
		t.Fatalf("found = %+v", found)
	}
	flight := found[1]
	if flight.From != "United Airlines <confirmation@united.com>" ||
		flight.Subject != "Your United flight confirmation" ||
		flight.Snippet != "Confirmation ABC123 — EWR to SFO" {
		t.Errorf("the message = %+v", flight)
	}
	if flight.Mailbox != Owner {
		t.Errorf("mailbox = %q", flight.Mailbox)
	}
	if got := flight.At.Format(time.RFC3339); got != "2026-09-01T13:14:00Z" {
		t.Errorf("arrival = %s", got)
	}
	if flight.Link() != "https://mail.google.com/mail/u/0/#all/m1" {
		t.Errorf("link = %q", flight.Link())
	}
}

func TestASearchAsksForAtMostTwentyHoweverManyWereAskedFor(t *testing.T) {
	var listed url.Values
	mail := fakeMail(t, Agent, func(w http.ResponseWriter, r *http.Request) {
		listed = r.URL.Query()
		_, _ = w.Write([]byte(`{"messages":[]}`))
	})
	if _, err := mail.Search(context.Background(), "anything", 500); err != nil {
		t.Fatal(err)
	}
	if listed.Get("maxResults") != "20" {
		t.Errorf("maxResults = %q", listed.Get("maxResults"))
	}
	if _, err := mail.Search(context.Background(), "anything", 0); err != nil {
		t.Fatal(err)
	}
	if listed.Get("maxResults") != "10" {
		t.Errorf("a call that did not say asked for %q", listed.Get("maxResults"))
	}
}

const multipartMessage = `{"id":"m1","threadId":"t1","internalDate":"1788453600000",
 "snippet":"Your itinerary",
 "payload":{"mimeType":"multipart/mixed","headers":[
   {"name":"From","value":"United <confirmation@united.com>"},
   {"name":"To","value":"alex.rivera@example.com"},
   {"name":"Cc","value":"someone@example.com"},
   {"name":"Subject","value":"Your itinerary"},
   {"name":"Date","value":"Wed, 2 Sep 2026 09:14:00 -0400"}],
  "parts":[
   {"mimeType":"multipart/alternative","parts":[
     {"mimeType":"text/plain; charset=UTF-8","body":{"size":40,"data":"%s"}},
     {"mimeType":"text/html; charset=UTF-8","body":{"size":80,"data":"%s"}}]},
   {"mimeType":"application/pdf","filename":"boarding-pass.pdf",
    "body":{"size":52111,"attachmentId":"att-1"}}]}}`

func TestReadingAMessageTakesThePlainPartAndListsWhatCameWithIt(t *testing.T) {
	plain := "Confirmation ABC123\r\n\r\n\r\nEWR 6:15 PM  ->  SFO 9:40 PM\r\n"
	markup := "<p>Confirmation <b>ABC123</b></p>"
	body := fmt.Sprintf(multipartMessage, b64(plain), b64(markup))
	var format string
	mail := fakeMail(t, Owner, func(w http.ResponseWriter, r *http.Request) {
		format = r.URL.Query().Get("format")
		_, _ = w.Write([]byte(body))
	})

	full, err := mail.Read(context.Background(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	if format != "full" {
		t.Errorf("format = %q", format)
	}

	if full.FromHTML {
		t.Error("the HTML part was read over the plain one")
	}
	if full.Body != "Confirmation ABC123\n\nEWR 6:15 PM -> SFO 9:40 PM" {
		t.Errorf("body = %q", full.Body)
	}
	if full.Cc != "someone@example.com" || full.Subject != "Your itinerary" {
		t.Errorf("headers = %+v", full.Message)
	}

	if len(full.Attachments) != 1 {
		t.Fatalf("attachments = %+v", full.Attachments)
	}
	if full.Attachments[0] != (Attachment{
		Name: "boarding-pass.pdf", MIME: "application/pdf", Size: 52111}) {
		t.Errorf("attachment = %+v", full.Attachments[0])
	}
}

func TestAMessageWithOnlyHTMLIsStrippedToItsWords(t *testing.T) {
	markup := `<html><head><style>.x{color:red}</style></head><body>` +
		`<script>alert(1)</script>` +
		`<div>United&nbsp;Airlines</div><p>Confirmation <b>ABC123</b></p>` +
		`<table><tr><td>EWR</td></tr><tr><td>SFO</td></tr></table>` +
		`<!-- a comment --><p>Fare: &pound;240 &amp; taxes</p></body></html>`
	body, _ := json.Marshal(map[string]any{
		"id": "m2", "internalDate": "1788453600000",
		"payload": map[string]any{
			"mimeType": "text/html",
			"headers":  []map[string]string{{"name": "Subject", "value": "Itinerary"}},
			"body":     map[string]any{"data": b64(markup)},
		},
	})
	mail := fakeMail(t, Agent, func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(body)
	})

	full, err := mail.Read(context.Background(), "m2")
	if err != nil {
		t.Fatal(err)
	}
	if !full.FromHTML {
		t.Error("a message with no plain part did not say the body came off the HTML")
	}
	for _, want := range []string{"United Airlines", "Confirmation ABC123",
		"EWR", "SFO", "Fare: £240 & taxes"} {
		if !strings.Contains(full.Body, want) {
			t.Errorf("missing %q in:\n%s", want, full.Body)
		}
	}

	for _, gone := range []string{"color:red", "alert(1)", "<", "a comment"} {
		if strings.Contains(full.Body, gone) {
			t.Errorf("%q survived the strip:\n%s", gone, full.Body)
		}
	}

	if strings.Contains(full.Body, "\n\n\n") {
		t.Errorf("the blank lines were not collapsed:\n%q", full.Body)
	}
}

func TestABodyIsClippedWithASayOfWhatWasNotShown(t *testing.T) {
	short, note := Clip("a short one", BodyChars)
	if short != "a short one" || note != "" {
		t.Errorf("short = %q, %q", short, note)
	}
	long, note := Clip(strings.Repeat("x", BodyChars+500), BodyChars)
	if len([]rune(long)) != BodyChars {
		t.Errorf("clipped to %d", len([]rune(long)))
	}
	if note != "[clipped: 6000 of 6500 characters shown]" {
		t.Errorf("note = %q", note)
	}
}

func TestBothMailboxesAreSearchedAndMergedNewestFirst(t *testing.T) {
	owner := fakeMail(t, Owner, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gmail/v1/users/me/messages" {
			_, _ = w.Write([]byte(`{"messages":[{"id":"o1"}]}`))
			return
		}
		_, _ = w.Write([]byte(metadataFor("o1", "united@example.com", "Confirmation",
			"EWR to SFO", 1788268440000)))
	})
	agent := fakeMail(t, Agent, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gmail/v1/users/me/messages" {
			_, _ = w.Write([]byte(`{"messages":[{"id":"a1"}]}`))
			return
		}
		_, _ = w.Write([]byte(metadataFor("a1", "alex@example.com", "Fwd: Confirmation",
			"forwarding this", 1788453600000)))
	})

	boxes := Mailboxes{Agent: agent, Owner: owner}
	if got := boxes.Which(); len(got) != 2 || got[0] != Agent || got[1] != Owner {
		t.Fatalf("Which = %v", got)
	}
	if _, only := boxes.Only(); only {
		t.Error("two mailboxes answered as one")
	}
	if one, only := (Mailboxes{Owner: owner}).Only(); !only || one != Owner {
		t.Errorf("Only = %q, %v", one, only)
	}

	found, total, problems := boxes.SearchAll(context.Background(), boxes.Which(), "confirmation", 10)
	if len(problems) != 0 {
		t.Fatalf("problems = %v", problems)
	}
	if total != 2 {
		t.Errorf("the merge found %d, want the 2 it merged", total)
	}
	if len(found) != 2 || found[0].ID != "a1" || found[1].ID != "o1" {
		t.Fatalf("merged = %+v", found)
	}
	if found[0].Mailbox != Agent || found[1].Mailbox != Owner {
		t.Errorf("mailboxes = %q, %q", found[0].Mailbox, found[1].Mailbox)
	}
}

func TestAnExpiredMailboxDoesNotTakeTheOtherOnesAnswerDown(t *testing.T) {
	agent := fakeMail(t, Agent, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/gmail/v1/users/me/messages" {
			_, _ = w.Write([]byte(`{"messages":[{"id":"a1"}]}`))
			return
		}
		_, _ = w.Write([]byte(metadataFor("a1", "x@example.com", "Something", "…",
			1788453600000)))
	})
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("content-type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	}))
	t.Cleanup(dead.Close)
	owner := &Mail{Client: &Client{
		Identity: Owner, Credential: Credential{RefreshToken: "revoked"},
		OAuth:    OAuthClient{ID: "test-client"},
		TokenURL: dead.URL, APIBase: dead.URL, HTTP: dead.Client(),
	}}

	boxes := Mailboxes{Agent: agent, Owner: owner}
	found, _, problems := boxes.SearchAll(context.Background(), boxes.Which(), "anything", 10)
	if len(found) != 1 || found[0].ID != "a1" {
		t.Errorf("found = %+v", found)
	}
	if len(problems) != 1 || !errors.Is(problems[0], ErrExpired) {
		t.Fatalf("problems = %v", problems)
	}
	if said := problems[0].Error(); said != "Google sign-in for owner has expired" {
		t.Errorf("the refusal says more than what happened: %v", said)
	}
}

func TestAMailboxNeedsTheGmailGrantAndNotJustACredential(t *testing.T) {
	t.Setenv(ClientFileEnv, writeClient(t, clientJSON))
	db := testStore(t)
	if _, err := Save(db, Agent, Credential{RefreshToken: "r", Account: "agent@errata.example",
		Scopes: []string{ScopeCalendarReadonly}}); err != nil {
		t.Fatal(err)
	}
	if _, found := OpenMail(db, Agent); found {
		t.Error("a calendar-only grant opened a mailbox")
	}
	if len(OpenMailboxes(db)) != 0 {
		t.Error("a calendar-only grant is in the mailbox set")
	}
	if _, err := Save(db, Owner, Credential{RefreshToken: "r",
		Account: "alex.rivera@example.com",
		Scopes:  []string{ScopeGmailReadonly}}); err != nil {
		t.Fatal(err)
	}
	boxes := OpenMailboxes(db)
	if len(boxes) != 1 || boxes[Owner] == nil || boxes[Owner].Identity() != Owner {
		t.Errorf("mailboxes = %v", boxes.Which())
	}
}

func TestTheMailboxAndTheCalendarAreOnDifferentHosts(t *testing.T) {
	client := &Client{Identity: Agent}
	if client.gmailBase() != DefaultGmailBase || client.apiBase() != DefaultAPIBase {
		t.Errorf("bases = %s / %s", client.gmailBase(), client.apiBase())
	}
	if DefaultGmailBase == DefaultAPIBase {
		t.Error("the mailbox and the calendar were given one host")
	}

	stood := &Client{APIBase: "http://127.0.0.1:9/"}
	if stood.gmailBase() != "http://127.0.0.1:9" || stood.apiBase() != "http://127.0.0.1:9" {
		t.Errorf("stood in = %s / %s", stood.gmailBase(), stood.apiBase())
	}
}

func TestAnAskAboveTheWallIsServedAtItAndSaysSo(t *testing.T) {
	if n, note := Served(0); n != DefaultSearch || note != "" {
		t.Errorf("Served(0) = %d, %q, want %d and nothing said", n, note, DefaultSearch)
	}
	if n, note := Served(5); n != 5 || note != "" {
		t.Errorf("Served(5) = %d, %q, want 5 and nothing said", n, note)
	}
	n, note := Served(MaxSearch + 30)
	if n != MaxSearch {
		t.Errorf("Served(%d) = %d, want the wall at %d", MaxSearch+30, n, MaxSearch)
	}
	for _, want := range []string{"asked for 50", "20 shown"} {
		if !strings.Contains(note, want) {
			t.Errorf("the say %q does not carry %q", note, want)
		}
	}
}
