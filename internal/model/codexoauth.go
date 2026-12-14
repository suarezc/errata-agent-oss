package model

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	CodexBackendURL = "https://chatgpt.com/backend-api/codex/responses"

	codexBetaHeader = "OpenAI-Beta"
	codexBetaValue  = "responses=experimental"

	codexAccountHeader = "chatgpt-account-id"

	codexOriginator = "codex_cli_rs"

	codexDefaultUserAgent = "codex_cli_rs/0.0.0 (errata-agent)"

	codexSignedOutMessage = "Codex sign-in expired — store a fresh token as the codex-oauth credential"
)

const CodexOAuthProviderID = "codex-oauth"

const (
	EnvCodexWebSearchTool = "ERRATA_AGENT_CODEX_WEB_SEARCH_TOOL"

	DefaultCodexWebSearchTool = "web_search"
)

func codexWebSearchTool() string {
	if name := strings.TrimSpace(os.Getenv(EnvCodexWebSearchTool)); name != "" {
		return name
	}
	return DefaultCodexWebSearchTool
}

const CodexOAuthLabel = "Codex — your ChatGPT plan"

var CodexOAuthModels = []string{
	"gpt-5.6-sol",
	"gpt-5.6-terra",
	"gpt-5.6-luna",
	"gpt-5.2-codex",
	"gpt-5.2",
	"gpt-5.1-codex-max",
	"gpt-5.1-codex",
	"gpt-5.1-codex-mini",
	"gpt-5.1",
}

func OffersCodexOAuthModel(id string) bool {
	for _, m := range CodexOAuthModels {
		if m == strings.TrimSpace(id) {
			return true
		}
	}
	return false
}

type CodexOAuthProvider struct {
	BackendURL string

	AuthIssuer string

	HTTP Doer

	Save func(CodexCredentials) error

	// Reload reads the sign-in again from the process that refreshes it. When
	// set, this process never refreshes: a refresh replaces the refresh token
	// that every reader of the sign-in shares.
	Reload func() (string, bool)

	mu    sync.Mutex
	creds CodexCredentials
}

func NewCodexOAuthProvider(blob string) (*CodexOAuthProvider, error) {
	creds, err := ParseCodexCredentials(blob)
	if err != nil {
		return nil, fmt.Errorf("%s: %s", MissingKeyMessage(CodexOAuthProviderID), err)
	}
	return &CodexOAuthProvider{creds: creds}, nil
}

func (p *CodexOAuthProvider) ID() string { return CodexOAuthProviderID }

func (p *CodexOAuthProvider) HostedSearch() bool { return true }

// DomainFilter: only the web_search tool takes filters.allowed_domains.
func (p *CodexOAuthProvider) DomainFilter() error {
	if name := codexWebSearchTool(); name != DefaultCodexWebSearchTool {
		return fmt.Errorf("%s=%s takes no domain list; only %s does",
			EnvCodexWebSearchTool, name, DefaultCodexWebSearchTool)
	}
	return nil
}

func (p *CodexOAuthProvider) ListModels(context.Context) ([]string, error) {
	return append([]string(nil), CodexOAuthModels...), nil
}

func (p *CodexOAuthProvider) Credentials() CodexCredentials {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.creds
}

func (p *CodexOAuthProvider) backendURL() string {
	if strings.TrimSpace(p.BackendURL) != "" {
		return strings.TrimSpace(p.BackendURL)
	}
	return CodexBackendURL
}

func codexUserAgent() string {
	if ua := strings.TrimSpace(os.Getenv("ERRATA_AGENT_CODEX_OAUTH_USER_AGENT")); ua != "" {
		return ua
	}
	return codexDefaultUserAgent
}

type codexContentPart struct {
	Type string `json:"type"`
	Text string `json:"text"`

	ImageURL string `json:"image_url,omitempty"`
}

func (p codexContentPart) MarshalJSON() ([]byte, error) {
	if p.ImageURL != "" {
		return json.Marshal(struct {
			Type     string `json:"type"`
			ImageURL string `json:"image_url"`
		}{p.Type, p.ImageURL})
	}
	return json.Marshal(struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{p.Type, p.Text})
}

type codexInputItem struct {
	Type    string             `json:"type"`
	Role    string             `json:"role,omitempty"`
	Content []codexContentPart `json:"content,omitempty"`

	CallID    string `json:"call_id,omitempty"`
	Name      string `json:"name,omitempty"`
	Arguments string `json:"arguments,omitempty"`

	Output string `json:"output,omitempty"`

	Raw json.RawMessage `json:"-"`
}

