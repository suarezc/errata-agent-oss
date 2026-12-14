package tools

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"errata-agent/internal/google"
	"errata-agent/internal/prompts/schema"
)

func fakeSender(t *testing.T, identity google.Identity, account string,
	handler func(w http.ResponseWriter, r *http.Request)) *google.Mail {

	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/json")
		if r.URL.Path == "/token" {
			_, _ = w.Write([]byte(`{"access_token":"access-1","expires_in":3600}`))
			return
		}
		handler(w, r)
	}))
	t.Cleanup(server.Close)
	return &google.Mail{Client: &google.Client{
		Identity:   identity,
		Credential: google.Credential{RefreshToken: "refresh-value", Account: account},
		OAuth:      google.OAuthClient{ID: "test-client"},
		TokenURL:   server.URL + "/token", APIBase: server.URL, HTTP: server.Client(),
	}}
}

func sendMail(t *testing.T, senders google.Mailboxes, args string) schema.MailSendResult {
	t.Helper()
	var out schema.MailSendResult
	raw := MailSendCall(context.Background(), senders, json.RawMessage(args))
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return out
}

func decodedRaw(t *testing.T, body []byte) string {
	t.Helper()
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
	return string(decoded)
}

func TestASendWritesToCcSubjectAndBodyWithNoHeaderInjection(t *testing.T) {
	var raw string
	sender := fakeSender(t, google.Owner, "owner@example.com",
		func(w http.ResponseWriter, r *http.Request) {
			body, _ := io.ReadAll(r.Body)
			raw = decodedRaw(t, body)
			_, _ = w.Write([]byte(`{"id":"m-1","threadId":"t-1"}`))
		})
	out := sendMail(t, google.Mailboxes{google.Owner: sender},
		`{"to":"them@example.com\r\nBcc: evil@example.com","cc":"cc@example.com",`+
			`"subject":"Hello","body":"line one\nline two"}`)
	if out.Status != schema.StatusOK || out.From != "owner@example.com" ||
		out.To != "them@example.com Bcc: evil@example.com" || out.Cc != "cc@example.com" ||
		out.Subject != "Hello" || out.ID != "m-1" || out.Thread != "t-1" {
		t.Errorf("out = %+v", out)
	}
	headers, body, _ := strings.Cut(raw, "\r\n\r\n")
	for _, line := range strings.Split(headers, "\r\n") {
		if strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "bcc:") {
			t.Errorf("a header value opened a second header:\n%q", headers)
		}
	}
	if body != "line one\r\nline two" {
		t.Errorf("body = %q, want CRLF line endings", body)
	}
	for _, want := range []string{
		"To: them@example.com Bcc: evil@example.com\r\n",
		"Cc: cc@example.com\r\n",
		"Subject: Hello\r\n",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %q in:\n%q", want, raw)
		}
	}
}

func TestAReplyFetchesTheOriginalAndThreadsOntoIt(t *testing.T) {
	var raw string
	var threadID string
	sender := fakeSender(t, google.Owner, "owner@example.com",
		func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				if !strings.HasSuffix(r.URL.Path, "/orig-1") {
					t.Errorf("fetched the wrong message: %s", r.URL.Path)
				}
				_, _ = w.Write([]byte(`{"id":"orig-1","threadId":"t-1","payload":{"headers":[
					{"name":"Message-ID","value":"<abc@mail.gmail.com>"},
					{"name":"References","value":"<earlier@mail.gmail.com>"},
					{"name":"Subject","value":"Our stay"}]}}`))
			case http.MethodPost:
				body, _ := io.ReadAll(r.Body)
				raw = decodedRaw(t, body)
				var sent struct {
					ThreadID string `json:"threadId"`
				}
				_ = json.Unmarshal(body, &sent)
				threadID = sent.ThreadID
				_, _ = w.Write([]byte(`{"id":"m-2","threadId":"t-1"}`))
			}
		})
	out := sendMail(t, google.Mailboxes{google.Owner: sender},
		`{"to":"them@example.com","body":"ok","reply_to":"orig-1"}`)
	if out.Status != schema.StatusOK || out.Subject != "Re: Our stay" || out.Thread != "t-1" {
		t.Errorf("out = %+v", out)
	}
	if threadID != "t-1" {
		t.Errorf("the send did not carry threadId: %q", threadID)
	}
	for _, want := range []string{
		"In-Reply-To: <abc@mail.gmail.com>\r\n",
		"References: <earlier@mail.gmail.com> <abc@mail.gmail.com>\r\n",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("missing %q in:\n%q", want, raw)
		}
	}
}

