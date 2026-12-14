package model

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

const OpenRouterBaseURL = "https://openrouter.ai/api/v1"

const openRouterHost = "openrouter.ai"

var OpenRouterHeaders = map[string]string{
	"HTTP-Referer": "https://github.com/suarezc/errata-agent-oss",
	"X-Title":      "errata-agent",
}

type OpenAICompatibleProvider struct {
	Id      string
	APIKey  string
	BaseURL string
	Headers map[string]string
	HTTP    *http.Client
}

func NewOpenAICompatibleProvider(apiKey, baseURL string) *OpenAICompatibleProvider {
	p := &OpenAICompatibleProvider{
		Id:      ProviderOpenAICompatible,
		APIKey:  apiKey,
		BaseURL: baseURL,
	}
	if p.isOpenRouter() {
		p.Headers = OpenRouterHeaders
	}
	return p
}

func NewOpenRouterProvider(apiKey string) *OpenAICompatibleProvider {
	return NewOpenAICompatibleProvider(apiKey, OpenRouterBaseURL)
}

func (p *OpenAICompatibleProvider) ID() string {
	if strings.TrimSpace(p.Id) == "" {
		return ProviderOpenAICompatible
	}
	return p.Id
}

func (p *OpenAICompatibleProvider) baseURL() string {
	if strings.TrimSpace(p.BaseURL) == "" {
		return OpenRouterBaseURL
	}
	return strings.TrimSuffix(strings.TrimSpace(p.BaseURL), "/")
}

func (p *OpenAICompatibleProvider) Host() string {
	parsed, err := url.Parse(p.baseURL())
	if err != nil {
		return ""
	}
	return parsed.Host
}

func (p *OpenAICompatibleProvider) isOpenRouter() bool {
	host := strings.ToLower(p.Host())
	return host == openRouterHost || strings.HasSuffix(host, "."+openRouterHost)
}

func (p *OpenAICompatibleProvider) client() *http.Client {
	if p.HTTP != nil {
		return p.HTTP
	}
	return http.DefaultClient
}

func (p *OpenAICompatibleProvider) request(ctx context.Context, method, url string, body []byte) (*http.Request, error) {
	var reader *bytes.Reader
	if body != nil {
		reader = bytes.NewReader(body)
	} else {
		reader = bytes.NewReader(nil)
	}
	req, err := http.NewRequestWithContext(ctx, method, url, reader)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(p.APIKey) != "" {
		req.Header.Set("authorization", "Bearer "+p.APIKey)
	}
	if body != nil {
		req.Header.Set("content-type", "application/json")
	}
	for name, value := range p.Headers {
		req.Header.Set(name, value)
	}
	return req, nil
}

type openAIContentPart struct {
	Type     string          `json:"type"`
	Text     string          `json:"text"`
	ImageURL *openAIImageURL `json:"image_url,omitempty"`
}

func (p openAIContentPart) MarshalJSON() ([]byte, error) {
	if p.ImageURL != nil {
		return json.Marshal(struct {
			Type     string          `json:"type"`
			ImageURL *openAIImageURL `json:"image_url"`
		}{p.Type, p.ImageURL})
	}
	return json.Marshal(struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}{p.Type, p.Text})
}

type openAIImageURL struct {
	URL string `json:"url"`
}

type openAICallFunction struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type openAIToolCall struct {
	ID       string             `json:"id"`
	Type     string             `json:"type"`
	Function openAICallFunction `json:"function"`
}

type openAIMessage struct {
	Role       string           `json:"role"`
	Content    any              `json:"content,omitempty"`
	ToolCalls  []openAIToolCall `json:"tool_calls,omitempty"`
	ToolCallID string           `json:"tool_call_id,omitempty"`
}

type openAIToolFunction struct {
	Name        string          `json:"name"`
	Description string          `json:"description,omitempty"`
	Parameters  json.RawMessage `json:"parameters,omitempty"`
}

type openAITool struct {
	Type     string             `json:"type"`
	Function openAIToolFunction `json:"function"`
}

type openAIPlugin struct {
	ID string `json:"id"`
}