type codexItemFields codexInputItem

func (i codexInputItem) MarshalJSON() ([]byte, error) {
	if len(i.Raw) > 0 {
		return i.Raw, nil
	}
	return json.Marshal(codexItemFields(i))
}

func (i *codexInputItem) UnmarshalJSON(raw []byte) error {
	var fields codexItemFields
	if err := json.Unmarshal(raw, &fields); err != nil {
		return err
	}
	*i = codexInputItem(fields)
	i.Raw = append(json.RawMessage(nil), raw...)
	return nil
}

type codexReasoning struct {
	Effort  string `json:"effort"`
	Summary string `json:"summary"`
}

type codexText struct {
	Verbosity string `json:"verbosity"`
}

type codexTool struct {
	Type        string          `json:"type"`
	Name        string          `json:"name,omitempty"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
	Strict      *bool           `json:"strict,omitempty"`
	Filters     *codexFilters   `json:"filters,omitempty"`
}

// codexFilters is the web_search tool's domain filter: at most 100 domains,
// with no scheme, subdomains included.
type codexFilters struct {
	AllowedDomains []string `json:"allowed_domains"`
}

type codexRequest struct {
	Model string `json:"model"`

	Instructions string           `json:"instructions"`
	Input        []codexInputItem `json:"input"`

	Store  bool `json:"store"`
	Stream bool `json:"stream"`

	Include        []string       `json:"include"`
	Reasoning      codexReasoning `json:"reasoning"`
	Text           codexText      `json:"text"`
	PromptCacheKey string         `json:"prompt_cache_key,omitempty"`

	Tools []codexTool `json:"tools,omitempty"`

	ToolChoice string `json:"tool_choice,omitempty"`

	ParallelToolCalls *bool `json:"parallel_tool_calls,omitempty"`

	ServiceTier string `json:"service_tier,omitempty"`
}

type codexEvent struct {
	Type   string `json:"type"`
	Delta  string `json:"delta"`
	ItemID string `json:"item_id"`

	Text string `json:"text"`

	Item     json.RawMessage `json:"item"`
	Response *struct {
		Model  string `json:"model"`
		Status string `json:"status"`

		Output []json.RawMessage `json:"output"`
		Usage  *struct {
			InputTokens        int `json:"input_tokens"`
			OutputTokens       int `json:"output_tokens"`
			InputTokensDetails *struct {
				CachedTokens int `json:"cached_tokens"`
			} `json:"input_tokens_details"`
		} `json:"usage"`
		IncompleteDetails *struct {
			Reason string `json:"reason"`
		} `json:"incomplete_details"`
		Error *codexErrorBody `json:"error"`
	} `json:"response"`
	Error *codexErrorBody `json:"error"`
}

type codexErrorBody struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    string `json:"code"`
}

type codexOutputItem struct {
	Type      string `json:"type"`
	ID        string `json:"id"`
	Status    string `json:"status"`
	CallID    string `json:"call_id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`

	Action *struct {
		Type    string   `json:"type"`
		Query   string   `json:"query"`
		Queries []string `json:"queries"`
		URL     string   `json:"url"`
		Sources []struct {
			Type string `json:"type"`
			URL  string `json:"url"`
		} `json:"sources"`
	} `json:"action"`

	Results []struct {
		Type    string `json:"type"`
		Title   string `json:"title"`
		URL     string `json:"url"`
		Snippet string `json:"snippet"`
	} `json:"results"`

	Summary []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	} `json:"summary"`

	Content []struct {
		Annotations []struct {
			Type  string `json:"type"`
			URL   string `json:"url"`
			Title string `json:"title"`
		} `json:"annotations"`
	} `json:"content"`
}

