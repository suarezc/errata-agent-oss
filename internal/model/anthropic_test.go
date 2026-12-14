package model

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func anthropicSSE(w http.ResponseWriter, events ...string) {
	w.Header().Set("Content-Type", "text/event-stream")
	for _, event := range events {
		var head struct {
			Type string `json:"type"`
		}
		_ = json.Unmarshal([]byte(event), &head)
		_, _ = io.WriteString(w, "event: "+head.Type+"\ndata: "+event+"\n\n")
	}
}

// The stream of a reply that thinks, says a line and calls one tool, in the
// event shapes of Anthropic's streaming API.
var thinkTextCall = []string{
	`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude-haiku-5-5","stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":10,"cache_creation_input_tokens":200,"cache_read_input_tokens":3000,"output_tokens":1}}}`,
	`{"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"The owner asked for "}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"the weather."}}`,
	`{"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"EqQBCgIYAhIM"}}`,
	`{"type":"content_block_stop","index":0}`,
	`{"type":"ping"}`,
	`{"type":"content_block_start","index":1,"content_block":{"type":"text","text":""}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":"Checking"}}`,
	`{"type":"content_block_delta","index":1,"delta":{"type":"text_delta","text":" now."}}`,
	`{"type":"content_block_stop","index":1}`,
	`{"type":"content_block_start","index":2,"content_block":{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{}}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":""}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":"{\"location\":"}}`,
	`{"type":"content_block_delta","index":2,"delta":{"type":"input_json_delta","partial_json":" \"Lisbon\"}"}}`,
	`{"type":"content_block_stop","index":2}`,
	`{"type":"message_delta","delta":{"stop_reason":"tool_use","stop_sequence":null},"usage":{"output_tokens":89}}`,
	`{"type":"message_stop"}`,
}

func anthropicProvider(t *testing.T, reply func(n int, w http.ResponseWriter)) (*openAIEndpoint, *AnthropicProvider) {
	t.Helper()
	endpoint, url := newOpenAIEndpoint(t, reply)
	return endpoint, NewAnthropicProvider("sk-ant-test", url)
}

func sentMessages(t *testing.T, body map[string]any) []map[string]any {
	t.Helper()
	raw, _ := json.Marshal(body["messages"])
	var messages []map[string]any
	if err := json.Unmarshal(raw, &messages); err != nil {
		t.Fatal(err)
	}
	return messages
}

func blocksOf(message map[string]any) []map[string]any {
	var out []map[string]any
	for _, block := range message["content"].([]any) {
		out = append(out, block.(map[string]any))
	}
	return out
}

func TestAnthropicReadsThinkingTextAndACallFromTheStream(t *testing.T) {
	var streamed strings.Builder
	endpoint, provider := anthropicProvider(t, func(_ int, w http.ResponseWriter) {
		anthropicSSE(w, thinkTextCall...)
	})
	out, err := provider.Complete(context.Background(), ModelInput{User: "weather?"}, "claude-haiku-5-5",
		func(e StreamEvent) { streamed.WriteString(e.Text) })
	if err != nil {
		t.Fatal(err)
	}
	if out.Text != "Checking now." || streamed.String() != "Checking now." {
		t.Errorf("text = %q, streamed %q", out.Text, streamed.String())
	}
	if len(out.Calls) != 1 || out.Calls[0].ID != "toolu_1" || out.Calls[0].Name != "get_weather" ||
		string(out.Calls[0].Arguments) != `{"location": "Lisbon"}` {
		t.Errorf("calls = %+v", out.Calls)
	}
	if len(out.Reasoning) != 1 || out.Reasoning[0] != "The owner asked for the weather." {
		t.Errorf("reasoning = %q", out.Reasoning)
	}
	if out.StopReason != "tool_use" || out.Model != "claude-haiku-5-5" || out.Provider != ProviderAnthropic {
		t.Errorf("stop %q model %q provider %q", out.StopReason, out.Model, out.Provider)
	}

	call := endpoint.call(t, 1)
	if call.header.Get("x-api-key") != "sk-ant-test" || call.header.Get("anthropic-version") != "2023-06-01" ||
		call.header.Get("anthropic-beta") != "thinking-binding-controls-2026-08-01" {
		t.Errorf("headers = %v", call.header)
	}
	if !strings.Contains(call.body, `"stream":true`) {
		t.Errorf("the request has to stream: %s", call.body)
	}
}

