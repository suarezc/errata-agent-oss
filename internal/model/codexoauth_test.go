package model

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func jwtWith(claims map[string]any) string {
	payload, _ := json.Marshal(claims)
	return "eyJhbGciOiJub25lIn0." +
		base64.RawURLEncoding.EncodeToString(payload) + ".sig"
}

func codexBlob(access, refresh, account string) string {
	return CodexCredentials{AccessToken: access, RefreshToken: refresh, AccountID: account}.JSON()
}

var codexFrames = []string{
	`{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`,
	`{"type":"response.output_text.delta","delta":"<notes>ok</notes>"}`,
	`{"type":"response.output_text.delta","delta":"\n<document>"}`,
	`{"type":"response.reasoning_summary_text.delta","delta":"thinking about it"}`,
	`{"type":"response.output_text.delta","delta":"\n# Hi\n</document>"}`,
	`{"type":"response.output_text.done","text":"…the whole thing again…"}`,
	`{"type":"response.completed","response":{"id":"resp_1","status":"completed","model":"gpt-5.6-luna",` +
		`"usage":{"input_tokens":1200,"output_tokens":48,"input_tokens_details":{"cached_tokens":900}}}}`,
}

type codexBackendCall struct {
	header http.Header
	body   string
}

type codexBackend struct {
	mu    sync.Mutex
	calls []codexBackendCall
	reply func(n int, w http.ResponseWriter)
}

func (b *codexBackend) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	b.mu.Lock()
	b.calls = append(b.calls, codexBackendCall{header: r.Header.Clone(), body: string(body)})
	n := len(b.calls)
	b.mu.Unlock()
	b.reply(n, w)
}

func (b *codexBackend) call(t *testing.T, n int) codexBackendCall {
	t.Helper()
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(b.calls) < n {
		t.Fatalf("wanted call %d, the backend saw %d", n, len(b.calls))
	}
	return b.calls[n-1]
}

func streamOK(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.WriteHeader(http.StatusOK)
	for _, frame := range codexFrames {
		_, _ = w.Write([]byte("data: " + frame + "\n\n"))
	}
}

func newCodexBackend(t *testing.T, reply func(n int, w http.ResponseWriter)) (*codexBackend, string) {
	t.Helper()
	backend := &codexBackend{reply: reply}
	server := httptest.NewServer(backend)
	t.Cleanup(server.Close)
	return backend, server.URL
}

func TestCodexOAuthSendsThePluginsRequestShape(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) { streamOK(w) })
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}

	system := "SYSTEM PROMPT"
	prefix := "THE DESIGN DOCUMENT AND THE SPECIFICATIONS"
	tail := "\nAnd now this one document."
	var streamed []string
	out, err := provider.Complete(context.Background(), ModelInput{
		System:        system,
		User:          prefix + tail,
		CacheBoundary: len(prefix),
	}, "gpt-5.6-luna", func(e StreamEvent) {
		if e.Type == EventText {
			streamed = append(streamed, e.Text)
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	call := backend.call(t, 1)

	for name, want := range map[string]string{
		"Authorization":      "Bearer tok",
		"Chatgpt-Account-Id": "acct-1",
		"Openai-Beta":        "responses=experimental",
		"Originator":         "codex_cli_rs",
		"Accept":             "text/event-stream",
	} {
		if got := call.header.Get(name); got != want {
			t.Errorf("header %s = %q, want %q", name, got, want)
		}
	}
	if call.header.Get("User-Agent") == "" {
		t.Error("no user agent")
	}

	var body codexRequest
	if err := json.Unmarshal([]byte(call.body), &body); err != nil {
		t.Fatal(err)
	}
	if body.Instructions != system {
		t.Errorf("instructions = %q, want the system prompt", body.Instructions)
	}
	if body.Store || !body.Stream {
		t.Errorf("store/stream = %v/%v, want false/true", body.Store, body.Stream)
	}

	if len(body.Include) != 3 || body.Include[0] != "reasoning.encrypted_content" {
		t.Errorf("include = %v", body.Include)
	}
	if len(body.Input) != 1 || body.Input[0].Role != "user" || body.Input[0].Type != "message" {
		t.Fatalf("input = %+v", body.Input)
	}

	parts := body.Input[0].Content
	if len(parts) != 2 || parts[0].Text != prefix || parts[1].Text != tail {
		t.Fatalf("content = %+v", parts)
	}
	if parts[0].Type != "input_text" {
		t.Errorf("part type = %q", parts[0].Type)
	}
	if body.PromptCacheKey == "" {
		t.Error("no prompt_cache_key for a call with a cache boundary")
	}

	if got := call.header.Get("session_id"); got != body.PromptCacheKey {
		t.Errorf("session_id = %q, want %q", got, body.PromptCacheKey)
	}
	if got := call.header.Get("conversation_id"); got != body.PromptCacheKey {
		t.Errorf("conversation_id = %q, want %q", got, body.PromptCacheKey)
	}

	if strings.Contains(body.PromptCacheKey, prefix) {
		t.Error("the cache key carries the prompt")
	}

	want := "<notes>ok</notes>\n<document>\n# Hi\n</document>"
	if out.Text != want {
		t.Errorf("text = %q, want %q", out.Text, want)
	}
	if strings.Join(streamed, "") != want {
		t.Errorf("streamed = %q", strings.Join(streamed, ""))
	}
	if out.Provider != "codex-oauth" || out.Model != "gpt-5.6-luna" {
		t.Errorf("out = %+v", out)
	}
	if out.Usage == nil || out.Usage.InputTokens != 1200 || out.Usage.OutputTokens != 48 ||
		out.Usage.CacheReadTokens != 900 {
		t.Errorf("usage = %+v", out.Usage)
	}
	if out.StopReason != "end_turn" {
		t.Errorf("stop reason = %q", out.StopReason)
	}
}

func TestCodexOAuthWithoutACacheBoundarySendsOnePart(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) { streamOK(w) })
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}

	if _, err := provider.Complete(context.Background(),
		ModelInput{System: "s", User: "one turn"}, "gpt-5.6-luna", nil); err != nil {
		t.Fatal(err)
	}
	var body codexRequest
	if err := json.Unmarshal([]byte(backend.call(t, 1).body), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Input[0].Content) != 1 || body.Input[0].Content[0].Text != "one turn" {
		t.Errorf("content = %+v", body.Input[0].Content)
	}
	if body.PromptCacheKey != "" {
		t.Errorf("prompt_cache_key = %q, want none", body.PromptCacheKey)
	}
	if backend.call(t, 1).header.Get("session_id") != "" {
		t.Error("a session header with no cache key")
	}
}

