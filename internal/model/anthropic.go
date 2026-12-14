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
	"os"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	ProviderAnthropic = "anthropic"

	EnvAnthropicKey = "ERRATA_AGENT_ANTHROPIC_API_KEY"

	EnvAnthropicBaseURL = "ERRATA_AGENT_ANTHROPIC_BASE_URL"

	AnthropicBaseURL = "https://api.anthropic.com"

	anthropicVersion = "2023-06-01"

	anthropicMaxTokens = 64000

	anthropicBindingBeta = "thinking-binding-controls-2026-08-01"
)

// Documented limits on strict tool schemas (structured outputs);
// past any of them the API refuses the request, so strict is sent only under them.
const (
	anthropicStrictTools  = 20
	anthropicStrictUnions = 16
)

func AnthropicBaseURLSetting() string {
	if v := strings.TrimSpace(os.Getenv(EnvAnthropicBaseURL)); v != "" {
		return v
	}
	return AnthropicBaseURL
}

type AnthropicProvider struct {
	APIKey  string
	BaseURL string
	HTTP    Doer
}

func NewAnthropicProvider(apiKey, baseURL string) *AnthropicProvider {
	return &AnthropicProvider{APIKey: apiKey, BaseURL: baseURL}
}

func (p *AnthropicProvider) ID() string { return ProviderAnthropic }

func (p *AnthropicProvider) baseURL() string {
	if strings.TrimSpace(p.BaseURL) == "" {
		return AnthropicBaseURL
	}
	return strings.TrimSuffix(strings.TrimSpace(p.BaseURL), "/")
}

func (p *AnthropicProvider) request(ctx context.Context, method, path string, body []byte) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, method, p.baseURL()+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-api-key", p.APIKey)
	req.Header.Set("anthropic-version", anthropicVersion)
	if body != nil {
		req.Header.Set("content-type", "application/json")
	}
	return req, nil
}

type anthropicCache struct {
	Type string `json:"type"`
}

func ephemeral() *anthropicCache { return &anthropicCache{Type: "ephemeral"} }

type anthropicImageSource struct {
	Type      string `json:"type"`
	MediaType string `json:"media_type"`
	Data      string `json:"data"`
}