type openAIRequest struct {
	Model             string               `json:"model"`
	Messages          []openAIMessage      `json:"messages"`
	Stream            bool                 `json:"stream"`
	StreamOptions     *openAIStreamOptions `json:"stream_options,omitempty"`
	Tools             []openAITool         `json:"tools,omitempty"`
	ToolChoice        any                  `json:"tool_choice,omitempty"`
	ParallelToolCalls *bool                `json:"parallel_tool_calls,omitempty"`
	Plugins           []openAIPlugin       `json:"plugins,omitempty"`
}

type openAIStreamOptions struct {
	IncludeUsage bool `json:"include_usage"`
}

type openAIUsage struct {
	PromptTokens        int `json:"prompt_tokens"`
	CompletionTokens    int `json:"completion_tokens"`
	PromptTokensDetails *struct {
		CachedTokens int `json:"cached_tokens"`
	} `json:"prompt_tokens_details"`
}

func (u *openAIUsage) usage() *Usage {
	if u == nil {
		return nil
	}
	out := Usage{InputTokens: u.PromptTokens, OutputTokens: u.CompletionTokens}
	if u.PromptTokensDetails != nil {
		out.CacheReadTokens = u.PromptTokensDetails.CachedTokens
	}
	return &out
}

type openAIChunk struct {
	Model   string `json:"model"`
	Choices []struct {
		Delta struct {
			Content string `json:"content"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *openAIUsage `json:"usage"`
}

type openAIToolCallIn struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	} `json:"function"`
}

type openAIResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content   json.RawMessage    `json:"content"`
			ToolCalls []openAIToolCallIn `json:"tool_calls"`
		} `json:"message"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *openAIUsage    `json:"usage"`
	Error *openAIErrorMsg `json:"error"`
}

type openAIErrorMsg struct {
	Message string `json:"message"`
	Type    string `json:"type"`
	Code    any    `json:"code"`
}

func (p *OpenAICompatibleProvider) BuildOpenAIRequest(input ModelInput, model string) openAIRequest {
	req := openAIRequest{
		Model:    model,
		Messages: openAIMessages(input),

		Stream: len(input.Tools) == 0,
	}
	if req.Stream {
		req.StreamOptions = &openAIStreamOptions{IncludeUsage: true}
	}
	for _, tool := range input.Tools {
		req.Tools = append(req.Tools, openAITool{Type: "function", Function: openAIToolFunction{
			Name:        tool.Name,
			Description: tool.Description,
			Parameters:  Strictify(tool.Parameters),
		}})
	}
	if len(req.Tools) > 0 {
		req.ToolChoice = openAIToolChoice(input.ToolChoice)
		req.ParallelToolCalls = input.ParallelToolCalls
	}
	// OpenRouter's web plugin takes no domain list, so a limited search is off.
	if input.WebSearch && p.isOpenRouter() && len(input.WebDomains) == 0 {
		req.Plugins = []openAIPlugin{{ID: "web"}}
	}
	return req
}

func openAIToolChoice(choice string) any {
	switch strings.TrimSpace(choice) {
	case "":
		return nil
	case ToolChoiceAuto, ToolChoiceRequired, "none":
		return strings.TrimSpace(choice)
	default:
		return map[string]any{
			"type":     "function",
			"function": map[string]any{"name": strings.TrimSpace(choice)},
		}
	}
}

func openAIMessages(input ModelInput) []openAIMessage {
	messages := []openAIMessage{}
	if strings.TrimSpace(input.System) != "" {
		messages = append(messages, openAIMessage{Role: "system", Content: input.System})
	}

	var pending []openAIToolCall
	flush := func() {
		if len(pending) == 0 {
			return
		}
		messages = append(messages, openAIMessage{Role: RoleAssistant, ToolCalls: pending})
		pending = nil
	}

	for n, item := range input.Conversation() {
		switch {
		case item.Call != nil:
			arguments := strings.TrimSpace(string(item.Call.Arguments))
			if arguments == "" {
				arguments = "{}"
			}
			id := item.Call.ID
			if id == "" {
				id = fmt.Sprintf("call_%d", n)
			}
			pending = append(pending, openAIToolCall{
				ID: id, Type: "function",
				Function: openAICallFunction{Name: item.Call.Name, Arguments: arguments},
			})
		case item.CallOutput != nil:
			flush()
			messages = append(messages, openAIMessage{
				Role: "tool", ToolCallID: item.CallOutput.CallID, Content: item.CallOutput.Output,
			})
		case len(item.Opaque) > 0:

		default:
			flush()
			role := item.Role
			if role == "" {
				role = RoleUser
			}
			if role == RoleAssistant {
				messages = append(messages, openAIMessage{Role: role, Content: item.Text})
				continue
			}
			var parts []openAIContentPart
			if item.ImageBase64 != "" {
				parts = append(parts, openAIContentPart{
					Type: "image_url",
					ImageURL: &openAIImageURL{
						URL: "data:" + item.ImageMIME + ";base64," + item.ImageBase64,
					},
				})
			}
			if item.Text != "" || len(parts) == 0 {
				parts = append(parts, openAIContentPart{Type: "text", Text: item.Text})
			}
			messages = append(messages, openAIMessage{Role: role, Content: parts})
		}
	}
	flush()
	return messages
}

func (p *OpenAICompatibleProvider) Complete(ctx context.Context, input ModelInput, model string, onStream func(StreamEvent)) (ModelOutput, error) {

	if input.WebSearch && !p.isOpenRouter() {
		return ModelOutput{}, ErrNoWebSearch(p.ID())
	}
	request := p.BuildOpenAIRequest(input, model)
	body, err := json.Marshal(request)
	if err != nil {
		return ModelOutput{}, err
	}

	started := time.Now()
	out, err := p.attempt(ctx, body, request.Stream, model, onStream)

	var failure *openAIFailure
	for try := 0; err != nil && try < len(retryPauses); try++ {
		if !errors.As(err, &failure) || !failure.worthRetrying() {
			break
		}
		log.Printf("model.retry: %s: %v — try %d of %d in %s",
			p.ID(), err, try+1, len(retryPauses), retryPauses[try])
		select {
		case <-ctx.Done():
			return ModelOutput{}, err
		case <-time.After(retryPauses[try]):
		}
		out, err = p.attempt(ctx, body, request.Stream, model, onStream)
	}
	if err != nil {
		return ModelOutput{}, err
	}
	out.DurationMs = time.Since(started).Milliseconds()
	if out.Params == nil {
		out.Params = map[string]any{}
	}
	out.Params["endpoint"] = p.Host()
	return out, nil
}

func (p *OpenAICompatibleProvider) attempt(ctx context.Context, body []byte, stream bool,
	model string, onStream func(StreamEvent)) (ModelOutput, error) {

	req, err := p.request(ctx, http.MethodPost, p.baseURL()+"/chat/completions", body)
	if err != nil {
		return ModelOutput{}, err
	}
	if stream {
		req.Header.Set("accept", "text/event-stream")
	}
	resp, err := p.client().Do(req)
	if err != nil {

		return ModelOutput{}, &openAIFailure{provider: p.ID(), status: 0, body: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4000))
		return ModelOutput{}, newOpenAIFailure(p.ID(), resp.StatusCode, string(raw))
	}
	if stream {
		return p.readStream(resp.Body, model, onStream)
	}
	return p.readReply(resp.Body, model, onStream)
}

func (p *OpenAICompatibleProvider) readReply(r io.Reader, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	raw, err := io.ReadAll(r)
	if err != nil {
		return ModelOutput{}, &openAIFailure{provider: p.ID(), status: http.StatusBadGateway, body: err.Error()}
	}
	var reply openAIResponse
	if err := json.Unmarshal(raw, &reply); err != nil {
		return ModelOutput{}, &openAIFailure{
			provider: p.ID(), status: http.StatusBadGateway,
			body: "the reply was not a chat completion: " + strings.TrimSpace(string(raw)),
		}
	}
	if reply.Error != nil && strings.TrimSpace(reply.Error.Message) != "" {
		return ModelOutput{}, &openAIFailure{
			provider: p.ID(), status: http.StatusBadGateway, parsed: reply.Error,
		}
	}
	if len(reply.Choices) == 0 {
		return ModelOutput{}, &openAIFailure{
			provider: p.ID(), status: http.StatusBadGateway, body: "the reply carried no choices",
		}
	}

	out := ModelOutput{Provider: p.ID(), Model: model, Usage: reply.Usage.usage()}
	if reply.Model != "" {
		out.Model = reply.Model
	}
	choice := reply.Choices[0]

	out.StopReason = choice.FinishReason
	out.Text = contentText(choice.Message.Content)
	for n, call := range choice.Message.ToolCalls {
		id := call.ID
		if id == "" {
			id = fmt.Sprintf("call_%d", n)
		}
		out.Calls = append(out.Calls, FunctionCall{
			ID: id, Name: call.Function.Name, Arguments: decodeArguments(call.Function.Arguments),
		})
	}
	if onStream != nil && out.Text != "" {
		onStream(TextEvent(out.Text))
	}
	return out, nil
}

func (p *OpenAICompatibleProvider) readStream(r io.Reader, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	out := ModelOutput{Provider: p.ID(), Model: model}
	var text strings.Builder
	err := readSSE(r, func(payload string) error {
		if payload == "[DONE]" {
			return nil
		}
		var chunk openAIChunk
		if err := json.Unmarshal([]byte(payload), &chunk); err != nil {
			return nil
		}
		if chunk.Model != "" {

			out.Model = chunk.Model
		}
		if len(chunk.Choices) > 0 {
			choice := chunk.Choices[0]
			if choice.Delta.Content != "" {
				text.WriteString(choice.Delta.Content)
				if onStream != nil {
					onStream(TextEvent(choice.Delta.Content))
				}
			}
			if choice.FinishReason != "" {
				out.StopReason = choice.FinishReason
			}
		}
		if usage := chunk.Usage.usage(); usage != nil {
			out.Usage = usage
		}
		return nil
	})
	if err != nil {
		return ModelOutput{}, err
	}
	out.Text = text.String()
	return out, nil
}

func contentText(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return ""
	}
	var text string
	if err := json.Unmarshal(trimmed, &text); err == nil {
		return text
	}
	var parts []openAIContentPart
	if err := json.Unmarshal(trimmed, &parts); err == nil {
		var b strings.Builder
		for _, part := range parts {
			b.WriteString(part.Text)
		}
		return b.String()
	}
	return ""
}