func TestCodexOAuthSendsAScreenshotAsAnInputImage(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) { streamOK(w) })
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}

	if _, err := provider.Complete(context.Background(),
		ModelInput{System: "s", User: "look", ImageBase64: "QUJD", ImageMIME: "image/png"},
		"gpt-5.6-luna", nil); err != nil {
		t.Fatal(err)
	}
	var body codexRequest
	_ = json.Unmarshal([]byte(backend.call(t, 1).body), &body)
	parts := body.Input[0].Content
	if len(parts) != 2 || parts[0].Type != "input_image" ||
		parts[0].ImageURL != "data:image/png;base64,QUJD" {
		t.Errorf("content = %+v", parts)
	}
}

func TestCodexOAuthSendsAPictureUnderItsOwnType(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) { streamOK(w) })
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}

	if _, err := provider.Complete(context.Background(), ModelInput{
		System: "s",
		Items: []Item{
			ImageItem("here is the bill", "QUJD", "image/jpeg", "channel/media/m1.jpg"),
		},
	}, "gpt-5.6-luna", nil); err != nil {
		t.Fatal(err)
	}
	var body codexRequest
	_ = json.Unmarshal([]byte(backend.call(t, 1).body), &body)
	parts := body.Input[0].Content
	if len(parts) != 2 || parts[0].Type != "input_image" ||
		parts[0].ImageURL != "data:image/jpeg;base64,QUJD" {
		t.Errorf("content = %+v", parts)
	}
}

func TestCodexOAuthAsksForTheHostedWebSearch(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) { streamOK(w) })
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}

	if _, err := provider.Complete(context.Background(),
		ModelInput{System: "s", User: "who buys wildfire data", WebSearch: true},
		"gpt-5.6-luna", nil); err != nil {
		t.Fatal(err)
	}
	var searching codexRequest
	if err := json.Unmarshal([]byte(backend.call(t, 1).body), &searching); err != nil {
		t.Fatal(err)
	}
	if len(searching.Tools) != 1 || searching.Tools[0].Type != "web_search" {
		t.Errorf("tools = %+v, want one web_search", searching.Tools)
	}

	if _, err := provider.Complete(context.Background(),
		ModelInput{System: "s", User: "no search please"}, "gpt-5.6-luna", nil); err != nil {
		t.Fatal(err)
	}
	var plain codexRequest
	if err := json.Unmarshal([]byte(backend.call(t, 2).body), &plain); err != nil {
		t.Fatal(err)
	}
	if len(plain.Tools) != 0 {
		t.Errorf("an ordinary call carries tools = %+v", plain.Tools)
	}
	if strings.Contains(backend.call(t, 2).body, `"tools"`) {
		t.Errorf("the ordinary call's body names tools at all: %s", backend.call(t, 2).body)
	}

	t.Setenv(EnvCodexWebSearchTool, "web_search_preview")
	if _, err := provider.Complete(context.Background(),
		ModelInput{System: "s", User: "again", WebSearch: true}, "gpt-5.6-luna", nil); err != nil {
		t.Fatal(err)
	}
	var renamed codexRequest
	if err := json.Unmarshal([]byte(backend.call(t, 3).body), &renamed); err != nil {
		t.Fatal(err)
	}
	if len(renamed.Tools) != 1 || renamed.Tools[0].Type != "web_search_preview" {
		t.Errorf("tools = %+v", renamed.Tools)
	}
}

func TestCodexOAuthLimitsTheHostedWebSearchToTheDomainsGiven(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) { streamOK(w) })
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}
	if _, err := provider.Complete(context.Background(), ModelInput{System: "s", User: "parking?",
		WebSearch: true, WebDomains: []string{"acme.example", "docs.acme.example"}}, "gpt-5.6-luna", nil); err != nil {
		t.Fatal(err)
	}
	body := backend.call(t, 1).body
	if !strings.Contains(body, `{"type":"web_search","filters":{"allowed_domains":["acme.example","docs.acme.example"]}}`) {
		t.Errorf("the request's web_search does not name the domains: %s", body)
	}
}

func TestOnlyTheWebSearchToolTakesADomainList(t *testing.T) {
	clearEnv(t)
	provider := &CodexOAuthProvider{}
	if err := DomainFilter(provider); err != nil {
		t.Fatalf("web_search: %v", err)
	}
	t.Setenv(EnvCodexWebSearchTool, "web_search_preview")
	if err := DomainFilter(provider); err == nil || !strings.Contains(err.Error(), "web_search_preview") {
		t.Fatalf("web_search_preview: %v", err)
	}
	if err := DomainFilter(NewOpenAICompatibleProvider("k", "https://openrouter.ai/api/v1")); err == nil {
		t.Fatal("OpenRouter's web plugin was taken to take a domain list")
	}
}

func TestOpenRouterLeavesTheWebPluginOffForALimitedSearch(t *testing.T) {
	p := NewOpenAICompatibleProvider("k", "https://openrouter.ai/api/v1")
	if !p.isOpenRouter() {
		t.Skip("the provider is not OpenRouter at that address")
	}
	if req := p.BuildOpenAIRequest(ModelInput{User: "u", WebSearch: true}, "m"); len(req.Plugins) != 1 {
		t.Fatalf("a whole-web search has plugins %+v", req.Plugins)
	}
	if req := p.BuildOpenAIRequest(ModelInput{User: "u", WebSearch: true, WebDomains: []string{"acme.example"}}, "m"); len(req.Plugins) != 0 {
		t.Fatalf("a limited search has plugins %+v", req.Plugins)
	}
}

