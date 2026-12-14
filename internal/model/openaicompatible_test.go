package model

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

type openAICall struct {
	header http.Header
	body   string
}

type openAIEndpoint struct {
	mu    sync.Mutex
	calls []openAICall
	reply func(n int, w http.ResponseWriter)
}

func (e *openAIEndpoint) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(r.Body)
	e.mu.Lock()
	e.calls = append(e.calls, openAICall{header: r.Header.Clone(), body: string(body)})
	n := len(e.calls)
	e.mu.Unlock()
	e.reply(n, w)
}

func (e *openAIEndpoint) call(t *testing.T, n int) openAICall {
	t.Helper()
	e.mu.Lock()
	defer e.mu.Unlock()
	if len(e.calls) < n {
		t.Fatalf("wanted call %d, the endpoint saw %d", n, len(e.calls))
	}
	return e.calls[n-1]
}

func (c openAICall) sent(t *testing.T) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(c.body), &body); err != nil {
		t.Fatalf("the request was not JSON: %v\n%s", err, c.body)
	}
	return body
}

func newOpenAIEndpoint(t *testing.T, reply func(n int, w http.ResponseWriter)) (*openAIEndpoint, string) {
	t.Helper()
	endpoint := &openAIEndpoint{reply: reply}
	server := httptest.NewServer(endpoint)
	t.Cleanup(server.Close)
	return endpoint, server.URL
}

func answerJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = io.WriteString(w, body)
}

const oneToolCall = `{"id":"chatcmpl-1","model":"qwen/qwen3-max","choices":[{"index":0,` +
	`"message":{"role":"assistant","content":null,"tool_calls":[{"id":"call_1","type":"function",` +
	`"function":{"name":"search","arguments":"{\"query\":\"wildfire satellites\"}"}}]},` +
	`"finish_reason":"tool_calls"}],` +
	`"usage":{"prompt_tokens":1200,"completion_tokens":48,"prompt_tokens_details":{"cached_tokens":900}}}`

