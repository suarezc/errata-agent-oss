package model

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func toolsFor() []ToolDef {
	return []ToolDef{
		{
			Name:        "search",
			Description: "Look through the sources.",

			Parameters: json.RawMessage(
				`{"$schema":"x","type":"object","properties":{"query":{"type":"string"},` +
					`"limit":{"type":"integer"}},"required":["query"]}`),
		},
	}
}

func TestCodexOAuthSendsToolsAsStrictFunctions(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) { streamOK(w) })
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}

	parallel := false
	if _, err := provider.Complete(context.Background(), ModelInput{
		System: "s", Items: []Item{UserItem("do the step")},
		Tools: toolsFor(), ToolChoice: ToolChoiceRequired, ParallelToolCalls: &parallel,
	}, "gpt-5.6-luna", nil); err != nil {
		t.Fatal(err)
	}

	var body codexRequest
	if err := json.Unmarshal([]byte(backend.call(t, 1).body), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Tools) != 1 {
		t.Fatalf("tools = %+v", body.Tools)
	}
	tool := body.Tools[0]

	if tool.Type != "function" || tool.Name != "search" || tool.Description == "" {
		t.Errorf("tool = %+v", tool)
	}
	if tool.Strict == nil || !*tool.Strict {
		t.Error("the tool was not sent strict")
	}
	var schema struct {
		Schema               any      `json:"$schema"`
		Required             []string `json:"required"`
		AdditionalProperties any      `json:"additionalProperties"`
	}
	if err := json.Unmarshal(tool.Parameters, &schema); err != nil {
		t.Fatal(err)
	}
	if schema.Schema != nil || schema.AdditionalProperties != false || len(schema.Required) != 2 {
		t.Errorf("the schema was not made strict: %s", tool.Parameters)
	}
	if body.ToolChoice != ToolChoiceRequired {
		t.Errorf("tool_choice = %q", body.ToolChoice)
	}
	if body.ParallelToolCalls == nil || *body.ParallelToolCalls {
		t.Errorf("parallel_tool_calls = %v, want the flag the caller asked for",
			body.ParallelToolCalls)
	}

	if _, err := provider.Complete(context.Background(),
		ModelInput{System: "s", User: "plain"}, "gpt-5.6-luna", nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(backend.call(t, 2).body, `"tools"`) {
		t.Errorf("an ordinary call names tools: %s", backend.call(t, 2).body)
	}
}

func TestCodexOAuthSendsAConversationAsInputItems(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) { streamOK(w) })
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}

	reasoning := json.RawMessage(
		`{"type":"reasoning","id":"rs_1","encrypted_content":"OPAQUE-BYTES"}`)
	if _, err := provider.Complete(context.Background(), ModelInput{
		System: "s",
		Items: []Item{
			UserItem("do the step"),
			{Opaque: reasoning},
			CallItem(FunctionCall{ID: "call_1", Name: "search",
				Arguments: json.RawMessage(`{"query":"roas"}`)}),
			OutputItem("call_1", "four passages"),
			ImageItem("no snapshot; here is the screen", OnePixelPNGBase64, "image/png",
				"tasks/t1/shot-1.png"),
		},
		Tools: toolsFor(),
	}, "gpt-5.6-luna", nil); err != nil {
		t.Fatal(err)
	}

	var body codexRequest
	if err := json.Unmarshal([]byte(backend.call(t, 1).body), &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Input) != 5 {
		t.Fatalf("input = %d items:\n%s", len(body.Input), backend.call(t, 1).body)
	}
	if body.Input[0].Type != "message" || body.Input[0].Role != "user" ||
		body.Input[0].Content[0].Text != "do the step" {
		t.Errorf("the first item = %+v", body.Input[0])
	}

	if got := strings.Join(strings.Fields(string(body.Input[1].Raw)), ""); got !=
		strings.Join(strings.Fields(string(reasoning)), "") {
		t.Errorf("the reasoning item was not carried back verbatim: %s", body.Input[1].Raw)
	}
	if body.Input[2].Type != "function_call" || body.Input[2].CallID != "call_1" ||
		body.Input[2].Name != "search" || body.Input[2].Arguments != `{"query":"roas"}` {
		t.Errorf("the call item = %+v", body.Input[2])
	}
	if body.Input[3].Type != "function_call_output" || body.Input[3].CallID != "call_1" ||
		body.Input[3].Output != "four passages" {
		t.Errorf("the output item = %+v", body.Input[3])
	}
	image := body.Input[4]
	if image.Type != "message" || len(image.Content) != 2 ||
		image.Content[0].Type != "input_image" ||
		!strings.HasPrefix(image.Content[0].ImageURL, "data:image/png;base64,") {
		t.Errorf("the image item = %+v", image)
	}

	if strings.Contains(backend.call(t, 1).body, "tasks/t1/shot-1.png") {
		t.Error("the screenshot's path was sent to the backend")
	}
}