func authStub(t *testing.T, refreshed CodexCredentials) (*string, string) {
	t.Helper()
	var seen string
	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "refresh_token" ||
			r.Form.Get("client_id") != CodexOAuthClientID {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		seen = r.Form.Get("refresh_token")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  refreshed.AccessToken,
			"refresh_token": refreshed.RefreshToken,
			"id_token":      refreshed.IDToken,
			"expires_in":    3600,
		})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return &seen, server.URL
}

func TestCodexOAuthRefreshesOnceAndRetries(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(n int, w http.ResponseWriter) {
		if n == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"token expired","type":"invalid_request_error"}}`))
			return
		}
		streamOK(w)
	})
	idToken := jwtWith(map[string]any{
		"https://api.openai.com/auth": map[string]any{"chatgpt_account_id": "acct-2"},
	})
	sentRefresh, authURL := authStub(t, CodexCredentials{
		AccessToken: "fresh", RefreshToken: "refresh-2", IDToken: idToken,
	})

	var saved []CodexCredentials
	provider := &CodexOAuthProvider{
		BackendURL: url,
		AuthIssuer: authURL,
		Save: func(c CodexCredentials) error {
			saved = append(saved, c)
			return nil
		},
	}
	provider.creds = CodexCredentials{AccessToken: "stale", RefreshToken: "refresh-1", AccountID: "acct-1"}

	out, err := provider.Complete(context.Background(),
		ModelInput{System: "s", User: "u"}, "gpt-5.6-luna", nil)
	if err != nil {
		t.Fatal(err)
	}
	if out.Text == "" {
		t.Error("the retry returned nothing")
	}
	if *sentRefresh != "refresh-1" {
		t.Errorf("refreshed with %q, want the stored refresh token", *sentRefresh)
	}

	retry := backend.call(t, 2)
	if got := retry.header.Get("Authorization"); got != "Bearer fresh" {
		t.Errorf("retry authorization = %q", got)
	}
	if got := retry.header.Get("Chatgpt-Account-Id"); got != "acct-2" {
		t.Errorf("retry account id = %q, want the one in the fresh id token", got)
	}

	if len(saved) != 1 || saved[0].AccessToken != "fresh" || saved[0].RefreshToken != "refresh-2" {
		t.Errorf("saved = %+v", saved)
	}
	if provider.Credentials().AccessToken != "fresh" {
		t.Error("the provider is still holding the stale token")
	}
}

func TestASharedSignInIsReadAgainAndNeverRefreshed(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(n int, w http.ResponseWriter) {
		if n == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":{"message":"token expired","type":"invalid_request_error"}}`))
			return
		}
		streamOK(w)
	})
	sentRefresh, authURL := authStub(t, CodexCredentials{AccessToken: "refreshed", RefreshToken: "r-3"})
	held := `{"access_token":"stale","refresh_token":"r-1"}`
	provider := &CodexOAuthProvider{BackendURL: url, AuthIssuer: authURL,
		Reload: func() (string, bool) { return held, true }}
	provider.creds = CodexCredentials{AccessToken: "stale", RefreshToken: "r-1"}
	held = `{"access_token":"current","refresh_token":"r-2","account_id":"acct-1"}`

	if _, err := provider.Complete(context.Background(),
		ModelInput{System: "s", User: "u"}, "gpt-5.6-luna", nil); err != nil {
		t.Fatal(err)
	}
	if got := backend.call(t, 2).header.Get("Authorization"); got != "Bearer current" {
		t.Errorf("retry authorization = %q, want the holder's current token", got)
	}
	if *sentRefresh != "" {
		t.Errorf("the reader refreshed with %q", *sentRefresh)
	}
}

func TestASharedSignInThatHasNotChangedIsSpent(t *testing.T) {
	clearEnv(t)
	_, url := newCodexBackend(t, func(n int, w http.ResponseWriter) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"token expired","type":"invalid_request_error"}}`))
	})
	sentRefresh, authURL := authStub(t, CodexCredentials{AccessToken: "refreshed", RefreshToken: "r-3"})
	provider := &CodexOAuthProvider{BackendURL: url, AuthIssuer: authURL,
		Reload: func() (string, bool) {
			return `{"access_token":"stale","refresh_token":"r-1","account_id":"acct-1"}`, true
		}}
	provider.creds = CodexCredentials{AccessToken: "stale", RefreshToken: "r-1"}

	_, err := provider.Complete(context.Background(), ModelInput{System: "s", User: "u"}, "gpt-5.6-luna", nil)
	if err == nil || err.Error() != codexSignedOutMessage {
		t.Fatalf("err = %v, want the signed-out message", err)
	}
	if *sentRefresh != "" {
		t.Errorf("the reader refreshed with %q", *sentRefresh)
	}
}

func TestCodexOAuthSaysWhenTheSignInIsSpent(t *testing.T) {
	clearEnv(t)
	_, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":{"message":"invalid token"}}`))
	})

	auth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
	}))
	t.Cleanup(auth.Close)

	provider := &CodexOAuthProvider{BackendURL: url, AuthIssuer: auth.URL}
	provider.creds = CodexCredentials{AccessToken: "stale", RefreshToken: "r", AccountID: "a"}

	_, err := provider.Complete(context.Background(), ModelInput{User: "u"}, "gpt-5.6-luna", nil)
	if err == nil || err.Error() != codexSignedOutMessage {
		t.Errorf("error = %v, want %q", err, codexSignedOutMessage)
	}

	_, authURL := authStub(t, CodexCredentials{AccessToken: "fresh", RefreshToken: "r2"})
	provider = &CodexOAuthProvider{BackendURL: url, AuthIssuer: authURL}
	provider.creds = CodexCredentials{AccessToken: "stale", RefreshToken: "r", AccountID: "a"}
	if _, err := provider.Complete(context.Background(),
		ModelInput{User: "u"}, "gpt-5.6-luna", nil); err == nil || err.Error() != codexSignedOutMessage {
		t.Errorf("error = %v, want %q", err, codexSignedOutMessage)
	}
}