func TestAnthropicUsageCountsCacheReadsAndWritesAsInput(t *testing.T) {
	_, provider := anthropicProvider(t, func(_ int, w http.ResponseWriter) {
		anthropicSSE(w, thinkTextCall...)
	})
	out, err := provider.Complete(context.Background(), ModelInput{User: "weather?"}, "claude-haiku-5-5", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := Usage{InputTokens: 10 + 200 + 3000, OutputTokens: 89, CacheReadTokens: 3000}
	if out.Usage == nil || *out.Usage != want {
		t.Errorf("usage = %+v, want %+v", out.Usage, want)
	}
}

func TestAnthropicSendsThinkingBackVerbatimWithTheCall(t *testing.T) {
	endpoint, provider := anthropicProvider(t, func(_ int, w http.ResponseWriter) {
		anthropicSSE(w, thinkTextCall...)
	})
	first, err := provider.Complete(context.Background(), ModelInput{User: "weather?"}, "claude-haiku-5-5", nil)
	if err != nil {
		t.Fatal(err)
	}
	wantCarry := []string{
		`{"type":"thinking","thinking":"The owner asked for the weather.","signature":"EqQBCgIYAhIM"}`,
		`{"type":"text","text":"Checking now."}`,
		`{"type":"tool_use","id":"toolu_1","name":"get_weather","input":{"location":"Lisbon"}}`,
	}
	if len(first.Carry) != len(wantCarry) {
		t.Fatalf("carry = %d blocks, want %d", len(first.Carry), len(wantCarry))
	}
	for n, want := range wantCarry {
		if string(first.Carry[n]) != want {
			t.Errorf("carry %d = %s, want %s", n, first.Carry[n], want)
		}
	}

	items := []Item{UserItem("weather?")}
	for _, raw := range first.Carry {
		items = append(items, Item{Opaque: raw})
	}
	items = append(items, CallItem(first.Calls[0]), OutputItem("toolu_1", "18C, clear"))
	if _, err := provider.Complete(context.Background(), ModelInput{Items: items}, "claude-haiku-5-5", nil); err != nil {
		t.Fatal(err)
	}

	messages := sentMessages(t, endpoint.call(t, 2).sent(t))
	if len(messages) != 3 || messages[1]["role"] != RoleAssistant {
		t.Fatalf("messages = %v", messages)
	}
	raw, _ := json.Marshal(messages[1]["content"])
	var assistant []json.RawMessage
	_ = json.Unmarshal(raw, &assistant)
	if len(assistant) != 3 {
		t.Fatalf("the assistant turn has to go back whole, once: %s", raw)
	}
	for n, want := range wantCarry {
		if !jsonEqual(t, assistant[n], json.RawMessage(want)) {
			t.Errorf("assistant block %d = %s, want %s", n, assistant[n], want)
		}
	}
	result := blocksOf(messages[2])[0]
	if result["type"] != "tool_result" || result["tool_use_id"] != "toolu_1" || result["content"] != "18C, clear" {
		t.Errorf("tool result = %v", result)
	}
}

func jsonEqual(t *testing.T, a, b json.RawMessage) bool {
	t.Helper()
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return false
	}
	xs, _ := json.Marshal(x)
	ys, _ := json.Marshal(y)
	return string(xs) == string(ys)
}

func TestAnthropicUserTextAfterToolOutputsJoinsTheResultsMessageAfterThem(t *testing.T) {
	call1 := FunctionCall{ID: "toolu_1", Name: "look", Arguments: json.RawMessage(`{}`)}
	call2 := FunctionCall{ID: "toolu_2", Name: "read", Arguments: json.RawMessage(`{"path":"a"}`)}
	use1, _ := json.Marshal(map[string]any{"type": "tool_use", "id": "toolu_1", "name": "look", "input": map[string]any{}})
	use2, _ := json.Marshal(map[string]any{"type": "tool_use", "id": "toolu_2", "name": "read", "input": map[string]any{"path": "a"}})
	input := ModelInput{Items: []Item{
		UserItem("the task"),
		{Opaque: use1}, {Opaque: use2},
		CallItem(call1), OutputItem("toolu_1", "a page"),
		ImageItem("the screen", OnePixelPNGBase64, "image/png", ""),
		CallItem(call2), OutputItem("toolu_2", ""),
		UserItem("a new message from the owner"),
	}}
	messages := BuildAnthropicRequest(input, "claude-haiku-5-5").Messages
	if len(messages) != 3 {
		raw, _ := json.Marshal(messages)
		t.Fatalf("want user, assistant, user; got %s", raw)
	}
	if got := messages[1].Content; len(got) != 2 {
		t.Fatalf("both calls go in the one assistant turn, once each: %+v", got)
	}
	var kinds []string
	for _, block := range messages[2].Content {
		kinds = append(kinds, block.Type)
	}
	if strings.Join(kinds, ",") != "tool_result,tool_result,image,text,text" {
		t.Errorf("user turn blocks = %v", kinds)
	}
	if messages[2].Content[1].Content != emptyCallOutput {
		t.Errorf("an empty output is said: %q", messages[2].Content[1].Content)
	}
	for _, block := range messages[2].Content {
		if block.Type == "tool_result" && strings.Contains(block.Content, "owner") {
			t.Error("user text never goes inside a tool_result")
		}
	}
}