func BuildCodexOAuthRequest(input ModelInput, model string) codexRequest {
	items, cacheKey := codexInputItems(input)

	var tools []codexTool
	if input.WebSearch {
		search := codexTool{Type: codexWebSearchTool()}
		if len(input.WebDomains) > 0 {
			search.Filters = &codexFilters{AllowedDomains: input.WebDomains}
		}
		tools = append(tools, search)
	}
	strict := true
	for _, tool := range input.Tools {
		tools = append(tools, codexTool{
			Type:        "function",
			Name:        tool.Name,
			Description: tool.Description,
			Parameters:  Strictify(tool.Parameters),
			Strict:      &strict,
		})
	}

	return codexRequest{
		Model:        model,
		Instructions: input.System,
		Input:        items,
		Store:        false,
		Stream:       true,
		Include: []string{"reasoning.encrypted_content",
			"web_search_call.results", "web_search_call.action.sources"},
		Reasoning:         codexReasoning{Effort: effortOf(input), Summary: "auto"},
		ServiceTier:       input.ServiceTier,
		Text:              codexText{Verbosity: "medium"},
		PromptCacheKey:    cacheKey,
		Tools:             tools,
		ToolChoice:        input.ToolChoice,
		ParallelToolCalls: input.ParallelToolCalls,
	}
}

const emptyCallOutput = "(the call answered with nothing)"

func codexInputItems(input ModelInput) ([]codexInputItem, string) {
	items := []codexInputItem{}
	cacheKey := ""
	for n, item := range input.Conversation() {
		switch {
		case item.Call != nil:
			arguments := strings.TrimSpace(string(item.Call.Arguments))
			if arguments == "" {
				arguments = "{}"
			}
			items = append(items, codexInputItem{
				Type: "function_call", CallID: item.Call.ID,
				Name: item.Call.Name, Arguments: arguments,
			})
		case item.CallOutput != nil:

			output := item.CallOutput.Output
			if strings.TrimSpace(output) == "" {
				output = emptyCallOutput
			}
			items = append(items, codexInputItem{
				Type: "function_call_output", CallID: item.CallOutput.CallID,
				Output: output,
			})
		case len(item.Opaque) > 0:
			items = append(items, codexInputItem{Raw: item.Opaque})
		default:
			role := item.Role
			if role == "" {
				role = RoleUser
			}
			parts, key := codexParts(input, item, n == 0 && role == RoleUser)
			if key != "" {
				cacheKey = key
			}
			items = append(items, codexInputItem{Type: "message", Role: role, Content: parts})
		}
	}
	return items, cacheKey
}

func codexParts(input ModelInput, item Item, first bool) ([]codexContentPart, string) {
	textType := "input_text"
	if item.Role == RoleAssistant {
		textType = "output_text"
	}
	var parts []codexContentPart
	if item.ImageBase64 != "" {
		parts = append(parts, codexContentPart{
			Type:     "input_image",
			ImageURL: "data:" + item.ImageMIME + ";base64," + item.ImageBase64,
		})
	}

	if at := input.CacheBoundary; first && at > 0 && at <= len(item.Text) {
		prefix := item.Text[:at]
		if at < len(item.Text) {
			parts = append(parts,
				codexContentPart{Type: textType, Text: prefix},
				codexContentPart{Type: textType, Text: item.Text[at:]})
		} else {
			parts = append(parts, codexContentPart{Type: textType, Text: item.Text})
		}
		return parts, codexCacheKey(input.System, prefix)
	}
	if item.Text == "" && len(parts) > 0 {
		return parts, ""
	}
	parts = append(parts, codexContentPart{Type: textType, Text: item.Text})
	return parts, ""
}

func codexCacheKey(system, prefix string) string {
	sum := sha256.Sum256([]byte(system + "\x00" + prefix))
	return "errata-" + hex.EncodeToString(sum[:16])
}

const EnvCallDeadline = "ERRATA_AGENT_CALL_DEADLINE"

const DefaultCallDeadline = 15 * time.Minute

func CallDeadline() time.Duration {
	if raw := strings.TrimSpace(os.Getenv(EnvCallDeadline)); raw != "" {
		if wall, err := time.ParseDuration(raw); err == nil && wall > 0 {
			return wall
		}
	}
	return DefaultCallDeadline
}

func (p *CodexOAuthProvider) Complete(ctx context.Context, input ModelInput, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	return p.complete(ctx, input, model, onStream)
}

func (p *CodexOAuthProvider) complete(ctx context.Context, input ModelInput, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	return responsesCall{provider: CodexOAuthProviderID, attempt: p.attempt, renew: p.renew,
		refused: codexSignedOutMessage}.complete(ctx, input, model, onStream)
}