func TestCodexOAuthRepeatsTheQuotaMessageVerbatim(t *testing.T) {
	clearEnv(t)
	quota := "You've hit your usage limit for GPT-5.6 Sol. Your limit resets 3:15 PM."
	body, _ := json.Marshal(map[string]any{
		"error": map[string]any{"message": quota, "type": "usage_limit_reached"},
	})
	for _, status := range []int{http.StatusTooManyRequests, http.StatusNotFound} {
		_, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
			w.WriteHeader(status)
			_, _ = w.Write(body)
		})
		provider := &CodexOAuthProvider{BackendURL: url}
		provider.creds = CodexCredentials{AccessToken: "t", AccountID: "a"}
		_, err := provider.Complete(context.Background(), ModelInput{User: "u"}, "gpt-5.6-luna", nil)
		if err == nil || err.Error() != quota {
			t.Errorf("%d: error = %v, want the backend's own words", status, err)
		}
	}
}

func noRetryPauses(t *testing.T) {
	t.Helper()
	was := retryPauses
	retryPauses = []time.Duration{0, 0, 0}
	t.Cleanup(func() { retryPauses = was })
}

func TestCodexOAuthKeepsTryingWhileTheBackendBreaks(t *testing.T) {
	clearEnv(t)
	noRetryPauses(t)

	calls := 0
	_, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		calls++
		if calls <= 2 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = w.Write([]byte("upstream is down"))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"hello\"}\n\n" +
			"data: {\"type\":\"response.completed\",\"response\":{\"output\":[]}}\n\n"))
	})
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "t", AccountID: "a"}
	out, err := provider.Complete(context.Background(), ModelInput{User: "u"}, "gpt-5.6-luna", nil)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 || !strings.Contains(out.Text, "hello") {
		t.Errorf("calls = %d, out = %+v", calls, out)
	}

	calls = 0
	_, url = newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("no capacity"))
	})
	provider = &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "t", AccountID: "a"}
	_, err = provider.Complete(context.Background(), ModelInput{User: "u"}, "gpt-5.6-luna", nil)
	if err == nil || !strings.Contains(err.Error(), "503") {
		t.Fatalf("err = %v, want the 503", err)
	}
	if calls != 4 {
		t.Errorf("calls = %d (want 4: the first try and three more)", calls)
	}
}

func TestACompletedResponseWithNothingInItIsAnEmptyReply(t *testing.T) {
	clearEnv(t)
	noRetryPauses(t)
	calls := 0
	_, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"type":"response.completed",` +
			`"response":{"output":[],"usage":{"input_tokens":12,"output_tokens":0}}}` + "\n\n"))
	})
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "t", AccountID: "a"}
	out, err := provider.Complete(context.Background(), ModelInput{User: "u"}, "gpt-5.6-luna", nil)
	if err != nil {
		t.Fatalf("an empty ending was read as a failure: %v", err)
	}
	if strings.TrimSpace(out.Text) != "" || len(out.Calls) != 0 {
		t.Errorf("out = %+v, want an empty reply", out)
	}
	if out.StopReason != "end_turn" {
		t.Errorf("stop reason = %q", out.StopReason)
	}
	if out.Usage == nil || out.Usage.InputTokens != 12 {
		t.Errorf("usage = %+v — an empty reply still costs what it cost", out.Usage)
	}
	if calls != 1 {
		t.Errorf("calls = %d — an ending was retried", calls)
	}
}

func TestAStreamThatNeverCompletedIsStillABadGateway(t *testing.T) {
	clearEnv(t)
	noRetryPauses(t)
	calls := 0
	_, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte(`data: {"type":"response.output_text.delta","delta":"half a "}` +
			"\n\n"))
	})
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "t", AccountID: "a"}
	_, err := provider.Complete(context.Background(), ModelInput{User: "u"}, "gpt-5.6-luna", nil)
	if err == nil || !strings.Contains(err.Error(), "ended without a reply") {
		t.Fatalf("err = %v", err)
	}
	if calls != 4 {
		t.Errorf("calls = %d — a lost reply is retried like any 502", calls)
	}
}

func TestCodexOAuthDoesNotRetryARefusalAboutTheRequest(t *testing.T) {
	clearEnv(t)
	calls := 0
	_, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		calls++
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":{"message":"unknown model"}}`))
	})
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "t", AccountID: "a"}

	_, err := provider.Complete(context.Background(), ModelInput{User: "u"}, "gpt-5.6-luna", nil)
	if err == nil || !strings.Contains(err.Error(), "unknown model") {
		t.Errorf("error = %v", err)
	}
	if calls != 1 {
		t.Errorf("calls = %d — a bad request was retried rather than reported", calls)
	}
}

func TestCodexOAuthSurfacesTheBackendsComplaint(t *testing.T) {
	clearEnv(t)
	noRetryPauses(t)
	_, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("no capacity"))
	})
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "t", AccountID: "a"}
	_, err := provider.Complete(context.Background(), ModelInput{User: "u"}, "gpt-5.6-luna", nil)
	if err == nil || !strings.Contains(err.Error(), "no capacity") {
		t.Errorf("error = %v, want the backend's complaint", err)
	}
}

func TestCodexOAuthModelResolution(t *testing.T) {
	clearEnv(t)
	if !OffersCodexOAuthModel("gpt-5.6-sol") {
		t.Error("the sign-in does not offer its own frontier model")
	}
	if OffersCodexOAuthModel("claude-opus-5") {
		t.Error("the sign-in claims somebody else's model")
	}
	provider := &CodexOAuthProvider{}
	models, err := provider.ListModels(context.Background())
	if err != nil || len(models) != len(CodexOAuthModels) || models[0] != "gpt-5.6-sol" {
		t.Errorf("models = %v, %v", models, err)
	}
}