func TestAnthropicCallsWithoutCarryOpenTheirOwnAssistantTurn(t *testing.T) {
	call := FunctionCall{ID: "toolu_9", Name: "look", Arguments: json.RawMessage(`not json`)}
	messages := BuildAnthropicRequest(ModelInput{Items: []Item{
		UserItem("go"), CallItem(call), OutputItem("toolu_9", "done"), AssistantItem("Done."),
		UserItem("thanks"),
	}}, "claude-haiku-5-5").Messages
	roles := []string{}
	for _, message := range messages {
		roles = append(roles, message.Role)
	}
	if strings.Join(roles, ",") != "user,assistant,user,assistant,user" {
		t.Fatalf("roles = %v", roles)
	}
	if string(messages[1].Content[0].Input) != "{}" {
		t.Errorf("arguments that are not a JSON object go as {}: %s", messages[1].Content[0].Input)
	}
}

func cacheMarks(t *testing.T, body string) int {
	t.Helper()
	return strings.Count(body, `"cache_control":{"type":"ephemeral"}`)
}

func TestAnthropicCacheBreakpointsSitOnToolsSystemBoundaryAndLatestUserTurn(t *testing.T) {
	tools := []ToolDef{
		{Name: "a", Description: "one", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)},
		{Name: "b", Description: "two", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)},
	}
	stable := "the standing part"
	input := ModelInput{
		System: "you are the agent",
		Tools:  tools,
		Items: []Item{
			UserItem(stable + " and the varying part"),
			CallItem(FunctionCall{ID: "toolu_1", Name: "a", Arguments: json.RawMessage(`{}`)}),
			OutputItem("toolu_1", "ok"),
		},
		CacheBoundary: len(stable),
	}
	req := BuildAnthropicRequest(input, "claude-sonnet-5-5")
	if req.Tools[0].CacheControl != nil || req.Tools[1].CacheControl == nil {
		t.Error("only the last tool is a breakpoint")
	}
	if len(req.System) != 1 || req.System[0].CacheControl == nil || req.System[0].Text != "you are the agent" {
		t.Errorf("system = %+v", req.System)
	}
	first := req.Messages[0].Content
	if len(first) != 2 || first[0].Text != stable || first[0].CacheControl == nil || first[1].CacheControl != nil {
		t.Errorf("the first user text splits at the boundary: %+v", first)
	}
	last := req.Messages[len(req.Messages)-1].Content
	if last[len(last)-1].CacheControl == nil {
		t.Error("the latest user turn is a breakpoint")
	}
	body, _ := json.Marshal(req)
	if n := cacheMarks(t, string(body)); n != 4 {
		t.Errorf("breakpoints = %d, want 4 (the API takes at most 4)", n)
	}

	input.Items = []Item{UserItem(stable)}
	input.CacheBoundary = len(stable)
	body, _ = json.Marshal(BuildAnthropicRequest(input, "claude-sonnet-5-5"))
	if n := cacheMarks(t, string(body)); n != 3 {
		t.Errorf("one user turn that is the boundary too: breakpoints = %d, want 3", n)
	}
}

func TestAnthropicEffortGoesInOutputConfigAndNoSamplingIsSent(t *testing.T) {
	clearEnv(t)
	body, _ := json.Marshal(BuildAnthropicRequest(ModelInput{User: "hi", Effort: "low"}, "claude-haiku-5-5"))
	var sent map[string]any
	_ = json.Unmarshal(body, &sent)
	config, _ := sent["output_config"].(map[string]any)
	if config["effort"] != "low" {
		t.Errorf("output_config = %v", sent["output_config"])
	}
	for _, gone := range []string{"temperature", "top_p", "top_k", "reasoning_effort", "effort"} {
		if _, ok := sent[gone]; ok {
			t.Errorf("%s is never sent", gone)
		}
	}
	thinking, _ := sent["thinking"].(map[string]any)
	binding, _ := thinking["block_binding"].(map[string]any)
	if thinking["type"] != "adaptive" || thinking["display"] != "summarized" ||
		binding["prefix_mismatch_behavior"] != "drop_block" {
		t.Errorf("thinking = %v", sent["thinking"])
	}
	if sent["max_tokens"] == nil {
		t.Error("max_tokens is required")
	}
}