func (p *CodexOAuthProvider) attempt(ctx context.Context, body []byte, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	creds := p.Credentials()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.backendURL(), bytes.NewReader(body))
	if err != nil {
		return ModelOutput{}, err
	}
	req.Header.Set("authorization", "Bearer "+creds.AccessToken)
	req.Header.Set(codexAccountHeader, creds.AccountID)
	req.Header.Set(codexBetaHeader, codexBetaValue)
	req.Header.Set("originator", codexOriginator)
	req.Header.Set("user-agent", codexUserAgent())

	if key := cacheKeyOf(body); key != "" {
		req.Header.Set("session_id", key)
		req.Header.Set("conversation_id", key)
	}
	return sendResponses(doerOr(p.HTTP), req, CodexOAuthProviderID, model, onStream)
}

func cacheKeyOf(body []byte) string {
	var probe struct {
		PromptCacheKey string `json:"prompt_cache_key"`
	}
	_ = json.Unmarshal(body, &probe)
	return probe.PromptCacheKey
}

func readResponsesStream(r io.Reader, provider, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	out := ModelOutput{Provider: provider, Model: model}
	var text strings.Builder

	var part strings.Builder
	var streamed []string
	var streamErr *codexFailure
	completed := false
	var completedOutput []json.RawMessage
	spans := searchSpans{}

	err := readSSE(r, func(payload string) error {
		if payload == "[DONE]" {
			return nil
		}
		var event codexEvent
		if err := json.Unmarshal([]byte(payload), &event); err != nil {

			return nil
		}
		at := StreamNow()
		if out.FirstOutputAt.IsZero() && (event.Type == "response.output_item.added" ||
			strings.HasSuffix(event.Type, ".delta")) {
			out.FirstOutputAt = at
		}
		spans.read(event, at)
		switch event.Type {
		case "response.output_text.delta":
			if event.Delta != "" {
				text.WriteString(event.Delta)
				if onStream != nil {
					onStream(TextEvent(event.Delta))
				}
			}
		case "response.reasoning_summary_text.delta":
			part.WriteString(event.Delta)
		case "response.reasoning_summary_text.done":
			whole := strings.TrimSpace(event.Text)
			if whole == "" {
				whole = strings.TrimSpace(part.String())
			}
			part.Reset()
			if whole != "" {
				streamed = append(streamed, whole)
			}
		case "response.output_item.added":
			if name, ok := functionCallName(event.Item); ok && onStream != nil {
				onStream(CallEvent(name))
			}
		case "response.output_item.done":
			out.readOutputItem(event.Item)
		case "response.completed", "response.done":
			completed = true
			if event.Response == nil {
				return nil
			}
			completedOutput = event.Response.Output
			if event.Response.Model != "" {
				out.Model = event.Response.Model
			}

			out.StopReason = "end_turn"
			if event.Response.IncompleteDetails != nil && event.Response.IncompleteDetails.Reason != "" {
				out.StopReason = event.Response.IncompleteDetails.Reason
			}
			if u := event.Response.Usage; u != nil {
				usage := Usage{InputTokens: u.InputTokens, OutputTokens: u.OutputTokens}
				if u.InputTokensDetails != nil {
					usage.CacheReadTokens = u.InputTokensDetails.CachedTokens
				}
				out.Usage = &usage
			}
		case "response.failed", "response.incomplete", "error":
			body := event.Error
			if body == nil && event.Response != nil {
				body = event.Response.Error
			}
			streamErr = &codexFailure{status: http.StatusBadGateway, parsed: body}
			if body == nil {
				streamErr.body = payload
			}
		}
		return nil
	})
	if err != nil {
		return ModelOutput{}, &codexFailure{status: http.StatusBadGateway, body: err.Error()}
	}
	if streamErr != nil {
		if streamErr.quota() {

			streamErr.status = http.StatusTooManyRequests
		}
		return ModelOutput{}, streamErr
	}

	if len(out.Calls) == 0 && len(out.Carry) == 0 && len(out.Searches) == 0 {
		for _, item := range completedOutput {
			out.readOutputItem(item)
		}
	}
	spans.stamp(out.Searches)

	if whole := strings.TrimSpace(part.String()); whole != "" {
		streamed = append(streamed, whole)
	}

	if len(out.Reasoning) == 0 {
		out.Reasoning = streamed
	}
	out.Text = stripCitations(text.String())

	if !completed {
		return ModelOutput{}, &codexFailure{
			status: http.StatusBadGateway,
			body:   "the Codex backend's stream ended without a reply",
		}
	}
	return out, nil
}

const (
	citationOpen  = '\uE200'
	citationSep   = '\uE202'
	citationClose = '\uE201'
)

const citationMarkers = string(citationOpen) + string(citationSep) + string(citationClose)