type anthropicBlock struct {
	Type string `json:"type"`
	Text string `json:"text,omitempty"`

	Source *anthropicImageSource `json:"source,omitempty"`

	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`

	ToolUseID string `json:"tool_use_id,omitempty"`
	Content   string `json:"content,omitempty"`

	CacheControl *anthropicCache `json:"cache_control,omitempty"`

	Raw json.RawMessage `json:"-"`
}

type anthropicBlockFields anthropicBlock

func (b anthropicBlock) MarshalJSON() ([]byte, error) {
	if len(b.Raw) > 0 {
		return b.Raw, nil
	}
	return json.Marshal(anthropicBlockFields(b))
}

type anthropicMessage struct {
	Role    string           `json:"role"`
	Content []anthropicBlock `json:"content"`
}

type anthropicTool struct {
	Name         string          `json:"name"`
	Description  string          `json:"description,omitempty"`
	InputSchema  json.RawMessage `json:"input_schema"`
	Strict       bool            `json:"strict,omitempty"`
	CacheControl *anthropicCache `json:"cache_control,omitempty"`
}

type anthropicToolChoice struct {
	Type                   string `json:"type"`
	Name                   string `json:"name,omitempty"`
	DisableParallelToolUse bool   `json:"disable_parallel_tool_use,omitempty"`
}

type anthropicThinking struct {
	Type         string                 `json:"type"`
	Display      string                 `json:"display,omitempty"`
	BlockBinding *anthropicBlockBinding `json:"block_binding,omitempty"`
}

type anthropicBlockBinding struct {
	PrefixMismatchBehavior string `json:"prefix_mismatch_behavior"`
}

type anthropicOutputConfig struct {
	Effort string `json:"effort,omitempty"`
}

type anthropicRequest struct {
	Model        string                 `json:"model"`
	MaxTokens    int                    `json:"max_tokens"`
	System       []anthropicBlock       `json:"system,omitempty"`
	Messages     []anthropicMessage     `json:"messages"`
	Tools        []anthropicTool        `json:"tools,omitempty"`
	ToolChoice   *anthropicToolChoice   `json:"tool_choice,omitempty"`
	Thinking     *anthropicThinking     `json:"thinking,omitempty"`
	OutputConfig *anthropicOutputConfig `json:"output_config,omitempty"`
	Stream       bool                   `json:"stream"`
}

func BuildAnthropicRequest(input ModelInput, model string) anthropicRequest {
	req := anthropicRequest{
		Model:     model,
		MaxTokens: anthropicMaxTokens,
		Messages:  anthropicMessages(input),
		Stream:    true,
	}
	// The runner removes old state blocks from the middle of the history, so every
	// thinking block after them fails the API's prefix check; drop_block has the
	// API drop those blocks and answer.
	req.Thinking = &anthropicThinking{Type: "adaptive", Display: "summarized",
		BlockBinding: &anthropicBlockBinding{PrefixMismatchBehavior: "drop_block"}}
	if effort := effortOf(input); effort != "" {
		req.OutputConfig = &anthropicOutputConfig{Effort: effort}
	}
	if strings.TrimSpace(input.System) != "" {
		req.System = []anthropicBlock{{Type: "text", Text: input.System, CacheControl: ephemeral()}}
	}
	if len(input.Tools) > 0 {
		schemas := make([]json.RawMessage, len(input.Tools))
		for n, tool := range input.Tools {
			schemas[n] = Strictify(tool.Parameters)
		}
		strict := strictFits(schemas)
		for n, tool := range input.Tools {
			req.Tools = append(req.Tools, anthropicTool{
				Name: tool.Name, Description: tool.Description,
				InputSchema: schemas[n], Strict: strict,
			})
		}
		req.Tools[len(req.Tools)-1].CacheControl = ephemeral()
		req.ToolChoice = anthropicChoice(input, model)
	}
	return req
}

func anthropicChoice(input ModelInput, model string) *anthropicToolChoice {
	choice := &anthropicToolChoice{}
	switch name := strings.TrimSpace(input.ToolChoice); name {
	case "", ToolChoiceAuto:
		choice.Type = "auto"
	case "none":
		return &anthropicToolChoice{Type: "none"}
	case ToolChoiceRequired:
		choice.Type = "any"
	default:
		choice.Type, choice.Name = "tool", name
	}
	if choice.Type != "auto" && refusesForcedTools(model) {
		choice.Type, choice.Name = "auto", ""
	}
	if input.ParallelToolCalls != nil && !*input.ParallelToolCalls {
		choice.DisableParallelToolUse = true
	}
	if strings.TrimSpace(input.ToolChoice) == "" && !choice.DisableParallelToolUse {
		return nil
	}
	return choice
}

// These models answer a forced tool_choice ("any" or "tool") with a 400.
func refusesForcedTools(model string) bool {
	for _, line := range []string{"opus-5-5", "sonnet-5-5", "fable-5-1", "mythos-5-1"} {
		if strings.Contains(model, line) {
			return true
		}
	}
	return false
}

func strictFits(schemas []json.RawMessage) bool {
	if len(schemas) > anthropicStrictTools {
		return false
	}
	unions := 0
	for _, schema := range schemas {
		var node any
		if json.Unmarshal(schema, &node) != nil {
			return false
		}
		unions += unionParams(node)
	}
	return unions <= anthropicStrictUnions
}

func unionParams(node any) int {
	count := 0
	switch v := node.(type) {
	case map[string]any:
		if properties, ok := v["properties"].(map[string]any); ok {
			for _, property := range properties {
				object, _ := property.(map[string]any)
				_, typeList := object["type"].([]any)
				_, anyOf := object["anyOf"]
				if typeList || anyOf {
					count++
				}
			}
		}
		for _, child := range v {
			count += unionParams(child)
		}
	case []any:
		for _, child := range v {
			count += unionParams(child)
		}
	}
	return count
}

type anthropicTurn struct {
	role       string
	head, tail []anthropicBlock
}

// In a user message the API takes the tool_result blocks first and any other
// block after them.
func (t anthropicTurn) message() anthropicMessage {
	return anthropicMessage{Role: t.role, Content: append(append([]anthropicBlock{}, t.head...), t.tail...)}
}

func anthropicMessages(input ModelInput) []anthropicMessage {
	var messages []anthropicMessage
	turn := anthropicTurn{}
	add := func(role string, block anthropicBlock, result bool) {
		if turn.role != role {
			if len(turn.head)+len(turn.tail) > 0 {
				messages = append(messages, turn.message())
			}
			turn = anthropicTurn{role: role}
		}
		if role == RoleUser && !result {
			turn.tail = append(turn.tail, block)
			return
		}
		turn.head = append(turn.head, block)
	}

	carried := map[string]bool{}
	for n, item := range input.Conversation() {
		switch {
		case len(item.Opaque) > 0:
			var head struct {
				Type string `json:"type"`
				ID   string `json:"id"`
			}
			if json.Unmarshal(item.Opaque, &head) != nil || !anthropicCarried[head.Type] {
				continue
			}
			if head.Type == "tool_use" {
				carried[head.ID] = true
			}
			add(RoleAssistant, anthropicBlock{Raw: item.Opaque}, false)
		case item.Call != nil:
			if carried[item.Call.ID] {
				continue
			}
			add(RoleAssistant, anthropicBlock{
				Type: "tool_use", ID: item.Call.ID, Name: item.Call.Name,
				Input: toolInput(item.Call.Arguments),
			}, false)
		case item.CallOutput != nil:
			output := item.CallOutput.Output
			if strings.TrimSpace(output) == "" {
				output = emptyCallOutput
			}
			add(RoleUser, anthropicBlock{
				Type: "tool_result", ToolUseID: item.CallOutput.CallID, Content: output,
			}, true)
		case item.Role == RoleAssistant:
			if item.Text != "" {
				add(RoleAssistant, anthropicBlock{Type: "text", Text: item.Text}, false)
			}
		default:
			for _, block := range anthropicUserBlocks(input, item, n == 0) {
				add(RoleUser, block, false)
			}
		}
	}
	if len(turn.head)+len(turn.tail) > 0 {
		messages = append(messages, turn.message())
	}

	for n := len(messages) - 1; n >= 0; n-- {
		if messages[n].Role != RoleUser {
			continue
		}
		last := &messages[n].Content[len(messages[n].Content)-1]
		if last.CacheControl == nil {
			last.CacheControl = ephemeral()
		}
		break
	}
	if messages == nil {
		messages = []anthropicMessage{}
	}
	return messages
}

var anthropicCarried = map[string]bool{
	"thinking": true, "redacted_thinking": true, "text": true, "tool_use": true,
}

func anthropicUserBlocks(input ModelInput, item Item, first bool) []anthropicBlock {
	var blocks []anthropicBlock
	if item.ImageBase64 != "" {
		mime := item.ImageMIME
		if mime == "" {
			mime = "image/png"
		}
		blocks = append(blocks, anthropicBlock{Type: "image", Source: &anthropicImageSource{
			Type: "base64", MediaType: mime, Data: item.ImageBase64,
		}})
	}
	text := item.Text
	if text == "" {
		return blocks
	}
	at := input.CacheBoundary
	if !first || at <= 0 || at > len(text) {
		return append(blocks, anthropicBlock{Type: "text", Text: text})
	}
	for at < len(text) && !utf8.RuneStart(text[at]) {
		at--
	}
	if at <= 0 {
		return append(blocks, anthropicBlock{Type: "text", Text: text})
	}
	blocks = append(blocks, anthropicBlock{Type: "text", Text: text[:at], CacheControl: ephemeral()})
	if at < len(text) {
		blocks = append(blocks, anthropicBlock{Type: "text", Text: text[at:]})
	}
	return blocks
}

func toolInput(arguments json.RawMessage) json.RawMessage {
	trimmed := bytes.TrimSpace(arguments)
	if len(trimmed) == 0 || trimmed[0] != '{' || !json.Valid(trimmed) {
		return json.RawMessage("{}")
	}
	return append(json.RawMessage(nil), trimmed...)
}

func (p *AnthropicProvider) Complete(ctx context.Context, input ModelInput, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	if input.WebSearch {
		return ModelOutput{}, ErrNoWebSearch(p.ID())
	}
	started := time.Now()
	ctx, done := context.WithTimeout(ctx, CallDeadline())
	defer done()
	body, err := json.Marshal(BuildAnthropicRequest(input, model))
	if err != nil {
		return ModelOutput{}, err
	}

	out, err := p.attempt(ctx, body, model, onStream)
	var failure *anthropicFailure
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
		out, err = p.attempt(ctx, body, model, onStream)
	}
	out.DurationMs = time.Since(started).Milliseconds()
	return out, err
}

func (p *AnthropicProvider) attempt(ctx context.Context, body []byte, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	req, err := p.request(ctx, http.MethodPost, "/v1/messages", body)
	if err != nil {
		return ModelOutput{}, err
	}
	req.Header.Set("accept", "text/event-stream")
	req.Header.Set("anthropic-beta", anthropicBindingBeta)
	resp, err := doerOr(p.HTTP).Do(req)
	if err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return ModelOutput{}, &anthropicFailure{body: fmt.Sprintf(
				"the model call did not come back inside %s (%s)", CallDeadline(), EnvCallDeadline)}
		}
		return ModelOutput{}, &anthropicFailure{body: err.Error()}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 4000))
		return ModelOutput{}, newAnthropicFailure(resp.StatusCode, string(raw))
	}
	return p.readStream(resp.Body, model, onStream)
}

type anthropicUsage struct {
	InputTokens              *int `json:"input_tokens"`
	OutputTokens             *int `json:"output_tokens"`
	CacheCreationInputTokens *int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     *int `json:"cache_read_input_tokens"`
}

func (u *anthropicUsage) merge(next *anthropicUsage) {
	if next == nil {
		return
	}
	for _, pair := range []struct {
		into **int
		from *int
	}{
		{&u.InputTokens, next.InputTokens},
		{&u.OutputTokens, next.OutputTokens},
		{&u.CacheCreationInputTokens, next.CacheCreationInputTokens},
		{&u.CacheReadInputTokens, next.CacheReadInputTokens},
	} {
		if pair.from != nil {
			*pair.into = pair.from
		}
	}
}

func (u anthropicUsage) usage() *Usage {
	n := func(v *int) int {
		if v == nil {
			return 0
		}
		return *v
	}
	read := n(u.CacheReadInputTokens)
	return &Usage{
		InputTokens:     n(u.InputTokens) + read + n(u.CacheCreationInputTokens),
		OutputTokens:    n(u.OutputTokens),
		CacheReadTokens: read,
	}
}

type anthropicStopDetails struct {
	Category    string `json:"category"`
	Explanation string `json:"explanation"`
}

type anthropicEvent struct {
	Type  string `json:"type"`
	Index int    `json:"index"`

	Message *struct {
		Model                string                    `json:"model"`
		Usage                *anthropicUsage           `json:"usage"`
		InputTransformations []anthropicTransformation `json:"input_transformations"`
	} `json:"message"`

	ContentBlock *anthropicContent `json:"content_block"`

	Delta *struct {
		Type        string                `json:"type"`
		Text        string                `json:"text"`
		Thinking    string                `json:"thinking"`
		Signature   string                `json:"signature"`
		PartialJSON string                `json:"partial_json"`
		StopReason  string                `json:"stop_reason"`
		StopDetails *anthropicStopDetails `json:"stop_details"`
	} `json:"delta"`

	StopDetails          *anthropicStopDetails     `json:"stop_details"`
	Usage                *anthropicUsage           `json:"usage"`
	InputTransformations []anthropicTransformation `json:"input_transformations"`

	Error *anthropicErrorBody `json:"error"`
}

type anthropicTransformation struct {
	Type   string `json:"type"`
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

type anthropicContent struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	Thinking  string          `json:"thinking"`
	Signature string          `json:"signature"`
	Data      string          `json:"data"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`

	partial strings.Builder
}

func (c *anthropicContent) raw() json.RawMessage {
	var block any
	switch c.Type {
	case "thinking":
		block = struct {
			Type      string `json:"type"`
			Thinking  string `json:"thinking"`
			Signature string `json:"signature"`
		}{c.Type, c.Thinking, c.Signature}
	case "redacted_thinking":
		block = struct {
			Type string `json:"type"`
			Data string `json:"data"`
		}{c.Type, c.Data}
	case "text":
		block = struct {
			Type string `json:"type"`
			Text string `json:"text"`
		}{c.Type, c.Text}
	case "tool_use":
		block = struct {
			Type  string          `json:"type"`
			ID    string          `json:"id"`
			Name  string          `json:"name"`
			Input json.RawMessage `json:"input"`
		}{c.Type, c.ID, c.Name, c.Input}
	default:
		return nil
	}
	raw, _ := json.Marshal(block)
	return raw
}

func (p *AnthropicProvider) readStream(r io.Reader, model string, onStream func(StreamEvent)) (ModelOutput, error) {
	out := ModelOutput{Provider: p.ID(), Model: model}
	blocks := map[int]*anthropicContent{}
	var usage anthropicUsage
	var details *anthropicStopDetails
	var transformations []anthropicTransformation
	var streamErr *anthropicFailure
	stopped := false

	err := readSSE(r, func(payload string) error {
		var event anthropicEvent
		if json.Unmarshal([]byte(payload), &event) != nil {
			return nil
		}
		switch event.Type {
		case "message_start":
			if event.Message != nil {
				if event.Message.Model != "" {
					out.Model = event.Message.Model
				}
				usage.merge(event.Message.Usage)
				transformations = event.Message.InputTransformations
			}
		case "content_block_start":
			if event.ContentBlock != nil {
				block := event.ContentBlock
				if block.Type == "tool_use" {
					block.Input = nil
				}
				blocks[event.Index] = block
				if block.Type == "text" && block.Text != "" && onStream != nil {
					onStream(TextEvent(block.Text))
				}
			}
		case "content_block_delta":
			block := blocks[event.Index]
			if block == nil || event.Delta == nil {
				return nil
			}
			switch event.Delta.Type {
			case "text_delta":
				block.Text += event.Delta.Text
				if event.Delta.Text != "" && onStream != nil {
					onStream(TextEvent(event.Delta.Text))
				}
			case "thinking_delta":
				block.Thinking += event.Delta.Thinking
			case "signature_delta":
				block.Signature += event.Delta.Signature
			case "input_json_delta":
				block.partial.WriteString(event.Delta.PartialJSON)
			}
		case "message_delta":
			if event.Delta != nil {
				if event.Delta.StopReason != "" {
					out.StopReason = event.Delta.StopReason
				}
				if event.Delta.StopDetails != nil {
					details = event.Delta.StopDetails
				}
			}
			if event.StopDetails != nil {
				details = event.StopDetails
			}
			usage.merge(event.Usage)
			if event.InputTransformations != nil {
				transformations = event.InputTransformations
			}
		case "message_stop":
			stopped = true
		case "error":
			streamErr = &anthropicFailure{status: http.StatusBadGateway, parsed: event.Error}
			if event.Error != nil {
				streamErr.status = anthropicErrorStatus(event.Error.Type)
			} else {
				streamErr.body = payload
			}
		}
		return nil
	})
	if err != nil {
		return ModelOutput{}, &anthropicFailure{status: http.StatusBadGateway, body: err.Error()}
	}
	if streamErr != nil {
		return ModelOutput{}, streamErr
	}
	out.Usage = usage.usage()
	if out.StopReason == "refusal" {
		return ModelOutput{Provider: out.Provider, Model: out.Model, Usage: out.Usage,
			StopReason: out.StopReason}, &anthropicRefusal{details: details}
	}
	if !stopped {
		return ModelOutput{}, &anthropicFailure{
			status: http.StatusBadGateway, body: "the stream ended without a reply",
		}
	}

	order := make([]int, 0, len(blocks))
	for index := range blocks {
		order = append(order, index)
	}
	sort.Ints(order)
	var text strings.Builder
	for _, index := range order {
		block := blocks[index]
		switch block.Type {
		case "text":
			text.WriteString(block.Text)
		case "thinking":
			if summary := strings.TrimSpace(block.Thinking); summary != "" {
				out.Reasoning = append(out.Reasoning, summary)
			}
		case "tool_use":
			block.Input = toolInput(json.RawMessage(block.partial.String()))
			out.Calls = append(out.Calls, FunctionCall{ID: block.ID, Name: block.Name, Arguments: block.Input})
		}
	}
	out.Text = text.String()
	dropped := 0
	for _, change := range transformations {
		if change.Type == "thinking_dropped" {
			dropped++
		}
	}
	if dropped > 0 {
		out.Params = map[string]any{"thinking_dropped": dropped}
	}

	// For a reply with calls, Carry gets every block, so the next request sends
	// that assistant turn back whole. For a reply without calls, Carry gets the
	// thinking blocks and the runner appends the text after them.
	if len(out.Calls) > 0 || strings.TrimSpace(out.Text) != "" {
		for _, index := range order {
			block := blocks[index]
			thinking := block.Type == "thinking" || block.Type == "redacted_thinking"
			if (!thinking && len(out.Calls) == 0) || (block.Type == "text" && block.Text == "") {
				continue
			}
			if raw := block.raw(); raw != nil {
				out.Carry = append(out.Carry, raw)
			}
		}
	}
	return out, nil
}

func (p *AnthropicProvider) ListModels(ctx context.Context) ([]string, error) {
	var ids []string
	after := ""
	for {
		query := url.Values{"limit": {"1000"}}
		if after != "" {
			query.Set("after_id", after)
		}
		req, err := p.request(ctx, http.MethodGet, "/v1/models?"+query.Encode(), nil)
		if err != nil {
			return nil, err
		}
		resp, err := doerOr(p.HTTP).Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode != http.StatusOK {
			err := httpError(p.ID(), resp)
			resp.Body.Close()
			return nil, err
		}
		var page struct {
			Data []struct {
				ID string `json:"id"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		err = json.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}
		for _, m := range page.Data {
			ids = append(ids, m.ID)
		}
		if !page.HasMore || page.LastID == "" || page.LastID == after {
			return ids, nil
		}
		after = page.LastID
	}
}