func TestAReplySubjectThatAlreadyStartsWithReIsKeptAsIs(t *testing.T) {
	sender := fakeSender(t, google.Owner, "owner@example.com",
		func(w http.ResponseWriter, r *http.Request) {
			switch r.Method {
			case http.MethodGet:
				_, _ = w.Write([]byte(`{"id":"orig-1","threadId":"t-1","payload":{"headers":[
					{"name":"Message-ID","value":"<abc@mail.gmail.com>"},
					{"name":"Subject","value":"Re: Our stay"}]}}`))
			case http.MethodPost:
				_, _ = w.Write([]byte(`{"id":"m-2","threadId":"t-1"}`))
			}
		})
	out := sendMail(t, google.Mailboxes{google.Owner: sender},
		`{"to":"them@example.com","body":"ok","reply_to":"orig-1"}`)
	if out.Subject != "Re: Our stay" {
		t.Errorf("subject = %q", out.Subject)
	}
}

func TestASendWithNoGrantIsRefused(t *testing.T) {
	out := sendMail(t, google.Mailboxes{}, `{"to":"x@example.com","subject":"s","body":"b"}`)
	if out.Status != schema.StatusRefused || out.Reason != schema.ReasonNotOnThisServer {
		t.Errorf("out = %+v", out)
	}
}

func TestASendWithAnEmptyToOrBodyOrSubjectIsRefusedAndNothingIsSent(t *testing.T) {
	sender := fakeSender(t, google.Owner, "owner@example.com",
		func(w http.ResponseWriter, r *http.Request) {
			t.Errorf("%s was sent", r.URL.Path)
		})
	boxes := google.Mailboxes{google.Owner: sender}
	for _, args := range []string{
		`{"to":"","subject":"s","body":"b"}`,
		`{"to":"x@example.com","subject":"s","body":""}`,
		`{"to":"x@example.com","subject":null,"body":"b"}`,
	} {
		out := sendMail(t, boxes, args)
		if out.Status != schema.StatusRefused || out.Reason != schema.ReasonNothingGiven {
			t.Errorf("%s: %+v", args, out)
		}
	}
}

func TestAReplyToAnUnknownMessageIsNotFoundAndNothingIsSent(t *testing.T) {
	sender := fakeSender(t, google.Owner, "owner@example.com",
		func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost {
				t.Errorf("a send went out despite the missing original")
			}
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"message":"Not Found"}}`))
		})
	out := sendMail(t, google.Mailboxes{google.Owner: sender},
		`{"to":"x@example.com","body":"b","reply_to":"ghost"}`)
	if out.Status != schema.StatusNotFound {
		t.Errorf("out = %+v", out)
	}
}

func TestOnlyTheAgentSeatIsOfferedSendAndOnlyWithASendGrant(t *testing.T) {
	has := func(seat schema.Seat, offer schema.Offer) bool {
		for _, name := range schema.Names(schema.Offered(seat, offer)) {
			if name == schema.MailSend {
				return true
			}
		}
		return false
	}
	if !has(schema.Agent, schema.Offer{MailSend: true}) {
		t.Error("the agent with a send grant is not offered mail_send")
	}
	if has(schema.Agent, schema.Offer{Mail: true}) {
		t.Error("a read-only grant is offered mail_send")
	}
	if has(schema.Worker, schema.Offer{Mail: true, MailSend: true}) {
		t.Error("a worker is offered mail_send")
	}
}