func TestAnthropicToolChoice(t *testing.T) {
	tools := []ToolDef{{Name: "a", Parameters: json.RawMessage(`{"type":"object","properties":{}}`)}}
	no := false
	for _, one := range []struct {
		model, choice string
		parallel      *bool
		want          string
	}{
		{"claude-haiku-5-5", ToolChoiceRequired, nil, `{"type":"any"}`},
		{"claude-opus-5-5", ToolChoiceRequired, nil, `{"type":"auto"}`},
		{"claude-sonnet-5-5", ToolChoiceRequired, nil, `{"type":"auto"}`},
		{"claude-haiku-5-5", ToolChoiceAuto, &no, `{"type":"auto","disable_parallel_tool_use":true}`},
		{"claude-haiku-5-5", "", nil, `null`},
	} {
		req := BuildAnthropicRequest(ModelInput{User: "x", Tools: tools, ToolChoice: one.choice,
			ParallelToolCalls: one.parallel}, one.model)
		got, _ := json.Marshal(req.ToolChoice)
		if string(got) != one.want {
			t.Errorf("%s %q: tool_choice = %s, want %s", one.model, one.choice, got, one.want)
		}
	}
}

func TestAnthropicStrictOnlyUnderTheDocumentedLimits(t *testing.T) {
	small := []ToolDef{{Name: "a", Parameters: json.RawMessage(
		`{"type":"object","properties":{"q":{"type":"string"}},"required":["q"],"additionalProperties":false}`)}}
	if !BuildAnthropicRequest(ModelInput{User: "x", Tools: small}, "claude-haiku-5-5").Tools[0].Strict {
		t.Error("one plain tool is strict")
	}
	var many []ToolDef
	for n := 0; n < anthropicStrictTools+1; n++ {
		many = append(many, small[0])
	}
	for _, tool := range BuildAnthropicRequest(ModelInput{User: "x", Tools: many}, "claude-haiku-5-5").Tools {
		if tool.Strict {
			t.Fatal("past 20 tools no tool is strict")
		}
	}
	unions := `{"type":"object","properties":{`
	for n := 0; n <= anthropicStrictUnions; n++ {
		if n > 0 {
			unions += ","
		}
		unions += `"p` + string(rune('a'+n)) + `":{"type":["string","null"]}`
	}
	unions += `}}`
	wide := []ToolDef{{Name: "w", Parameters: json.RawMessage(unions)}}
	if BuildAnthropicRequest(ModelInput{User: "x", Tools: wide}, "claude-haiku-5-5").Tools[0].Strict {
		t.Error("past 16 union-typed parameters no tool is strict")
	}
}

func TestAnthropicRefusalIsAStopReasonAndAnError(t *testing.T) {
	_, provider := anthropicProvider(t, func(_ int, w http.ResponseWriter) {
		anthropicSSE(w,
			`{"type":"message_start","message":{"id":"msg_2","type":"message","role":"assistant","content":[],"model":"claude-opus-5-5","usage":{"input_tokens":412,"output_tokens":0}}}`,
			`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
			`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Sure, here"}}`,
			`{"type":"content_block_stop","index":0}`,
			`{"type":"message_delta","delta":{"stop_reason":"refusal","stop_sequence":null,"stop_details":{"type":"refusal","category":"cyber","explanation":"This request was declined because it could enable cyber harm."}},"usage":{"output_tokens":3}}`,
			`{"type":"message_stop"}`,
		)
	})
	out, err := provider.Complete(context.Background(), ModelInput{User: "x"}, "claude-opus-5-5", nil)
	if err == nil || !strings.Contains(err.Error(), "declined") || !strings.Contains(err.Error(), "cyber") {
		t.Fatalf("err = %v", err)
	}
	if out.StopReason != "refusal" {
		t.Errorf("stop reason = %q", out.StopReason)
	}
	if out.Text != "" || len(out.Carry) != 0 || len(out.Calls) != 0 {
		t.Errorf("partial output of a refusal is discarded: %+v", out)
	}
	if IsRejected(err) {
		t.Error("a refusal is not a malformed request")
	}
}