type anthropicErrorBody struct {
	Type    string `json:"type"`
	Message string `json:"message"`
}

type anthropicFailure struct {
	status int
	body   string
	parsed *anthropicErrorBody
}

func newAnthropicFailure(status int, body string) *anthropicFailure {
	failure := &anthropicFailure{status: status, body: strings.TrimSpace(body)}
	var envelope struct {
		Error *anthropicErrorBody `json:"error"`
	}
	if json.Unmarshal([]byte(body), &envelope) == nil && envelope.Error != nil {
		failure.parsed = envelope.Error
	}
	return failure
}

// A mid-stream error event has a type and no status; these are the statuses
// api/errors lists for the same types.
func anthropicErrorStatus(kind string) int {
	switch kind {
	case "overloaded_error":
		return 529
	case "rate_limit_error":
		return http.StatusTooManyRequests
	case "api_error":
		return http.StatusInternalServerError
	case "invalid_request_error":
		return http.StatusBadRequest
	}
	return http.StatusBadGateway
}

func (f *anthropicFailure) Error() string {
	return fmt.Sprintf("%s: %d: %s", ProviderAnthropic, f.status, f.message())
}

func (f *anthropicFailure) message() string {
	if f.parsed != nil && strings.TrimSpace(f.parsed.Message) != "" {
		return strings.TrimSpace(f.parsed.Message)
	}
	if f.body != "" {
		return f.body
	}
	return http.StatusText(f.status)
}

func (f *anthropicFailure) Rejected() bool {
	return f.status >= 400 && f.status < 500 &&
		f.status != http.StatusUnauthorized &&
		f.status != http.StatusForbidden &&
		f.status != http.StatusTooManyRequests
}

func (f *anthropicFailure) worthRetrying() bool {
	return f.status == 0 || f.status == http.StatusTooManyRequests || f.status >= 500
}

type anthropicRefusal struct {
	details *anthropicStopDetails
}

func (r *anthropicRefusal) Error() string {
	said := ProviderAnthropic + ": the model declined the request (stop_reason refusal"
	if r.details != nil && r.details.Category != "" {
		said += ", category " + r.details.Category
	}
	said += ")"
	if r.details != nil && strings.TrimSpace(r.details.Explanation) != "" {
		said += ": " + strings.TrimSpace(r.details.Explanation)
	}
	return said
}