func TestChatCompletionsRunsTools(t *testing.T) {
	clearEnv(t)
	endpoint, url := newOpenAIEndpoint(t, func(_ int, w http.ResponseWriter) {
		answerJSON(w, oneToolCall)
	})
	provider := NewOpenAICompatibleProvider("sk-test", url)

	parallel := false
	conv := []Item{
		UserItem("do the step"),
		CallItem(FunctionCall{ID: "call_0", Name: "fetch", Arguments: json.RawMessage(`{"id":"a1"}`)}),
		OutputItem("call_0", "the page loaded"),

		{Opaque: json.RawMessage(`{"type":"reasoning","encrypted_content":"OPAQUE"}`)},
	}
	out, err := provider.Complete(context.Background(), ModelInput{
		System: "SYSTEM", Items: conv, Tools: toolsFor(),
		ToolChoice: ToolChoiceRequired, ParallelToolCalls: &parallel,
	}, "qwen/qwen3-max", nil)
	if err != nil {
		t.Fatal(err)
	}

	body := endpoint.call(t, 1).sent(t)

	tools, _ := body["tools"].([]any)
	if len(tools) != 1 {
		t.Fatalf("tools = %v", body["tools"])
	}
	fn, _ := tools[0].(map[string]any)["function"].(map[string]any)
	if tools[0].(map[string]any)["type"] != "function" || fn["name"] != "search" {
		t.Errorf("the tool went out in the wrong shape: %v", tools[0])
	}
	if _, sent := fn["strict"]; sent {
		t.Error("strict went out to an endpoint that was never said to accept it")
	}
	schema, _ := fn["parameters"].(map[string]any)
	if schema["additionalProperties"] != false {
		t.Errorf("the schema was not strict-shaped: %v", schema)
	}
	if _, kept := schema["$schema"]; kept {
		t.Error("the dialect marker survived Strictify")
	}

	if body["tool_choice"] != "required" {
		t.Errorf("tool_choice = %v", body["tool_choice"])
	}
	if body["parallel_tool_calls"] != false {
		t.Errorf("parallel_tool_calls = %v", body["parallel_tool_calls"])
	}
	if body["stream"] != false {
		t.Errorf("a call carrying tools was streamed: %v", body["stream"])
	}
	if _, ok := body["plugins"]; ok {
		t.Error("a call that asked for no search carried the web plugin")
	}

	messages, _ := body["messages"].([]any)
	if len(messages) != 4 {
		t.Fatalf("messages = %d, want 4 (the opaque item is dropped):\n%s",
			len(messages), endpoint.call(t, 1).body)
	}
	roles := []string{}
	for _, raw := range messages {
		roles = append(roles, raw.(map[string]any)["role"].(string))
	}
	if strings.Join(roles, ",") != "system,user,assistant,tool" {
		t.Errorf("roles = %v", roles)
	}
	if messages[0].(map[string]any)["content"] != "SYSTEM" {
		t.Errorf("the system prompt is a message here: %v", messages[0])
	}
	assistant := messages[2].(map[string]any)
	calls, _ := assistant["tool_calls"].([]any)
	if len(calls) != 1 {
		t.Fatalf("the prior call did not go back as tool_calls: %v", assistant)
	}
	made := calls[0].(map[string]any)
	madeFn := made["function"].(map[string]any)
	if made["id"] != "call_0" || made["type"] != "function" ||
		madeFn["name"] != "fetch" || madeFn["arguments"] != `{"id":"a1"}` {
		t.Errorf("the prior call went out wrong: %v", made)
	}
	answer := messages[3].(map[string]any)
	if answer["tool_call_id"] != "call_0" || answer["content"] != "the page loaded" {
		t.Errorf("the output that answered it went out wrong: %v", answer)
	}
	if strings.Contains(endpoint.call(t, 1).body, "OPAQUE") {
		t.Error("another API's reasoning item was sent to a chat-completions endpoint")
	}

	if len(out.Calls) != 1 {
		t.Fatalf("calls = %v", out.Calls)
	}
	if out.Calls[0].ID != "call_1" || out.Calls[0].Name != "search" ||
		string(out.Calls[0].Arguments) != `{"query":"wildfire satellites"}` {
		t.Errorf("the call came back wrong: %+v", out.Calls[0])
	}
	if out.Provider != ProviderOpenAICompatible || out.Model != "qwen/qwen3-max" {
		t.Errorf("provider = %q, model = %q", out.Provider, out.Model)
	}
	if out.StopReason != "tool_calls" {
		t.Errorf("stop reason = %q", out.StopReason)
	}
	if out.Usage == nil || out.Usage.InputTokens != 1200 ||
		out.Usage.OutputTokens != 48 || out.Usage.CacheReadTokens != 900 {
		t.Errorf("usage = %+v", out.Usage)
	}

	if host, _ := out.Params["endpoint"].(string); host == "" ||
		!strings.Contains(url, host) {
		t.Errorf("params = %v, want the endpoint host out of %s", out.Params, url)
	}
}

func TestChatCompletionsLeavesACallWrittenAsTextAlone(t *testing.T) {
	clearEnv(t)
	for _, content := range []string{
		"Let me look that up.\n<tool_call>\n" +
			`{"name": "search", "arguments": {"query": "wildfire satellites"}}` +
			"\n</tool_call>",
		`{"name": "search", "arguments": {"query": "wildfire satellites"}}`,
		"```json\n" +
			`{"name": "search", "arguments": "{\"query\": \"wildfire satellites\"}"}` +
			"\n```",
		"I could not find it.",
	} {
		_, url := newOpenAIEndpoint(t, func(_ int, w http.ResponseWriter) {
			answerJSON(w, replyWithContent(t, content))
		})
		out, err := NewOpenAICompatibleProvider("k", url).Complete(context.Background(),
			ModelInput{System: "s", Items: []Item{UserItem("go")}, Tools: toolsFor()}, "m", nil)
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Calls) != 0 {
			t.Errorf("calls = %+v, want none manufactured out of %q", out.Calls, content)
		}
		if out.Text != content {
			t.Errorf("text = %q, want the prose verbatim: %q", out.Text, content)
		}
		if out.StopReason != "stop" {
			t.Errorf("stop reason = %q, want the endpoint's own stop reason", out.StopReason)
		}
	}
}

