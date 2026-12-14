package runner

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/google"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
)

const webClient = `{"web":{"client_id":"test-client.apps.googleusercontent.com",` +
	`"client_secret":"test-secret","redirect_uris":["https://agent.example/google/callback"]}}`

func (a *accountTools) connect(t *testing.T, arguments string) toolOutput {
	t.Helper()
	out, handled := a.tools.owners(context.Background()).googleConnect(model.FunctionCall{
		ID: "g1", Name: schema.GoogleConnectTool, Arguments: json.RawMessage(arguments),
	})
	if !handled {
		t.Fatal("google_connect was not one of the tools")
	}
	return out
}

func TestConnectingGoogleSendsTheOwnerALinkThatComesBackToThisServer(t *testing.T) {
	t.Setenv(google.ClientFileEnv, "")
	t.Setenv(whatsapp.EnvPublicURL, "https://agent.example")
	a := accountsUnder(t)
	if err := os.WriteFile(filepath.Join(a.store.DataDir(), google.DefaultClientFile),
		[]byte(webClient), 0o600); err != nil {
		t.Fatal(err)
	}
	out := a.connect(t, `{"as":"owner","scopes":["calendar","gmail"],`+
		`"why":"Connect your Google account so I can put events on your calendar."}`)
	if !strings.Contains(out.Output, `"status":"asked"`) {
		t.Fatalf("google_connect answered:\n%s", out.Output)
	}
	lines := strings.Split(out.Asked, "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "Connect your Google account") {
		t.Fatalf("the owner is sent:\n%s", out.Asked)
	}
	link, err := url.Parse(lines[1])
	if err != nil {
		t.Fatal(err)
	}
	query := link.Query()
	if query.Get("redirect_uri") != "https://agent.example"+google.CallbackPath ||
		!strings.Contains(query.Get("scope"), google.ScopeCalendarEvents) ||
		!strings.Contains(query.Get("scope"), google.ScopeGmailSend) {
		t.Errorf("the link asks for %v", query)
	}
	saved, pending := google.PendingConsent(a.store, google.Owner)
	if !pending || saved.State != query.Get("state") || saved.TaskID != a.tools.task.ID ||
		saved.StepID != a.tools.step.ID {
		t.Errorf("the waiting consent = %+v, %v", saved, pending)
	}
	if eventOfType(t, a, EventGoogleAsked)["as"] != "owner" {
		t.Error("the record does not say whose account was asked for")
	}
}

func TestConnectingGoogleWithNoClientOnFileSendsNothing(t *testing.T) {
	t.Setenv(google.ClientFileEnv, "")
	t.Setenv(whatsapp.EnvPublicURL, "https://agent.example")
	a := accountsUnder(t)
	out := a.connect(t, `{"as":"owner","scopes":["calendar"],"why":"x"}`)
	if out.Asked != "" || !strings.Contains(out.Output, ReasonNoClient) {
		t.Errorf("google_connect answered:\n%s (asked %q)", out.Output, out.Asked)
	}
	for _, bad := range []string{`{"as":"alex","scopes":["calendar"],"why":"x"}`,
		`{"as":"owner","scopes":[],"why":"x"}`, `{"as":"owner","scopes":["drive"],"why":"x"}`} {
		if out := a.connect(t, bad); !strings.Contains(out.Output, schema.ReasonBadArguments) {
			t.Errorf("%s answered:\n%s", bad, out.Output)
		}
	}
}
