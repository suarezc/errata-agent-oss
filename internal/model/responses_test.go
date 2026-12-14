package model

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

func TestResponsesSendsTheCodexRequestWithTheKey(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) { streamOK(w) })
	provider := NewResponsesProvider("sk-test", url+"/openai/v1/")

	out, err := provider.Complete(context.Background(),
		ModelInput{System: "s", User: "u", Effort: "low"}, "gpt-5.6-luna", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Provider != ResponsesProviderID || !strings.Contains(out.Text, "# Hi") {
		t.Errorf("out = %+v", out)
	}
	call := backend.call(t, 1)
	if got := call.header.Get("Authorization"); got != "Bearer sk-test" {
		t.Errorf("authorization = %q", got)
	}
	if call.header.Get(codexAccountHeader) != "" || call.header.Get("originator") != "" {
		t.Errorf("sent ChatGPT headers: %v", call.header)
	}
	var body codexRequest
	if err := json.Unmarshal([]byte(call.body), &body); err != nil {
		t.Fatal(err)
	}
	if body.Model != "gpt-5.6-luna" || body.Store || !body.Stream ||
		body.Reasoning.Effort != "low" || body.Include[0] != "reasoning.encrypted_content" {
		t.Errorf("body = %+v", body)
	}
}

func TestResponsesPostsToTheBaseURLsResponsesPath(t *testing.T) {
	for base, want := range map[string]string{
		"":                                      "https://api.openai.com/v1/responses",
		"https://x.openai.azure.com/openai/v1":  "https://x.openai.azure.com/openai/v1/responses",
		"https://x.openai.azure.com/openai/v1/": "https://x.openai.azure.com/openai/v1/responses",
	} {
		if got := NewResponsesProvider("k", base).url(); got != want {
			t.Errorf("%q: url = %q, want %q", base, got, want)
		}
	}
}

func TestResponsesStopsOnARefusedKey(t *testing.T) {
	clearEnv(t)
	noRetryPauses(t)
	backend, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		w.WriteHeader(http.StatusUnauthorized)
	})
	_, err := NewResponsesProvider("bad", url).Complete(context.Background(), ModelInput{User: "u"}, "m", nil)
	if err == nil || err.Error() != responsesRefusedMessage {
		t.Errorf("error = %v", err)
	}
	if len(backend.calls) != 1 {
		t.Errorf("calls = %d, want 1", len(backend.calls))
	}
}

func TestResponsesRetriesARateLimit(t *testing.T) {
	clearEnv(t)
	noRetryPauses(t)
	_, url := newCodexBackend(t, func(n int, w http.ResponseWriter) {
		if n == 1 {
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"error":{"code":"rate_limit_exceeded","message":"retry after 1 second"}}`))
			return
		}
		streamOK(w)
	})
	out, err := NewResponsesProvider("k", url).Complete(context.Background(), ModelInput{User: "u"}, "m", nil)
	if err != nil || !strings.Contains(out.Text, "# Hi") {
		t.Errorf("out = %+v, err = %v", out, err)
	}
}

func TestResponsesNamesItselfInItsErrors(t *testing.T) {
	clearEnv(t)
	_, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"The model gpt-x does not exist"}}`))
	})
	_, err := NewResponsesProvider("k", url).Complete(context.Background(), ModelInput{User: "u"}, "gpt-x", nil)
	if err == nil || !strings.HasPrefix(err.Error(), ResponsesProviderID+": 400:") {
		t.Errorf("error = %v", err)
	}
}

func TestTheRegistryBuildsResponsesFromTheKey(t *testing.T) {
	clearEnv(t)
	t.Setenv(EnvProvider, ProviderResponses)
	if _, err := NewRegistry(nil).Get(ProviderResponses); err == nil ||
		!strings.Contains(err.Error(), EnvResponsesKey) {
		t.Errorf("no key: error = %v", err)
	}
	t.Setenv(EnvResponsesKey, "k")
	t.Setenv(EnvResponsesBaseURL, "https://x.openai.azure.com/openai/v1")
	r := NewRegistry(nil)
	if r.Selected() != ProviderResponses || !RunsTools(ProviderResponses) {
		t.Errorf("selected = %q", r.Selected())
	}
	provider, err := r.Get(ProviderResponses)
	if err != nil {
		t.Fatal(err)
	}
	if p := provider.(*ResponsesProvider); p.APIKey != "k" || !strings.Contains(p.url(), "azure") {
		t.Errorf("provider = %+v", p)
	}
	if Label(ProviderResponses) != "Azure OpenAI" || !HasWebSearch(provider) {
		t.Errorf("label = %q", Label(ProviderResponses))
	}
}