func TestAnthropicErrorsAreReportedAndClassed(t *testing.T) {
	_, provider := anthropicProvider(t, func(_ int, w http.ResponseWriter) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: required"}}`)
	})
	_, err := provider.Complete(context.Background(), ModelInput{User: "x"}, "claude-haiku-5-5", nil)
	if err == nil || !strings.Contains(err.Error(), "max_tokens: required") || !IsRejected(err) {
		t.Fatalf("err = %v", err)
	}
	if _, err := provider.Complete(context.Background(), ModelInput{User: "x", WebSearch: true},
		"claude-haiku-5-5", nil); err == nil {
		t.Error("hosted search is not offered")
	}
}

func TestAnthropicListsModelsAcrossPages(t *testing.T) {
	endpoint, provider := anthropicProvider(t, func(n int, w http.ResponseWriter) {
		if n == 1 {
			answerJSON(w, `{"data":[{"id":"claude-haiku-5-5","type":"model"}],"has_more":true,"first_id":"claude-haiku-5-5","last_id":"claude-haiku-5-5"}`)
			return
		}
		answerJSON(w, `{"data":[{"id":"claude-opus-5-5","type":"model"}],"has_more":false,"first_id":"claude-opus-5-5","last_id":"claude-opus-5-5"}`)
	})
	ids, err := provider.ListModels(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ids, ",") != "claude-haiku-5-5,claude-opus-5-5" {
		t.Errorf("ids = %v", ids)
	}
	if endpoint.call(t, 2).header.Get("x-api-key") != "sk-ant-test" {
		t.Error("the key goes on every page")
	}
}

func TestClaudeRatesAreTheirOwnLine(t *testing.T) {
	for name, want := range map[string]Rate{
		"claude-haiku-5-5":  {In: 0.10, Cached: 0.01, Out: 0.50},
		"claude-sonnet-5-5": {In: 2, Cached: 0.10, Out: 10},
		"claude-opus-5-5":   {In: 4, Cached: 0.20, Out: 20},
	} {
		if got, line := RateNamed(name); got != want || line != name {
			t.Errorf("%s = %+v (%s), want %+v", name, got, line, want)
		}
	}
	for name, line := range map[string]string{
		"claude-haiku-4-5": "claude-haiku-5-5", "claude-sonnet-5": "claude-sonnet-5-5",
		"claude-opus-5": "claude-opus-5-5", "claude-fable-5-1": "claude-opus-5-5",
	} {
		if _, got := RateNamed(name); got != line {
			t.Errorf("%s is priced as %s, want %s", name, got, line)
		}
	}
}

func TestTheAnthropicKeySelectsTheProviderLast(t *testing.T) {
	clearEnv(t)
	registry := NewRegistry(vault{})
	if got := registry.Selected(); got != ProviderMock {
		t.Fatalf("no key: %q", got)
	}
	if _, err := registry.Get(ProviderAnthropic); err == nil ||
		!strings.Contains(err.Error(), EnvAnthropicKey) {
		t.Errorf("a missing key is named: %v", err)
	}
	registry = NewRegistry(vault{ProviderAnthropic: "sk-ant-vault"})
	if got := registry.Selected(); got != ProviderAnthropic {
		t.Errorf("a stored key: %q", got)
	}
	t.Setenv(EnvOpenAIKey, "sk-or")
	if got := registry.Selected(); got != ProviderOpenAICompatible {
		t.Errorf("an earlier provider still comes first: %q", got)
	}
	t.Setenv(EnvOpenAIKey, "")
	t.Setenv(EnvAnthropicKey, "sk-ant-env")
	provider, err := NewRegistry(nil).Get(ProviderAnthropic)
	if err != nil || provider.ID() != ProviderAnthropic || Label(ProviderAnthropic) != "Anthropic" {
		t.Fatalf("provider %v, err %v", provider, err)
	}
	t.Setenv(EnvProvider, ProviderAnthropic)
	if SelectedProvider() != ProviderAnthropic {
		t.Error("the setting names it")
	}
}

func TestTheAnthropicProviderRefusesANonClaudeModel(t *testing.T) {
	clearEnv(t)
	t.Setenv(EnvAnthropicKey, "sk-ant-env")
	registry := NewRegistry(nil)
	if err := registry.CheckModels(); err == nil || !strings.Contains(err.Error(), DefaultModel) {
		t.Errorf("the default gpt model is refused by name: %v", err)
	}
	t.Setenv(EnvModel, "claude-haiku-5-5")
	if err := registry.CheckModels(); err != nil {
		t.Error(err)
	}
}
