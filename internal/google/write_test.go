package google

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestSendPostsOneMailAsPlainTextAndAnswersWithItsID(t *testing.T) {
	var raw string
	var method, path string
	mail := fakeMail(t, Agent, func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		body, _ := io.ReadAll(r.Body)
		var sent struct {
			Raw string `json:"raw"`
		}
		if err := json.Unmarshal(body, &sent); err != nil {
			t.Fatal(err)
		}
		decoded, err := base64.URLEncoding.DecodeString(sent.Raw)
		if err != nil {
			t.Fatal(err)
		}
		raw = string(decoded)
		_, _ = w.Write([]byte(`{"id":"m-1","threadId":"th-1"}`))
	})
	sent, err := mail.Send(context.Background(), Outgoing{
		To: "bookings@hotel.example", Subject: "Our stay", Body: "We arrive\non the 3rd.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if sent.ID != "m-1" || sent.ThreadID != "th-1" {
		t.Errorf("sent = %+v", sent)
	}
	if method != http.MethodPost || path != "/gmail/v1/users/me/messages/send" {
		t.Errorf("%s %s", method, path)
	}
	for _, want := range []string{
		"To: bookings@hotel.example\r\n",
		"Subject: Our stay\r\n",
		"Content-Type: text/plain; charset=\"UTF-8\"\r\n",
		"\r\n\r\nWe arrive\r\non the 3rd.",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("the mail does not carry %q:\n%q", want, raw)
		}
	}
}

func TestAHeaderIsOneLineWhateverWasWritten(t *testing.T) {
	var raw string
	mail := fakeMail(t, Agent, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		var sent struct {
			Raw string `json:"raw"`
		}
		_ = json.Unmarshal(body, &sent)
		decoded, _ := base64.URLEncoding.DecodeString(sent.Raw)
		raw = string(decoded)
		_, _ = w.Write([]byte(`{"id":"m-2"}`))
	})
	if _, err := mail.Send(context.Background(), Outgoing{
		To: "them@example.com", Subject: "hello\r\nBcc: someone@else.example", Body: "hi",
	}); err != nil {
		t.Fatal(err)
	}
	headers, _, _ := strings.Cut(raw, "\r\n\r\n")
	lines := strings.Split(headers, "\r\n")
	if len(lines) != 4 {
		t.Fatalf("the mail has %d headers, want the four this writes:\n%q", len(lines), headers)
	}
	for _, line := range lines {
		if strings.HasPrefix(strings.ToLower(line), "bcc:") {
			t.Errorf("a subject wrote a second header:\n%q", headers)
		}
	}
	if lines[1] != "Subject: hello  Bcc: someone@else.example" {
		t.Errorf("subject = %q — the newline is a space, on one line", lines[1])
	}
}

func TestSendCopiesAndThreadsAReply(t *testing.T) {
	var sent struct {
		Raw      string `json:"raw"`
		ThreadID string `json:"threadId"`
	}
	var raw string
	mail := fakeMail(t, Agent, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		if err := json.Unmarshal(body, &sent); err != nil {
			t.Fatal(err)
		}
		decoded, err := base64.URLEncoding.DecodeString(sent.Raw)
		if err != nil {
			t.Fatal(err)
		}
		raw = string(decoded)
		_, _ = w.Write([]byte(`{"id":"m-3","threadId":"t-1"}`))
	})
	out, err := mail.Send(context.Background(), Outgoing{
		To: "them@example.com", Cc: "cc@example.com", Subject: "Re: Our stay", Body: "ok",
		InReplyTo:  "<abc@mail.gmail.com>",
		References: "<earlier@mail.gmail.com> <abc@mail.gmail.com>",
		ThreadID:   "t-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if out.ID != "m-3" || out.ThreadID != "t-1" {
		t.Errorf("out = %+v", out)
	}
	if sent.ThreadID != "t-1" {
		t.Errorf("the send request did not carry threadId: %q", sent.ThreadID)
	}
	for _, want := range []string{
		"Cc: cc@example.com\r\n",
		"In-Reply-To: <abc@mail.gmail.com>\r\n",
		"References: <earlier@mail.gmail.com> <abc@mail.gmail.com>\r\n",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %q in:\n%q", want, raw)
		}
	}
}

