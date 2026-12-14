//go:build live

package model

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"
)

func TestCodexWebSearchIncludes(t *testing.T) {
	if os.Getenv("ERRATA_AGENT_LIVE") != "1" {
		t.Skip("the live tier is off: set ERRATA_AGENT_LIVE=1 to spend money")
	}
	blob := strings.TrimSpace(os.Getenv(EnvCodexOAuth))
	if blob == "" {
		t.Skipf("no %s: paste the stored codex-oauth credential into it", EnvCodexOAuth)
	}
	provider, err := NewCodexOAuthProvider(blob)
	if err != nil {
		t.Fatalf("credential: %v", err)
	}

	tries := []struct {
		name    string
		include []string
	}{
		{"reasoning only (what we send today)", []string{"reasoning.encrypted_content"}},
		{"plus results", []string{"reasoning.encrypted_content", "web_search_call.results"}},
		{"plus sources", []string{"reasoning.encrypted_content", "web_search_call.action.sources"}},
		{"plus both", []string{"reasoning.encrypted_content",
			"web_search_call.results", "web_search_call.action.sources"}},
	}
	for _, try := range tries {
		t.Run(try.name, func(t *testing.T) {
			items, status, err := probeSearch(provider, try.include)
			t.Logf("include %v → HTTP %d, err %v", try.include, status, err)
			for _, item := range items {
				t.Logf("  %s", describeItem(item))
			}
		})
	}
}

func probeSearch(p *CodexOAuthProvider, include []string) ([]json.RawMessage, int, error) {
	body, err := json.Marshal(codexRequest{
		Model:        "gpt-5.6-terra",
		Instructions: "Answer in one sentence. Search the web before you answer.",
		Input: []codexInputItem{{
			Type: "message", Role: "user",
			Content: []codexContentPart{{Type: "input_text",
				Text: "What is the current stable version of Go? Search the web."}},
		}},
		Store:     false,
		Stream:    true,
		Include:   include,
		Reasoning: codexReasoning{Effort: "low", Summary: "auto"},
		Text:      codexText{Verbosity: "low"},
		Tools:     []codexTool{{Type: codexWebSearchTool()}},
	})
	if err != nil {
		return nil, 0, err
	}

	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	creds := p.Credentials()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.backendURL(), bytes.NewReader(body))
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "text/event-stream")
	req.Header.Set("authorization", "Bearer "+creds.AccessToken)
	req.Header.Set(codexAccountHeader, creds.AccountID)
	req.Header.Set(codexBetaHeader, codexBetaValue)
	req.Header.Set("originator", codexOriginator)
	req.Header.Set("user-agent", codexUserAgent())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		raw := make([]byte, 2000)
		n, _ := resp.Body.Read(raw)
		return nil, resp.StatusCode, fmt.Errorf("%s", strings.TrimSpace(string(raw[:n])))
	}

	var found []json.RawMessage
	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 1<<20), 1<<24)
	for scanner.Scan() {
		line := strings.TrimPrefix(scanner.Text(), "data: ")
		if line == "" || !strings.HasPrefix(line, "{") {
			continue
		}
		var frame codexEvent
		if json.Unmarshal([]byte(line), &frame) != nil {
			continue
		}
		if len(frame.Item) > 0 && interestingItem(frame.Item) {
			found = append(found, frame.Item)
		}
		if frame.Response != nil {
			for _, item := range frame.Response.Output {
				if interestingItem(item) {
					found = append(found, item)
				}
			}
		}
	}
	return found, resp.StatusCode, scanner.Err()
}

func interestingItem(raw json.RawMessage) bool {
	var head struct {
		Type string `json:"type"`
	}
	if json.Unmarshal(raw, &head) != nil {
		return false
	}
	return head.Type == "web_search_call" || head.Type == "message"
}

func describeItem(raw json.RawMessage) string {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return "unreadable item"
	}
	var keys []string
	for key := range fields {
		keys = append(keys, key)
	}
	kind := strings.Trim(string(fields["type"]), `"`)
	if kind == "web_search_call" {
		return fmt.Sprintf("web_search_call keys=%v whole=%s", keys, string(raw))
	}
	return fmt.Sprintf("message keys=%v annotations=%s", keys, annotationsOf(fields))
}

func annotationsOf(fields map[string]json.RawMessage) string {
	var content []struct {
		Annotations []json.RawMessage `json:"annotations"`
	}
	if json.Unmarshal(fields["content"], &content) != nil {
		return "(none read)"
	}
	var out []string
	for _, part := range content {
		for _, note := range part.Annotations {
			out = append(out, string(note))
		}
	}
	if len(out) == 0 {
		return "(none)"
	}
	return strings.Join(out, " ")
}