var callFrames = []string{
	`{"type":"response.created","response":{"id":"resp_1","status":"in_progress"}}`,
	`{"type":"response.output_item.done","item":{"type":"reasoning","id":"rs_1",` +
		`"summary":[],"encrypted_content":"OPAQUE"}}`,
	`{"type":"response.output_item.done","item":{"type":"function_call","id":"fc_1",` +
		`"call_id":"call_abc","name":"browser_navigate",` +
		`"arguments":"{\"url\":\"https://example.com\"}"}}`,
	`{"type":"response.completed","response":{"id":"resp_1","status":"completed",` +
		`"model":"gpt-5.6-terra","usage":{"input_tokens":900,"output_tokens":20}}}`,
}

func TestCodexOAuthReadsAFunctionCallOffTheStream(t *testing.T) {
	clearEnv(t)
	_, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, frame := range callFrames {
			_, _ = w.Write([]byte("data: " + frame + "\n\n"))
		}
	})
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}

	out, err := provider.Complete(context.Background(), ModelInput{
		System: "s", Items: []Item{UserItem("open the page")}, Tools: toolsFor(),
		ToolChoice: ToolChoiceRequired,
	}, "gpt-5.6-terra", nil)
	if err != nil {
		t.Fatal(err)
	}

	if out.Text != "" {
		t.Errorf("text = %q", out.Text)
	}
	if len(out.Calls) != 1 {
		t.Fatalf("calls = %+v", out.Calls)
	}
	call := out.Calls[0]
	if call.ID != "call_abc" || call.Name != "browser_navigate" {
		t.Errorf("call = %+v", call)
	}
	if call.String() != `browser_navigate {"url":"https://example.com"}` {
		t.Errorf("signature = %q", call.String())
	}

	if out.StopReason != "end_turn" {
		t.Errorf("stop reason = %q, want the backend's own", out.StopReason)
	}
	if len(out.Carry) != 1 || !strings.Contains(string(out.Carry[0]), "OPAQUE") {
		t.Fatalf("carry = %v — the encrypted reasoning was not kept", out.Carry)
	}
}

func TestCodexOAuthCarriesAToolConversationAcrossTwoRequests(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(n int, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		frames := callFrames
		if n > 1 {
			frames = codexFrames
		}
		for _, frame := range frames {
			_, _ = w.Write([]byte("data: " + frame + "\n\n"))
		}
	})
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}

	conv := []Item{UserItem("open the page")}
	first, err := provider.Complete(context.Background(),
		ModelInput{System: "s", Items: conv, Tools: toolsFor()}, "gpt-5.6-terra", nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range first.Carry {
		conv = append(conv, Item{Opaque: item})
	}
	conv = append(conv, CallItem(first.Calls[0]), OutputItem(first.Calls[0].ID, "the page loaded"))

	second, err := provider.Complete(context.Background(),
		ModelInput{System: "s", Items: conv, Tools: toolsFor()}, "gpt-5.6-terra", nil)
	if err != nil {
		t.Fatal(err)
	}
	if second.Text == "" {
		t.Error("the second turn answered with nothing")
	}

	body := backend.call(t, 2).body
	for _, want := range []string{
		`"type":"reasoning"`, "OPAQUE", `"type":"function_call"`, "call_abc",
		`"type":"function_call_output"`, "the page loaded",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("the second request does not carry %s:\n%s", want, body)
		}
	}
}