func replyWithContent(t *testing.T, content string) string {
	t.Helper()
	encoded, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	return `{"model":"m","choices":[{"message":{"role":"assistant","content":` +
		string(encoded) + `},"finish_reason":"stop"}]}`
}

func TestChatCompletionsUnescapesTheArgumentsOnce(t *testing.T) {
	if got := string(decodeArguments(json.RawMessage(`"{\"a\":1}"`))); got != `{"a":1}` {
		t.Errorf("escaped: %s", got)
	}
	if got := string(decodeArguments(json.RawMessage(`{"a":1}`))); got != `{"a":1}` {
		t.Errorf("object: %s", got)
	}
	for _, empty := range []string{`""`, `null`, ``} {
		if got := string(decodeArguments(json.RawMessage(empty))); got != "{}" {
			t.Errorf("%q: %s", empty, got)
		}
	}
}

func TestTheWebToolIsOpenRoutersPluginThereAndARefusalElsewhere(t *testing.T) {
	clearEnv(t)
	endpoint, url := newOpenAIEndpoint(t, func(_ int, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"a result\"}}]}\n\n"+
			"data: [DONE]\n\n")
	})

	elsewhere := NewOpenAICompatibleProvider("k", url)
	if elsewhere.isOpenRouter() {
		t.Fatal("a httptest server read as OpenRouter")
	}
	_, err := elsewhere.Complete(context.Background(), ModelInput{
		System: "You are a web search.", User: "Search the web for: x", WebSearch: true,
	}, "m", nil)
	if err == nil || !strings.Contains(err.Error(), "web search is not available on this provider") {
		t.Fatalf("err = %v — a provider with no search must refuse", err)
	}
	endpoint.mu.Lock()
	seen := len(endpoint.calls)
	endpoint.mu.Unlock()
	if seen != 0 {
		t.Error("the refusal still called the endpoint")
	}

	request := NewOpenRouterProvider("k").BuildOpenAIRequest(
		ModelInput{System: "You are a web search.", User: "Search the web for: x", WebSearch: true}, "m")
	if len(request.Plugins) != 1 || request.Plugins[0].ID != "web" {
		t.Errorf("plugins = %+v", request.Plugins)
	}

	plain := NewOpenRouterProvider("k").BuildOpenAIRequest(ModelInput{User: "hello"}, "m")
	if len(plain.Plugins) != 0 {
		t.Errorf("plugins = %+v on a call that asked for no search", plain.Plugins)
	}

	if NewOpenRouterProvider("k").Headers["X-Title"] != "errata-agent" {
		t.Error("OpenRouter lost its attribution headers")
	}
	if len(NewOpenAICompatibleProvider("k", "https://api.groq.com/openai/v1").Headers) != 0 {
		t.Error("OpenRouter's headers went to somebody else")
	}
}

func TestAChatCompletionWithNoToolsIsStillStreamed(t *testing.T) {
	clearEnv(t)
	endpoint, url := newOpenAIEndpoint(t, func(_ int, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, frame := range []string{
			`{"model":"m-1","choices":[{"delta":{"content":"<plan"}}]}`,
			`{"model":"m-1","choices":[{"delta":{"content":"/>"},"finish_reason":"stop"}]}`,
			`{"model":"m-1","choices":[],"usage":{"prompt_tokens":10,"completion_tokens":2,` +
				`"prompt_tokens_details":{"cached_tokens":8}}}`,
			`[DONE]`,
		} {
			_, _ = io.WriteString(w, "data: "+frame+"\n\n")
		}
	})
	var streamed []string
	out, err := NewOpenAICompatibleProvider("k", url).Complete(context.Background(),
		ModelInput{System: "s", User: "plan it"}, "m", func(e StreamEvent) {
			if e.Type == EventText {
				streamed = append(streamed, e.Text)
			}
		})
	if err != nil {
		t.Fatal(err)
	}
	if out.Text != "<plan/>" || strings.Join(streamed, "") != "<plan/>" {
		t.Errorf("text = %q, streamed = %v", out.Text, streamed)
	}
	if out.Model != "m-1" || out.StopReason != "stop" {
		t.Errorf("model = %q, stop = %q", out.Model, out.StopReason)
	}
	if out.Usage == nil || out.Usage.CacheReadTokens != 8 {
		t.Errorf("usage = %+v", out.Usage)
	}
	if body := endpoint.call(t, 1).sent(t); body["stream"] != true {
		t.Errorf("stream = %v", body["stream"])
	}
}