func stripCitations(s string) string {
	if !strings.ContainsAny(s, citationMarkers) {
		return s
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == citationOpen {
			if end := strings.IndexRune(s[i+size:], citationClose); end >= 0 &&
				!strings.Contains(s[i+size:i+size+end], `"`) {
				i += size + end + utf8.RuneLen(citationClose)
				continue
			}
		}
		if r == citationOpen || r == citationSep || r == citationClose {
			i += size
			continue
		}
		b.WriteRune(r)
		i += size
	}
	return b.String()
}

const codexSearchCompleted = "completed"

// StreamNow is the clock read when a stream event arrives. Tests replace it.
var StreamNow = time.Now

type searchSpan struct{ started, done time.Time }

// searchSpans maps a web_search_call item id to when its first stream event and its finishing stream event arrived.
type searchSpans map[string]*searchSpan

func (s searchSpans) mark(id string, at time.Time, done bool) {
	if id == "" {
		return
	}
	span := s[id]
	if span == nil {
		span = &searchSpan{started: at}
		s[id] = span
	}
	if done && span.done.IsZero() {
		span.done = at
	}
}

func (s searchSpans) read(event codexEvent, at time.Time) {
	switch event.Type {
	case "response.web_search_call.in_progress", "response.web_search_call.searching":
		s.mark(event.ItemID, at, false)
	case "response.web_search_call.completed":
		s.mark(event.ItemID, at, true)
	case "response.output_item.added", "response.output_item.done":
		if id, ok := searchCallID(event.Item); ok {
			s.mark(id, at, event.Type == "response.output_item.done")
		}
	case "response.completed", "response.done":
		if event.Response == nil {
			return
		}
		for _, item := range event.Response.Output {
			if id, ok := searchCallID(item); ok {
				s.mark(id, at, true)
			}
		}
	}
}

func (s searchSpans) stamp(searches []Search) {
	for i := range searches {
		if span := s[searches[i].ID]; span != nil {
			searches[i].StartedAt, searches[i].DoneAt = span.started, span.done
		}
	}
}

func functionCallName(raw json.RawMessage) (string, bool) {
	var head struct {
		Type string `json:"type"`
		Name string `json:"name"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &head) != nil || head.Type != "function_call" {
		return "", false
	}
	return head.Name, head.Name != ""
}

func searchCallID(raw json.RawMessage) (string, bool) {
	var head struct {
		Type string `json:"type"`
		ID   string `json:"id"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &head) != nil || head.Type != "web_search_call" {
		return "", false
	}
	return head.ID, true
}

func (out *ModelOutput) carrying(id string) bool {
	if id == "" {
		return false
	}
	for _, carried := range out.Carry {
		var head struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(carried, &head) == nil && head.ID == id {
			return true
		}
	}
	return false
}

func (out *ModelOutput) readOutputItem(raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var item codexOutputItem
	if err := json.Unmarshal(raw, &item); err != nil {
		return
	}
	switch item.Type {
	case "function_call":
		id := item.CallID
		if id == "" {
			id = item.ID
		}
		arguments := stripCitations(strings.TrimSpace(item.Arguments))
		if arguments == "" {
			arguments = "{}"
		}
		out.Calls = append(out.Calls, FunctionCall{
			ID: id, Name: item.Name, Arguments: json.RawMessage(arguments),
		})
	case "reasoning":
		out.Carry = append(out.Carry, append(json.RawMessage(nil), raw...))
		for _, part := range item.Summary {
			if text := strings.TrimSpace(part.Text); text != "" {
				out.Reasoning = append(out.Reasoning, text)
			}
		}
	case "web_search_call":
		out.Searches = append(out.Searches, item.search())
		if item.Status == codexSearchCompleted && !out.carrying(item.ID) {
			out.Carry = append(out.Carry, append(json.RawMessage(nil), raw...))
		}
	case "message":
		out.citations(item)
	}
}

func (item codexOutputItem) search() Search {
	search := Search{ID: item.ID}
	if action := item.Action; action != nil {
		search.Action = strings.TrimSpace(action.Type)
		search.URL = strings.TrimSpace(action.URL)
		for _, query := range action.Queries {
			if query = strings.TrimSpace(query); query != "" {
				search.Queries = append(search.Queries, query)
			}
		}

		search.Query = strings.TrimSpace(action.Query)
		if search.Query == "" && len(search.Queries) > 0 {
			search.Query = search.Queries[0]
		}
		for _, source := range action.Sources {
			if url := strings.TrimSpace(source.URL); url != "" {
				search.Retrieved = append(search.Retrieved, url)
			}
		}
	}
	for _, result := range item.Results {
		if strings.TrimSpace(result.URL) == "" && strings.TrimSpace(result.Snippet) == "" {
			continue
		}

		search.Results = append(search.Results, SearchResult{
			Title:   strings.TrimSpace(result.Title),
			URL:     strings.TrimSpace(result.URL),
			Snippet: strings.TrimSpace(stripCitations(result.Snippet)),
		})
	}
	return search
}