func TestANewThreadCarriesNoCcOrThreadingHeaders(t *testing.T) {
	var raw string
	var sent struct {
		ThreadID string `json:"threadId"`
	}
	mail := fakeMail(t, Agent, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &sent)
		var decoded struct {
			Raw string `json:"raw"`
		}
		_ = json.Unmarshal(body, &decoded)
		out, _ := base64.URLEncoding.DecodeString(decoded.Raw)
		raw = string(out)
		_, _ = w.Write([]byte(`{"id":"m-4"}`))
	})
	if _, err := mail.Send(context.Background(), Outgoing{
		To: "them@example.com", Subject: "Hello", Body: "hi",
	}); err != nil {
		t.Fatal(err)
	}
	if sent.ThreadID != "" {
		t.Errorf("a new thread carried a threadId: %q", sent.ThreadID)
	}
	for _, gone := range []string{"Cc:", "In-Reply-To:", "References:"} {
		if strings.Contains(raw, gone) {
			t.Errorf("a message with none of these carried %q:\n%q", gone, raw)
		}
	}
}

func TestOriginalOfReturnsTheThreadAndHeadersAReplyNeeds(t *testing.T) {
	var format string
	var headers []string
	mail := fakeMail(t, Owner, func(w http.ResponseWriter, r *http.Request) {
		format = r.URL.Query().Get("format")
		headers = r.URL.Query()["metadataHeaders"]
		_, _ = w.Write([]byte(`{"id":"m1","threadId":"t1","payload":{"headers":[
			{"name":"Message-ID","value":"<abc@mail.gmail.com>"},
			{"name":"References","value":"<earlier@mail.gmail.com>"},
			{"name":"Subject","value":"Our stay"}]}}`))
	})
	original, err := mail.OriginalOf(context.Background(), "m1")
	if err != nil {
		t.Fatal(err)
	}
	if original.ThreadID != "t1" || original.MessageID != "<abc@mail.gmail.com>" ||
		original.References != "<earlier@mail.gmail.com>" || original.Subject != "Our stay" {
		t.Errorf("original = %+v", original)
	}
	if format != "metadata" {
		t.Errorf("format = %q", format)
	}
	if strings.Join(headers, ",") != "Message-ID,References,Subject" {
		t.Errorf("metadataHeaders = %v", headers)
	}
}