func TestChatCompletionsRetriesA5xxAndNeverA4xx(t *testing.T) {
	clearEnv(t)
	noRetryPauses(t)

	calls := 0
	_, url := newOpenAIEndpoint(t, func(n int, w http.ResponseWriter) {
		calls = n
		if n <= 2 {
			w.WriteHeader(http.StatusBadGateway)
			_, _ = io.WriteString(w, "upstream is down")
			return
		}
		answerJSON(w, oneToolCall)
	})
	out, err := NewOpenAICompatibleProvider("k", url).Complete(context.Background(),
		ModelInput{System: "s", Items: []Item{UserItem("go")}, Tools: toolsFor()}, "m", nil)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 3 || len(out.Calls) != 1 {
		t.Errorf("calls = %d, out = %+v", calls, out.Calls)
	}

	calls = 0
	_, url = newOpenAIEndpoint(t, func(n int, w http.ResponseWriter) {
		calls = n
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"error":{"message":"no such model"}}`)
	})
	_, err = NewOpenAICompatibleProvider("k", url).Complete(context.Background(),
		ModelInput{System: "s", Items: []Item{UserItem("go")}, Tools: toolsFor()}, "m", nil)
	if err == nil || !strings.Contains(err.Error(), "no such model") {
		t.Fatalf("err = %v", err)
	}
	if calls != 1 {
		t.Errorf("calls = %d — a refusal about the request was retried", calls)
	}
	if !IsRejected(err) {
		t.Error("a 400 was not classed as the fault of what we sent")
	}
}

func TestAChatCaptionlessPictureIsOneImagePartAndEveryTextPartHasText(t *testing.T) {
	messages := openAIMessages(ModelInput{System: "s", Items: []Item{
		ImageItem("", "QUJD", "image/jpeg", "channel/media/m1.jpg"),
		ImageItem("here is the bill", "QUJD", "image/jpeg", "channel/media/m2.jpg"),
		UserItem(""),
	}})
	raw, err := json.Marshal(messages)
	if err != nil {
		t.Fatal(err)
	}
	var wire []struct {
		Content json.RawMessage `json:"content"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		t.Fatal(err)
	}
	if len(wire) != 4 {
		t.Fatalf("messages = %d, want 4", len(wire))
	}
	var parts [][]map[string]any
	for _, message := range wire[1:] {
		var content []map[string]any
		if err := json.Unmarshal(message.Content, &content); err != nil {
			t.Fatal(err)
		}
		for _, part := range content {
			_, hasText := part["text"]
			if part["type"] == "text" && !hasText {
				t.Errorf("text part without a text key: %v", part)
			}
			if part["type"] == "image_url" && hasText {
				t.Errorf("image part with a text key: %v", part)
			}
		}
		parts = append(parts, content)
	}
	if len(parts[0]) != 1 || parts[0][0]["type"] != "image_url" {
		t.Errorf("captionless picture = %v", parts[0])
	}
	if len(parts[1]) != 2 || parts[1][1]["text"] != "here is the bill" {
		t.Errorf("captioned picture = %v", parts[1])
	}
	if len(parts[2]) != 1 || parts[2][0]["type"] != "text" || parts[2][0]["text"] != "" {
		t.Errorf("empty user item = %v", parts[2])
	}
}