func TestParseCodexCredentialsTakesWhatAPersonWouldPaste(t *testing.T) {
	accountJWT := jwtWith(map[string]any{"chatgpt_account_id": "acct-jwt"})
	orgJWT := jwtWith(map[string]any{"organizations": []map[string]string{{"id": "org-1"}}})

	for name, tc := range map[string]struct {
		blob    string
		access  string
		refresh string
		account string
	}{
		"a JSON object": {
			blob:    `{"access_token":"a","refresh_token":"r","account_id":"acct-1"}`,
			access:  "a",
			refresh: "r",
			account: "acct-1",
		},
		"a JSON object with the tokens nested": {
			blob:    `{"tokens":{"access_token":"a","refresh_token":"r","account_id":"acct-1"},"last_refresh":"x"}`,
			access:  "a",
			refresh: "r",
			account: "acct-1",
		},
		"the fields, one per line": {
			blob:    "access_token = a\nrefresh_token = r\naccount_id = acct-1\n",
			access:  "a",
			refresh: "r",
			account: "acct-1",
		},
		"the fields with colons and quotes": {
			blob:    "\"access_token\": \"a\",\n\"refresh_token\": \"r\",\n\"account_id\": \"acct-1\"",
			access:  "a",
			refresh: "r",
			account: "acct-1",
		},
		"a bare access token that names its own account": {
			blob:    accountJWT,
			access:  accountJWT,
			account: "acct-jwt",
		},
		"an id token whose account is under the namespaced claim": {
			blob: fmt.Sprintf(`{"access_token":"a","id_token":%q}`,
				jwtWith(map[string]any{
					"https://api.openai.com/auth": map[string]any{"chatgpt_account_id": "acct-ns"},
				})),
			access:  "a",
			account: "acct-ns",
		},
		"an organization id as the last resort": {
			blob:    fmt.Sprintf(`{"access_token":%q}`, orgJWT),
			access:  orgJWT,
			account: "org-1",
		},
	} {
		t.Run(name, func(t *testing.T) {
			creds, err := ParseCodexCredentials(tc.blob)
			if err != nil {
				t.Fatal(err)
			}
			if creds.AccessToken != tc.access || creds.RefreshToken != tc.refresh ||
				creds.AccountID != tc.account {
				t.Errorf("credentials = %+v", creds)
			}
			if !creds.Complete() {
				t.Error("the credential is not complete")
			}

			again, err := ParseCodexCredentials(creds.JSON())
			if err != nil || again.AccessToken != creds.AccessToken ||
				again.AccountID != creds.AccountID || again.RefreshToken != creds.RefreshToken {
				t.Errorf("round trip = %+v, %v", again, err)
			}
		})
	}
}