func decodeArguments(raw json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || string(trimmed) == "null" {
		return json.RawMessage("{}")
	}
	if trimmed[0] == '"' {
		var text string
		if err := json.Unmarshal(trimmed, &text); err == nil {
			text = strings.TrimSpace(text)
			if text == "" {
				return json.RawMessage("{}")
			}
			return json.RawMessage(text)
		}
	}
	return json.RawMessage(append([]byte(nil), trimmed...))
}

func (p *OpenAICompatibleProvider) ListModels(ctx context.Context) ([]string, error) {
	req, err := p.request(ctx, http.MethodGet, p.baseURL()+"/models", nil)
	if err != nil {
		return nil, err
	}
	resp, err := p.client().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, httpError(p.ID(), resp)
	}
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(list.Data))
	for _, m := range list.Data {
		ids = append(ids, m.ID)
	}

	sort.SliceStable(ids, func(i, j int) bool {
		a, b := strings.ToLower(ids[i]), strings.ToLower(ids[j])
		if a != b {
			return a < b
		}
		return ids[i] < ids[j]
	})
	return ids, nil
}

type openAIFailure struct {
	provider string
	status   int
	body     string
	parsed   *openAIErrorMsg
}

func newOpenAIFailure(provider string, status int, body string) *openAIFailure {
	failure := &openAIFailure{provider: provider, status: status, body: strings.TrimSpace(body)}
	var envelope struct {
		Error *openAIErrorMsg `json:"error"`
	}
	if err := json.Unmarshal([]byte(body), &envelope); err == nil && envelope.Error != nil {
		failure.parsed = envelope.Error
	}
	return failure
}

func (f *openAIFailure) Error() string {
	return fmt.Sprintf("%s: %d: %s", f.provider, f.status, f.message())
}

func (f *openAIFailure) message() string {
	if f.parsed != nil && strings.TrimSpace(f.parsed.Message) != "" {
		return strings.TrimSpace(f.parsed.Message)
	}
	if f.body != "" {
		return f.body
	}
	return http.StatusText(f.status)
}

func (f *openAIFailure) Rejected() bool {
	return f.status >= 400 && f.status < 500 &&
		f.status != http.StatusUnauthorized &&
		f.status != http.StatusForbidden &&
		f.status != http.StatusTooManyRequests
}

func (f *openAIFailure) worthRetrying() bool {
	return f.status == 0 || f.status >= 500
}

func httpError(provider string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 2000))
	return fmt.Errorf("%s: %s: %s", provider, resp.Status, strings.TrimSpace(string(body)))
}