var twoCallFrames = []string{
	`{"type":"response.created","response":{"id":"resp_2","status":"in_progress"}}`,
	`{"type":"response.output_item.done","item":{"type":"function_call",` +
		`"call_id":"call_1","name":"search","arguments":"{\"query\":\"one\"}"}}`,
	`{"type":"response.output_item.done","item":{"type":"function_call",` +
		`"call_id":"call_2","name":"search","arguments":"{\"query\":\"two\"}"}}`,
	`{"type":"response.completed","response":{"id":"resp_2","status":"completed",` +
		`"model":"gpt-5.6-luna","usage":{"input_tokens":10,"output_tokens":4}}}`,
}

func TestCodexOAuthAsksForSeveralCallsAndReadsThemAllBack(t *testing.T) {
	clearEnv(t)
	backend, url := newCodexBackend(t, func(_ int, w http.ResponseWriter) {
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		for _, frame := range twoCallFrames {
			_, _ = w.Write([]byte("data: " + frame + "\n\n"))
		}
	})
	provider := &CodexOAuthProvider{BackendURL: url}
	provider.creds = CodexCredentials{AccessToken: "tok", AccountID: "acct-1"}

	parallel := true
	out, err := provider.Complete(context.Background(), ModelInput{
		System: "s", Items: []Item{UserItem("price three things")},
		Tools: toolsFor(), ToolChoice: ToolChoiceRequired, ParallelToolCalls: &parallel,
	}, "gpt-5.6-luna", nil)
	if err != nil {
		t.Fatal(err)
	}

	var body codexRequest
	if err := json.Unmarshal([]byte(backend.call(t, 1).body), &body); err != nil {
		t.Fatal(err)
	}
	if body.ParallelToolCalls == nil || !*body.ParallelToolCalls {
		t.Fatalf("parallel_tool_calls = %v, and a turn's looks go out together",
			body.ParallelToolCalls)
	}

	if len(out.Calls) != 2 {
		t.Fatalf("calls = %+v, want the two the reply carried", out.Calls)
	}
	if out.Calls[0].ID != "call_1" || out.Calls[1].ID != "call_2" {
		t.Errorf("calls = %+v, want them in the order the model wrote them", out.Calls)
	}
	for _, call := range out.Calls {
		if call.Name != "search" || len(call.Arguments) == 0 {
			t.Errorf("call = %+v", call)
		}
	}
}

func TestAnItemComesBackOutOfJSONAsTheItemThatWentIn(t *testing.T) {
	call := FunctionCall{ID: "c1", Name: "browser_act", Arguments: []byte(`{"step":1}`)}
	items := []Item{
		UserItem("book the room").Arrived("2026-09-20T09:41:00Z"),
		AssistantItem("I have not booked it yet."),
		CallItem(call).Recording(`{"step":1}`),
		OutputItem(call.ID, "the page came back"),
		ImageItem("<screen at=\"09:41\">", "UE5H", "image/png", "tasks/t1/shot-1.png"),
		{Opaque: json.RawMessage(`{"type":"reasoning","id":"rs_1"}`)},
	}
	raw, err := json.Marshal(items)
	if err != nil {
		t.Fatal(err)
	}
	var back []Item
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if len(back) != len(items) {
		t.Fatalf("%d items went in and %d came back", len(items), len(back))
	}
	for i := range items {
		if !reflect.DeepEqual(back[i], items[i]) {
			t.Errorf("item %d came back different:\nwas  %+v\nnow  %+v", i, items[i], back[i])
		}
	}

	for i, item := range back[:len(back)-1] {
		if len(item.Opaque) != 0 {
			t.Errorf("item %d came back with %d bytes of opaque payload: %q",
				i, len(item.Opaque), item.Opaque)
		}
	}
}