func TestParseCodexCredentialsRefusesWhatItCannotUse(t *testing.T) {
	for name, blob := range map[string]string{
		"nothing":                "   ",
		"broken JSON":            `{"access_token": `,
		"no access token":        `{"refresh_token":"r","account_id":"a"}`,
		"no account id anywhere": `{"access_token":"not-a-jwt","refresh_token":"r"}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseCodexCredentials(blob); err == nil {
				t.Error("accepted")
			}
		})
	}
}

func TestCodexProviderRefusesToStartWithoutASignIn(t *testing.T) {
	_, err := NewCodexOAuthProvider("")
	if err == nil || !strings.Contains(err.Error(), CodexOAuthProviderID) {
		t.Errorf("error = %v, want the missing-key message", err)
	}
}

func TestCodexDeviceLoginStartsPollsAndFinishes(t *testing.T) {
	polls := 0
	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/accounts/deviceauth/usercode", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["client_id"] != CodexOAuthClientID {
			w.WriteHeader(http.StatusBadRequest)
			return
		}

		_, _ = w.Write([]byte(`{"device_auth_id":"dev-1","user_code":"ABCD-EFGH","interval":"5","expires_in":"900"}`))
	})
	mux.HandleFunc("POST /api/accounts/deviceauth/token", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["device_auth_id"] != "dev-1" || body["user_code"] != "ABCD-EFGH" {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		polls++
		if polls < 2 {

			w.WriteHeader(http.StatusForbidden)
			return
		}
		_, _ = w.Write([]byte(`{"authorization_code":"code-1","code_verifier":"verifier-1"}`))
	})
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		for name, want := range map[string]string{
			"grant_type":    "authorization_code",
			"code":          "code-1",
			"client_id":     CodexOAuthClientID,
			"code_verifier": "verifier-1",
		} {
			if r.Form.Get(name) != want {
				w.WriteHeader(http.StatusBadRequest)
				return
			}
		}
		if !strings.HasSuffix(r.Form.Get("redirect_uri"), "/deviceauth/callback") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token":  "access-1",
			"refresh_token": "refresh-1",
			"id_token":      jwtWith(map[string]any{"chatgpt_account_id": "acct-device"}),
			"expires_in":    3600,
		})
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)

	login, err := StartCodexDeviceLogin(context.Background(), nil, server.URL)
	if err != nil {
		t.Fatal(err)
	}
	if login.UserCode != "ABCD-EFGH" || login.DeviceAuthID != "dev-1" {
		t.Fatalf("login = %+v", login)
	}
	if login.IntervalSeconds != 5 || login.ExpiresInSeconds != 900 {
		t.Errorf("login = %+v", login)
	}
	if !strings.HasSuffix(login.VerificationURL, "/codex/device") {
		t.Errorf("verification url = %q", login.VerificationURL)
	}

	creds, pending, err := PollCodexDeviceLogin(context.Background(), nil, server.URL, login)
	if err != nil || !pending {
		t.Fatalf("first poll = %+v, %v, %v", creds, pending, err)
	}

	creds, pending, err = PollCodexDeviceLogin(context.Background(), nil, server.URL, login)
	if err != nil || pending {
		t.Fatalf("second poll = %+v, %v, %v", creds, pending, err)
	}
	if creds.AccessToken != "access-1" || creds.RefreshToken != "refresh-1" ||
		creds.AccountID != "acct-device" {
		t.Errorf("credentials = %+v", creds)
	}
	if creds.ExpiresAt == 0 {
		t.Error("no expiry recorded")
	}
}

func TestCodexDeviceLoginReportsAFailingHost(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("nope"))
	}))
	t.Cleanup(server.Close)
	if _, err := StartCodexDeviceLogin(context.Background(), nil, server.URL); err == nil {
		t.Error("a broken auth host looked like a login")
	}
}

func TestRefreshCodexCredentialsNeedsARefreshToken(t *testing.T) {
	_, err := RefreshCodexCredentials(context.Background(), nil, "",
		CodexCredentials{AccessToken: "a", AccountID: "b"})
	if err == nil || !strings.Contains(err.Error(), "refresh token") {
		t.Errorf("error = %v", err)
	}
}

func TestCodexOAuthNeverSendsACallOutputWithoutAnOutput(t *testing.T) {
	items, _ := codexInputItems(ModelInput{
		User: "the brief",
		Items: []Item{
			CallItem(FunctionCall{ID: "replay_1", Name: "web", Arguments: []byte(`{"query":""}`)}),
			OutputItem("replay_1", ""),
		},
	})
	var outputs []codexInputItem
	for _, item := range items {
		if item.Type == "function_call_output" {
			outputs = append(outputs, item)
		}
	}
	if len(outputs) != 1 {
		t.Fatalf("function_call_output items = %d, want 1", len(outputs))
	}
	if strings.TrimSpace(outputs[0].Output) == "" {
		t.Fatal("a function_call_output went out with no output")
	}
}

func citeSpan(refs ...string) string {
	return string(citationOpen) + strings.Join(refs, string(citationSep)) + string(citationClose)
}

func TestCitationSpansComeOutOfTheText(t *testing.T) {
	for _, c := range []struct {
		name string
		in   string
		want string
	}{
		{
			"mid-sentence",
			"The cafe opens at eight" + citeSpan("turn0search0", "turn0search2") + " on weekdays.",
			"The cafe opens at eight on weekdays.",
		},
		{
			"a forecast ref",
			"Rain on Thursday." + citeSpan("turn0forecast0"),
			"Rain on Thursday.",
		},
		{
			"a lone opener and a lone separator",
			"one" + string(citationOpen) + "two" + string(citationSep) + "three",
			"onetwothree",
		},
		{
			"nothing to take out",
			"The cafe opens at eight on weekdays.",
			"The cafe opens at eight on weekdays.",
		},
		{
			"empty",
			"",
			"",
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := stripCitations(c.in); got != c.want {
				t.Errorf("stripCitations(%q) = %q, want %q", c.in, got, c.want)
			}
		})
	}
}

func TestASpanHoldingAQuoteKeepsItsText(t *testing.T) {
	in := `{"query":"lisbon` + citeSpan(`hotels","limit":3`) + `"}`
	got := stripCitations(in)
	want := `{"query":"lisbonhotels","limit":3"}`
	if got != want {
		t.Errorf("stripCitations = %q, want %q", got, want)
	}
	if strings.ContainsAny(got, citationMarkers) {
		t.Errorf("a marker is still in %q", got)
	}
}

func TestTextWithNoMarkerIsNotRebuilt(t *testing.T) {
	in := "a plain reply with no markers in it at all"
	if got := stripCitations(in); got != in {
		t.Errorf("stripCitations = %q, want the input", got)
	}
}

func TestAFunctionCallsArgumentsArriveWithoutMarkers(t *testing.T) {
	arguments := `{"query":"lisbon hotels` + citeSpan("turn0search0", "turn0search2") + `"}`
	item, err := json.Marshal(map[string]any{
		"type":      "function_call",
		"call_id":   "call_1",
		"name":      "web",
		"arguments": arguments,
	})
	if err != nil {
		t.Fatal(err)
	}
	var out ModelOutput
	out.readOutputItem(item)
	if len(out.Calls) != 1 {
		t.Fatalf("calls = %d, want 1", len(out.Calls))
	}
	got := string(out.Calls[0].Arguments)
	if strings.ContainsAny(got, citationMarkers) {
		t.Errorf("the arguments carry a citation marker: %q", got)
	}
	var args struct {
		Query string `json:"query"`
	}
	if err := json.Unmarshal(out.Calls[0].Arguments, &args); err != nil {
		t.Fatalf("the arguments no longer parse: %v (%q)", err, got)
	}
	if args.Query != "lisbon hotels" {
		t.Errorf("query = %q, want the query without the span", args.Query)
	}
}

func TestAStreamedAnswerArrivesWithoutMarkers(t *testing.T) {
	frames := hostedFrames(`{"type":"search","query":"conrad suite rate"}`)
	frames[1] = `{"type":"response.output_text.delta","delta":"The suite is £420` +
		string(citationOpen) + `turn0search0` + string(citationSep) + `turn0search1` +
		string(citationClose) + `."}`
	out := searching(t, frames)
	if out.Text != "The suite is £420." {
		t.Errorf("text = %q, want the answer without the span", out.Text)
	}
	if len(out.Searches) != 1 || len(out.Searches[0].Cited) != 2 {
		t.Errorf("searches = %+v, want the two citations filed as they were", out.Searches)
	}
}

func summaryFrames(summary string) []string {
	item := `{"type":"reasoning","id":"rs_1","encrypted_content":"opaque"` + summary + `}`
	return []string{
		`{"type":"response.output_item.done","item":` + item + `}`,
		`{"type":"response.output_text.delta","delta":"here it is"}`,
		`{"type":"response.completed","response":{"id":"resp_1","status":"completed",` +
			`"model":"gpt-5.6-luna"}}`,
	}
}

func streaming(t *testing.T, frames []string) *CodexOAuthProvider {
	t.Helper()
	clearEnv(t)
	noRetryPauses(t)
	_, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, frame := range frames {
			_, _ = w.Write([]byte("data: " + frame + "\n\n"))
		}
	})
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "t", AccountID: "a"}
	return provider
}

func TestTheReasoningSummaryIsReadAndTheItemIsStillCarried(t *testing.T) {
	provider := streaming(t, summaryFrames(`,"summary":[`+
		`{"type":"summary_text","text":"**Reading the page** I looked for the hours."},`+
		`{"type":"summary_text","text":"**Answering** they close at six."}]`))
	out, err := provider.Complete(context.Background(), ModelInput{User: "u"}, "gpt-5.6-luna", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"**Reading the page** I looked for the hours.",
		"**Answering** they close at six.",
	}
	if len(out.Reasoning) != 2 || out.Reasoning[0] != want[0] || out.Reasoning[1] != want[1] {
		t.Errorf("reasoning = %q, want both parts in order", out.Reasoning)
	}

	if len(out.Carry) != 1 {
		t.Fatalf("carry = %d items, want the reasoning item", len(out.Carry))
	}
	if !strings.Contains(string(out.Carry[0]), `"encrypted_content":"opaque"`) {
		t.Errorf("the carried item lost its thinking: %s", out.Carry[0])
	}
	if !strings.Contains(string(out.Carry[0]), "summary_text") {
		t.Errorf("the carried item lost its summary: %s", out.Carry[0])
	}
}