func (out *ModelOutput) citations(item codexOutputItem) {
	if len(out.Searches) == 0 {
		return
	}
	search := &out.Searches[len(out.Searches)-1]
	for _, part := range item.Content {
		for _, note := range part.Annotations {
			if note.Type != "url_citation" || strings.TrimSpace(note.URL) == "" {
				continue
			}
			search.Cited = append(search.Cited, Citation{
				URL: strings.TrimSpace(note.URL), Title: strings.TrimSpace(note.Title),
			})
		}
	}
}

// renew replaces a token the backend refused, from Reload when it is set and
// by a refresh otherwise, and reports whether there is a new token to try.
func (p *CodexOAuthProvider) renew(ctx context.Context) bool {
	if p.Reload == nil {
		return p.refresh(ctx) == nil
	}
	blob, ok := p.Reload()
	if !ok {
		return false
	}
	next, err := ParseCodexCredentials(blob)
	if err != nil {
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if next.AccessToken == p.creds.AccessToken {
		return false
	}
	p.creds = next
	return true
}

func (p *CodexOAuthProvider) refresh(ctx context.Context) error {
	next, err := RefreshCodexCredentials(ctx, p.HTTP, p.AuthIssuer, p.Credentials())
	if err != nil {
		return err
	}
	p.mu.Lock()
	p.creds = next
	p.mu.Unlock()
	if p.Save != nil {
		if err := p.Save(next); err != nil {

			log.Printf("codex-oauth: could not store the refreshed token: %v", err)
		}
	}
	return nil
}

type codexFailure struct {
	provider string
	status   int
	body     string
	parsed   *codexErrorBody
}

func newCodexFailure(status int, body string) *codexFailure {
	failure := &codexFailure{status: status, body: strings.TrimSpace(body)}
	var envelope struct {
		Error  *codexErrorBody `json:"error"`
		Detail string          `json:"detail"`
	}
	if err := json.Unmarshal([]byte(body), &envelope); err == nil {
		if envelope.Error != nil {
			failure.parsed = envelope.Error
		} else if envelope.Detail != "" {
			failure.parsed = &codexErrorBody{Message: envelope.Detail}
		}
	}
	return failure
}

func (f *codexFailure) Rejected() bool {
	return f.status >= 400 && f.status < 500 && f.status != 401 && f.status != 403 && f.status != 429
}

func (f *codexFailure) Error() string {
	provider := f.provider
	if provider == "" {
		provider = CodexOAuthProviderID
	}
	return fmt.Sprintf("%s: %d: %s", provider, f.status, f.message())
}

func (f *codexFailure) message() string {
	if f.parsed != nil && strings.TrimSpace(f.parsed.Message) != "" {
		return strings.TrimSpace(f.parsed.Message)
	}
	if f.body != "" {
		return f.body
	}
	return http.StatusText(f.status)
}

func (f *codexFailure) quota() bool {
	if f.status == http.StatusTooManyRequests {
		return true
	}
	haystack := strings.ToLower(f.body)
	if f.parsed != nil {
		haystack += " " + strings.ToLower(f.parsed.Type+" "+f.parsed.Code+" "+f.parsed.Message)
	}
	for _, marker := range []string{
		"usage_limit_reached", "usage_not_included", "rate_limit_exceeded", "usage limit",
	} {
		if strings.Contains(haystack, marker) {
			return true
		}
	}
	return false
}

func (f *codexFailure) worthRetrying() bool {
	if f.quota() {
		return false
	}
	switch {
	case f.status == 0:
		return true
	case f.status >= 500:
		return true
	default:
		return false
	}
}

func effortOf(input ModelInput) string {
	if effort := strings.TrimSpace(input.Effort); effort != "" {
		return effort
	}
	return reasoningEffort()
}

func reasoningEffort() string {
	if v := setting(EnvEffort); v != "" {
		return v
	}
	return "medium"
}