func TestCodexImageAndSearchCarry(t *testing.T) {
	if os.Getenv("ERRATA_AGENT_LIVE") != "1" {
		t.Skip("the live tier is off: set ERRATA_AGENT_LIVE=1 to spend money")
	}
	blob := strings.TrimSpace(os.Getenv(EnvCodexOAuth))
	if blob == "" {
		t.Skipf("no %s: paste the stored codex-oauth credential into it", EnvCodexOAuth)
	}
	provider, err := NewCodexOAuthProvider(blob)
	if err != nil {
		t.Fatalf("credential: %v", err)
	}
	shot := strings.TrimSpace(os.Getenv("ERRATA_AGENT_LIVE_IMAGE"))

	t.Run("what an image costs", func(t *testing.T) {
		if shot == "" {
			t.Skip("set ERRATA_AGENT_LIVE_IMAGE to a png to weigh one")
		}
		png, err := os.ReadFile(shot)
		if err != nil {
			t.Fatal(err)
		}
		encoded := base64.StdEncoding.EncodeToString(png)
		plain := ModelInput{System: "Answer in one word.", User: "What colour is the sky?"}
		withShot := ModelInput{System: "Answer in one word.",
			Items: []Item{ImageItem("What is in this picture? One word.", encoded, "image/png", shot)}}

		for name, input := range map[string]ModelInput{"no image": plain, "one image": withShot} {
			out, err := provider.Complete(context.Background(), input, "gpt-5.6-terra", nil)
			if err != nil {
				t.Fatalf("%s: %v", name, err)
			}
			in := 0
			if out.Usage != nil {
				in = out.Usage.InputTokens
			}
			t.Logf("%s → %d input tokens (the file is %d bytes, %d base64 chars, "+
				"which the window would call %d tokens)",
				name, in, len(png), len(encoded), len(encoded)/4)
		}
	})

	t.Run("a search handed back", func(t *testing.T) {

		first, err := provider.Complete(context.Background(), ModelInput{
			System:    "Answer in one sentence. Search the web before you answer.",
			User:      "What is the current stable version of Go? Search the web.",
			WebSearch: true,
		}, "gpt-5.6-terra", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("the first turn carried back %d opaque items and %d searches",
			len(first.Carry), len(first.Searches))
	})
}

func TestCodexAcceptsASearchBack(t *testing.T) {
	if os.Getenv("ERRATA_AGENT_LIVE") != "1" {
		t.Skip("the live tier is off: set ERRATA_AGENT_LIVE=1 to spend money")
	}
	blob := strings.TrimSpace(os.Getenv(EnvCodexOAuth))
	if blob == "" {
		t.Skipf("no %s: paste the stored codex-oauth credential into it", EnvCodexOAuth)
	}
	provider, err := NewCodexOAuthProvider(blob)
	if err != nil {
		t.Fatalf("credential: %v", err)
	}

	items, _, err := probeSearch(provider, []string{"reasoning.encrypted_content",
		"web_search_call.results", "web_search_call.action.sources"})
	if err != nil {
		t.Fatalf("the first turn: %v", err)
	}

	var searchItem json.RawMessage
	for _, item := range items {
		var head struct {
			Type   string `json:"type"`
			Status string `json:"status"`
		}
		if json.Unmarshal(item, &head) != nil || head.Type != "web_search_call" {
			continue
		}
		if searchItem == nil || head.Status == "completed" {
			searchItem = item
		}
	}
	if searchItem == nil {
		t.Fatal("the first turn ran no search: nothing to hand back")
	}
	t.Logf("handing back %d bytes: %s", len(searchItem), firstChars(searchItem, 400))

	status, detail := postBack(provider, searchItem)
	if status != http.StatusOK {
		t.Fatalf("the backend refused its own search item back: HTTP %d — %s", status, detail)
	}
	t.Logf("the backend took its own search item back: HTTP %d", status)
}

func postBack(p *CodexOAuthProvider, searchItem json.RawMessage) (int, string) {
	body, err := json.Marshal(codexRequest{
		Model:        "gpt-5.6-terra",
		Instructions: "Answer in one sentence from what you already searched.",
		Input: []codexInputItem{
			{Type: "message", Role: "user",
				Content: []codexContentPart{{Type: "input_text",
					Text: "What is the current stable version of Go? Search the web."}}},
			{Raw: searchItem},
			{Type: "message", Role: "user",
				Content: []codexContentPart{{Type: "input_text",
					Text: "What did that search return? Do not search again."}}},
		},
		Store:     false,
		Stream:    true,
		Include:   []string{"reasoning.encrypted_content"},
		Reasoning: codexReasoning{Effort: "low", Summary: "auto"},
		Text:      codexText{Verbosity: "low"},
		Tools:     []codexTool{{Type: codexWebSearchTool()}},
	})
	if err != nil {
		return 0, err.Error()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	creds := p.Credentials()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, p.backendURL(), bytes.NewReader(body))
	if err != nil {
		return 0, err.Error()
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("accept", "text/event-stream")
	req.Header.Set("authorization", "Bearer "+creds.AccessToken)
	req.Header.Set(codexAccountHeader, creds.AccountID)
	req.Header.Set(codexBetaHeader, codexBetaValue)
	req.Header.Set("originator", codexOriginator)
	req.Header.Set("user-agent", codexUserAgent())

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer resp.Body.Close()
	raw := make([]byte, 2000)
	n, _ := resp.Body.Read(raw)
	return resp.StatusCode, strings.TrimSpace(string(raw[:n]))
}

func firstChars(raw json.RawMessage, n int) string {
	if len(raw) <= n {
		return string(raw)
	}
	return string(raw[:n]) + "…"
}