func TestOriginalOfAnUnknownIDAnswersNotFound(t *testing.T) {
	mail := fakeMail(t, Owner, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error":{"message":"Not Found"}}`))
	})
	if _, err := mail.OriginalOf(context.Background(), "ghost"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestAMailboxsAccountIsTheCredentialsAccount(t *testing.T) {
	mail := &Mail{Client: &Client{Credential: Credential{Account: "owner@example.com"}}}
	if mail.Account() != "owner@example.com" {
		t.Errorf("account = %q", mail.Account())
	}
}

func TestOnlyASendGrantOpensASender(t *testing.T) {
	t.Setenv(ClientFileEnv, writeClient(t, clientJSON))
	db := testStore(t)
	if _, err := Save(db, Agent, Credential{RefreshToken: "r", Account: "agent@errata.example",
		Scopes: []string{ScopeGmailReadonly}}); err != nil {
		t.Fatal(err)
	}
	if _, found := OpenMailSender(db, Agent); found {
		t.Error("a read-only grant opened a sender")
	}
	if len(OpenMailSenders(db)) != 0 {
		t.Error("a read-only grant is in the senders set")
	}
	if _, err := Save(db, Owner, Credential{RefreshToken: "r", Account: "owner@example.com",
		Scopes: []string{ScopeGmailSend}}); err != nil {
		t.Fatal(err)
	}
	senders := OpenMailSenders(db)
	if len(senders) != 1 || senders[Owner] == nil || senders[Owner].Identity() != Owner {
		t.Errorf("senders = %v", senders.Which())
	}
}

func TestInsertPutsOneEventOnTheCalendarNamedAndAnswersWithTheLink(t *testing.T) {
	var path string
	var got map[string]any
	calendar := fakeCalendarAs(t, Owner, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		body, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(body, &got)
		_, _ = w.Write([]byte(
			`{"id":"e-1","summary":"JR East sales open",` +
				`"htmlLink":"https://calendar.google.com/event?eid=e-1"}`))
	})
	event, err := calendar.Insert(context.Background(), NewEvent{
		Calendar: "alex@errata.example", Title: "JR East sales open",
		Start: "2026-11-03T20:00:00-05:00", End: "2026-11-03T20:30:00-05:00",
	})
	if err != nil {
		t.Fatal(err)
	}
	if path != "/calendar/v3/calendars/alex@errata.example/events" {
		t.Errorf("path = %s", path)
	}
	if got["summary"] != "JR East sales open" {
		t.Errorf("body = %+v", got)
	}
	start, _ := got["start"].(map[string]any)
	if start["dateTime"] != "2026-11-03T20:00:00-05:00" {
		t.Errorf("start = %+v — the offset written is the offset sent", got["start"])
	}
	if event.ID != "e-1" || event.CalendarID != "alex@errata.example" ||
		event.HTMLLink != "https://calendar.google.com/event?eid=e-1" {
		t.Errorf("event = %+v", event)
	}
	if event.Identity != Owner {
		t.Errorf("identity = %q", event.Identity)
	}
}

func TestInsertWithNoCalendarNamedWritesThePrimaryOne(t *testing.T) {
	var path string
	calendar := fakeCalendarAs(t, Agent, func(w http.ResponseWriter, r *http.Request) {
		path = r.URL.Path
		_, _ = w.Write([]byte(`{"id":"e-2","summary":"x"}`))
	})
	if _, err := calendar.Insert(context.Background(), NewEvent{
		Title: "x", Start: "2026-11-03T20:00:00-05:00", End: "2026-11-03T20:30:00-05:00",
	}); err != nil {
		t.Fatal(err)
	}
	if path != "/calendar/v3/calendars/primary/events" {
		t.Errorf("path = %s", path)
	}
}

func TestAWriteGoogleRefusesSaysWhatGoogleSaid(t *testing.T) {
	calendar := fakeCalendarAs(t, Agent, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"message":"Insufficient Permission"}}`))
	})
	_, err := calendar.Insert(context.Background(), NewEvent{
		Title: "x", Start: "2026-11-03T20:00:00-05:00", End: "2026-11-03T20:30:00-05:00"})
	if err == nil || !strings.Contains(err.Error(), "Insufficient Permission") {
		t.Fatalf("err = %v", err)
	}
}

func TestOnlyAGrantThatCanWriteOpensAWriter(t *testing.T) {
	for _, c := range []struct {
		what   string
		scopes []string
		write  bool
	}{
		{"read-only", []string{ScopeCalendarReadonly, ScopeGmailReadonly}, false},
		{"read and write", []string{ScopeCalendarReadonly, ScopeCalendarEvents,
			ScopeGmailReadonly, ScopeGmailSend}, true},
	} {
		credential := Credential{Scopes: c.scopes}
		if credential.Has(ScopeCalendarEvents) != c.write {
			t.Errorf("%s: the calendar write scope reads as %v", c.what, !c.write)
		}
		if credential.Has(ScopeGmailSend) != c.write {
			t.Errorf("%s: the mail send scope reads as %v", c.what, !c.write)
		}
	}
}