func TestAReplyWithNoSummaryCarriesNoReasoning(t *testing.T) {
	provider := streaming(t, summaryFrames(""))
	out, err := provider.Complete(context.Background(), ModelInput{User: "u"}, "gpt-5.6-luna", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(out.Reasoning) != 0 {
		t.Errorf("reasoning = %q, want none", out.Reasoning)
	}
	if len(out.Carry) != 1 {
		t.Errorf("carry = %d items, want the reasoning item", len(out.Carry))
	}
	if strings.TrimSpace(out.Text) != "here it is" {
		t.Errorf("text = %q", out.Text)
	}
}

func TestAStreamedSummaryIsReadOffItsOwnFrames(t *testing.T) {
	provider := streaming(t, []string{
		`{"type":"response.reasoning_summary_text.delta","delta":"**Reading** "}`,
		`{"type":"response.reasoning_summary_text.delta","delta":"the page."}`,
		`{"type":"response.reasoning_summary_text.done","text":"**Reading** the page."}`,
		`{"type":"response.reasoning_summary_text.delta","delta":"**Answering** now."}`,
		`{"type":"response.reasoning_summary_text.done"}`,
		`{"type":"response.output_item.done","item":{"type":"reasoning","id":"rs_1",` +
			`"encrypted_content":"opaque"}}`,
		`{"type":"response.completed","response":{"id":"resp_1","status":"completed"}}`,
	})
	out, err := provider.Complete(context.Background(), ModelInput{User: "u"}, "gpt-5.6-luna", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"**Reading** the page.", "**Answering** now."}
	if len(out.Reasoning) != 2 || out.Reasoning[0] != want[0] || out.Reasoning[1] != want[1] {
		t.Errorf("reasoning = %q, want %q", out.Reasoning, want)
	}
}

func TestTheRequestAsksForAReasoningSummary(t *testing.T) {
	clearEnv(t)
	body := BuildCodexOAuthRequest(ModelInput{User: "u", Effort: "high"}, "gpt-5.6-luna")
	if body.Reasoning.Summary != "auto" {
		t.Errorf("reasoning = %+v, want a summary asked for", body.Reasoning)
	}
	if body.Reasoning.Effort != "high" {
		t.Errorf("effort = %q — the summary displaced it", body.Reasoning.Effort)
	}
}

func TestCodexOAuthKeysTwoTurnsOfOneThreadTheSame(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) { streamOK(w) })
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}

	head := "What fell out of this window, oldest first:\n" +
		"- 2026-09-16T09:00:00.000Z book the table\n- you said: booked."
	call := FunctionCall{ID: "c1", Name: "browser_navigate", Arguments: []byte(`{"url":"https://x"}`)}
	thread := []Item{
		UserItem(head),
		UserItem("<message>\nand the one after that\n</message>"),
		CallItem(call),
		OutputItem("c1", "### Result\nnavigated."),
		AssistantItem("done."),
	}

	boundary := len(head)

	sent := 0
	turn := func(state string, extra ...Item) codexRequest {
		items := append(append([]Item(nil), thread...), extra...)
		items = append(items, UserItem("<state>\n"+state+"\n</state>"))
		_, err := provider.Complete(context.Background(), ModelInput{
			System: "SYSTEM PROMPT", Items: items, CacheBoundary: boundary,
		}, "gpt-5.6-luna", nil)
		if err != nil {
			t.Fatal(err)
		}
		sent++
		var body codexRequest
		if err := json.Unmarshal([]byte(backend.call(t, sent).body), &body); err != nil {
			t.Fatal(err)
		}
		return body
	}

	one := turn("turn 1")
	if one.PromptCacheKey == "" {
		t.Fatal("no prompt_cache_key on a multi-turn request")
	}
	first := backend.call(t, 1)
	if got := first.header.Get("session_id"); got != one.PromptCacheKey {
		t.Errorf("session_id = %q, want %q", got, one.PromptCacheKey)
	}
	if got := first.header.Get("conversation_id"); got != one.PromptCacheKey {
		t.Errorf("conversation_id = %q, want %q", got, one.PromptCacheKey)
	}

	if parts := one.Input[0].Content; len(parts) != 1 || parts[0].Text != head {
		t.Fatalf("the head went as %+v, want one whole part", parts)
	}
	if strings.Contains(one.PromptCacheKey, "book the table") {
		t.Error("the cache key carries the prompt")
	}

	two := turn("turn 2, and everything that changed with it",
		UserItem("<message>\nsomething else entirely\n</message>"),
		AssistantItem("on it."))
	if two.PromptCacheKey != one.PromptCacheKey {
		t.Errorf("the key rotated between two turns of one thread: %q then %q",
			one.PromptCacheKey, two.PromptCacheKey)
	}
	if len(two.Input) <= len(one.Input) {
		t.Fatal("the second turn sent the same items, so nothing was proved")
	}

	if _, err := provider.Complete(context.Background(), ModelInput{
		System: "SYSTEM PROMPT, AMENDED", Items: []Item{UserItem(head)}, CacheBoundary: boundary,
	}, "gpt-5.6-luna", nil); err != nil {
		t.Fatal(err)
	}
	var third codexRequest
	if err := json.Unmarshal([]byte(backend.call(t, 3).body), &third); err != nil {
		t.Fatal(err)
	}
	if third.PromptCacheKey == one.PromptCacheKey {
		t.Error("a changed system prompt left the cache key alone")
	}
}

