package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"

	"errata-agent/internal/google"
	"errata-agent/internal/prompts/schema"
)

func draftMail(t *testing.T, drafters google.Mailboxes, args string) schema.MailDraftResult {
	t.Helper()
	var out schema.MailDraftResult
	raw := MailDraftCall(context.Background(), drafters, json.RawMessage(args))
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return out
}

type draftBody struct {
	Message struct {
		Raw      string `json:"raw"`
		ThreadID string `json:"threadId"`
	} `json:"message"`
}

func TestADraftIsSavedToDraftsAndNotSent(t *testing.T) {
	var raw, path string
	drafter := fakeSender(t, google.Owner, "owner@example.com",
		func(w http.ResponseWriter, r *http.Request) {
			path = r.URL.Path
			body, _ := io.ReadAll(r.Body)
			var got draftBody
			if err := json.Unmarshal(body, &got); err != nil {
				t.Fatal(err)
			}
			decoded, err := base64.URLEncoding.DecodeString(got.Message.Raw)
			if err != nil {
				t.Fatal(err)
			}
			raw = string(decoded)
			_, _ = w.Write([]byte(`{"id":"r-1","message":{"id":"m-1","threadId":"t-1"}}`))
		})
	out := draftMail(t, google.Mailboxes{google.Owner: drafter},
		`{"to":"them@example.com","subject":"Hello","body":"line one\nline two"}`)
	if out.Status != schema.StatusOK || out.ID != "r-1" || out.Thread != "t-1" ||
		out.From != "owner@example.com" || out.Subject != "Hello" {
		t.Errorf("out = %+v", out)
	}
	if path != "/gmail/v1/users/me/drafts" {
		t.Errorf("posted to %s, want the drafts collection", path)
	}
	for _, want := range []string{"To: them@example.com\r\n", "Subject: Hello\r\n",
		"\r\n\r\nline one\r\nline two"} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %q in:\n%q", want, raw)
		}
	}
}

func TestAReplyDraftGoesOnTheOriginalsThread(t *testing.T) {
	var got draftBody
	drafter := fakeSender(t, google.Owner, "owner@example.com",
		func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				_, _ = w.Write([]byte(`{"id":"orig-1","threadId":"t-1","payload":{"headers":[
					{"name":"Message-ID","value":"<abc@mail.gmail.com>"},
					{"name":"Subject","value":"Our stay"}]}}`))
			case http.MethodPost:
				body, _ := io.ReadAll(r.Body)
				_ = json.Unmarshal(body, &got)
				_, _ = w.Write([]byte(`{"id":"r-2","message":{"id":"m-2","threadId":"t-1"}}`))
			}
		})
	out := draftMail(t, google.Mailboxes{google.Owner: drafter},
		`{"to":"them@example.com","body":"ok","reply_to":"orig-1"}`)
	if out.Status != schema.StatusOK || out.Subject != "Re: Our stay" || out.Thread != "t-1" {
		t.Errorf("out = %+v", out)
	}
	decoded, _ := base64.URLEncoding.DecodeString(got.Message.Raw)
	if got.Message.ThreadID != "t-1" || !strings.Contains(string(decoded),
		"In-Reply-To: <abc@mail.gmail.com>\r\n") {
		t.Errorf("the draft is not threaded: %q\n%q", got.Message.ThreadID, decoded)
	}
}

func TestADraftWithNoComposeGrantIsRefused(t *testing.T) {
	out := draftMail(t, google.Mailboxes{}, `{"to":"x@example.com","subject":"s","body":"b"}`)
	if out.Status != schema.StatusRefused || out.Reason != schema.ReasonNotOnThisServer ||
		out.Detail != ErrNoMailDrafter {
		t.Errorf("out = %+v", out)
	}
}

func TestOnlyTheAgentSeatIsOfferedDraftsAndOnlyWithADraftGrant(t *testing.T) {
	has := func(seat schema.Seat, offer schema.Offer) bool {
		for _, name := range schema.Names(schema.Offered(seat, offer)) {
			if name == schema.MailDraft {
				return true
			}
		}
		return false
	}
	if !has(schema.Agent, schema.Offer{MailDraft: true}) {
		t.Error("the agent with a compose grant is not offered mail_draft")
	}
	if has(schema.Agent, schema.Offer{Mail: true, MailSend: true}) {
		t.Error("a send grant alone is offered mail_draft")
	}
	if has(schema.Worker, schema.Offer{MailDraft: true}) {
		t.Error("a worker is offered mail_draft")
	}
}