func TestUsageCountsCachedReadsOnce(t *testing.T) {

	usage := &Usage{InputTokens: 100000, OutputTokens: 500, CacheReadTokens: 99000}
	if got := usage.Tokens(); got != 100500 {
		t.Errorf("Tokens() = %d, want 100500 (input already holds the cached reads)", got)
	}

	plain := &Usage{InputTokens: 1000, OutputTokens: 200}
	if got := plain.Tokens(); got != 1200 {
		t.Errorf("Tokens() = %d, want 1200", got)
	}
	var none *Usage
	if got := none.Tokens(); got != 0 {
		t.Errorf("a nil usage is %d tokens, want 0", got)
	}

	rate := Rate{In: 1, Cached: 0.1, Out: 4}
	want := (1000*1.0 + 99000*0.1 + 500*4.0) / 1e6
	if got := Cost(rate, usage.InputTokens, usage.CacheReadTokens, usage.OutputTokens); got != want {
		t.Errorf("Cost = %v, want %v", got, want)
	}
}

func TestACallThatNeverComesBackRunsOutOfItsDeadline(t *testing.T) {
	clearEnv(t)
	t.Setenv(EnvCallDeadline, "60ms")
	hang := make(chan struct{})
	_, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		<-hang
	})

	t.Cleanup(func() { close(hang) })
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}

	started := time.Now()
	_, err := provider.Complete(context.Background(),
		ModelInput{System: "s", User: "one turn"}, "gpt-5.6-luna", nil)
	if err == nil {
		t.Fatal("a call that never came back answered without an error")
	}
	if took := time.Since(started); took > 10*time.Second {
		t.Errorf("the call took %s — it waited past its deadline", took)
	}
	if !strings.Contains(err.Error(), "did not come back") &&
		!strings.Contains(err.Error(), "deadline") {
		t.Errorf("the error does not say the call ran out: %v", err)
	}
}

func TestTheCallDeadlineIsTheEnvironmentsToSet(t *testing.T) {
	clearEnv(t)
	if CallDeadline() != DefaultCallDeadline {
		t.Errorf("deadline = %s with nothing set", CallDeadline())
	}
	t.Setenv(EnvCallDeadline, "90s")
	if CallDeadline() != 90*time.Second {
		t.Errorf("deadline = %s, want 90s", CallDeadline())
	}

	t.Setenv(EnvCallDeadline, "soon")
	if CallDeadline() != DefaultCallDeadline {
		t.Errorf("deadline = %s on an unreadable value", CallDeadline())
	}
}

func codexWireParts(t *testing.T, items []Item) [][]map[string]any {
	t.Helper()
	built, _ := codexInputItems(ModelInput{System: "s", Items: items, CacheBoundary: 3})
	raw, err := json.Marshal(built)
	if err != nil {
		t.Fatal(err)
	}
	var wire []struct {
		Content []map[string]any `json:"content"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	var out [][]map[string]any
	for _, item := range wire {
		out = append(out, item.Content)
		for _, part := range item.Content {
			switch part["type"] {
			case "input_text", "output_text":
				if _, ok := part["text"]; !ok {
					t.Errorf("text part without a text key: %v", part)
				}
			case "input_image":
				if _, ok := part["text"]; ok {
					t.Errorf("image part with a text key: %v", part)
				}
			}
		}
	}
	return out
}

func TestACaptionlessPictureIsOneImagePartAndEveryTextPartHasText(t *testing.T) {
	parts := codexWireParts(t, []Item{
		ImageItem("", "QUJD", "image/jpeg", "channel/media/m1.jpg"),
		ImageItem("here is the bill", "QUJD", "image/jpeg", "channel/media/m2.jpg"),
		UserItem(""),
		AssistantItem("seen"),
		AssistantItem(""),
	})
	if len(parts) != 5 {
		t.Fatalf("items = %d, want 5", len(parts))
	}
	if len(parts[0]) != 1 || parts[0][0]["type"] != "input_image" ||
		parts[0][0]["image_url"] != "data:image/jpeg;base64,QUJD" {
		t.Errorf("captionless picture = %v", parts[0])
	}
	if len(parts[1]) != 2 || parts[1][0]["type"] != "input_image" ||
		parts[1][1]["type"] != "input_text" || parts[1][1]["text"] != "here is the bill" {
		t.Errorf("captioned picture = %v", parts[1])
	}
	if len(parts[2]) != 1 || parts[2][0]["type"] != "input_text" || parts[2][0]["text"] != "" {
		t.Errorf("empty user item = %v", parts[2])
	}
	if len(parts[3]) != 1 || parts[3][0]["type"] != "output_text" || parts[3][0]["text"] != "seen" {
		t.Errorf("assistant item = %v", parts[3])
	}
	if len(parts[4]) != 1 || parts[4][0]["type"] != "output_text" || parts[4][0]["text"] != "" {
		t.Errorf("empty assistant item = %v", parts[4])
	}
}

func TestAFunctionCallIsAnnouncedByNameBeforeItsArgumentsStream(t *testing.T) {
	provider := streaming(t, []string{
		`{"type":"response.output_item.added","item":{"type":"function_call","id":"fc_1",` +
			`"call_id":"call_1","name":"tell","arguments":""}}`,
		`{"type":"response.function_call_arguments.delta","item_id":"fc_1","delta":"{\"messages\""}`,
		`{"type":"response.output_item.done","item":{"type":"function_call","id":"fc_1",` +
			`"call_id":"call_1","name":"tell","arguments":"{\"messages\":[]}"}}`,
		`{"type":"response.completed","response":{"id":"resp_1","status":"completed"}}`,
	})
	var seen []StreamEvent
	out, err := provider.Complete(context.Background(), ModelInput{User: "u"}, "gpt-5.6-luna",
		func(event StreamEvent) { seen = append(seen, event) })
	if err != nil {
		t.Fatal(err)
	}
	if len(seen) != 1 || seen[0].Type != EventCall || seen[0].Name != "tell" {
		t.Fatalf("stream = %+v, want one call event naming tell", seen)
	}
	if len(out.Calls) != 1 || out.Calls[0].Name != "tell" {
		t.Errorf("calls = %+v", out.Calls)
	}
}
