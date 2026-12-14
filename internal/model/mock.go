package model

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

type MockRule struct {
	When string

	Unless string

	Reply string

	Call *MockCall

	Also []*MockCall

	Searches []Search

	Reasoning []string

	Times int

	Hold <-chan struct{}

	// Unannounced leaves the calls out of the stream, as a provider that does not
	// stream calls would.
	Unannounced bool
}

type MockCall struct {
	Name string

	Arguments string
}

func Calls(name, arguments string) *MockCall {
	return &MockCall{Name: name, Arguments: arguments}
}

type MockProvider struct {
	Rules []MockRule

	ChunkDelay time.Duration

	Hosted bool
	// NoDomainFilter makes the hosted search take no domain list.
	NoDomainFilter bool

	mu     sync.Mutex
	used   map[int]int
	callNo int
	asked  []ModelInput
}

func (p *MockProvider) Asked() []ModelInput {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]ModelInput(nil), p.asked...)
}

func NewMock(rules ...MockRule) *MockProvider {
	return &MockProvider{Rules: rules, used: map[int]int{}}
}

func (p *MockProvider) ID() string { return "mock" }

func (p *MockProvider) HostedSearch() bool { return p.Hosted }

func (p *MockProvider) DomainFilter() error {
	if p.NoDomainFilter {
		return fmt.Errorf("the mock's hosted search takes no domain list")
	}
	return nil
}

func (p *MockProvider) ListModels(context.Context) ([]string, error) {
	return []string{"mock-1"}, nil
}

func (p *MockProvider) script() []MockRule {
	if len(p.Rules) > 0 {
		return p.Rules
	}
	return DefaultScript
}

type ErrNoMockRule struct{ Head string }

func (e *ErrNoMockRule) Error() string {
	return fmt.Sprintf("the scripted mock has no reply for this prompt. The mock answers when no model "+
		"provider is set; set one in .env (README, \"Models\"). The prompt began: %s", e.Head)
}

func MockPrompt(input ModelInput) string {
	if len(input.Items) == 0 {
		return input.System + "\n" + input.User
	}
	var b strings.Builder
	b.WriteString(input.System)
	for _, item := range input.Items {
		b.WriteString("\n")
		switch {
		case item.Call != nil:
			fmt.Fprintf(&b, "<call name=%q>%s</call>", item.Call.Name, item.Call.Arguments)
		case item.CallOutput != nil:
			fmt.Fprintf(&b, "<call_output>\n%s\n</call_output>", item.CallOutput.Output)
		case len(item.Opaque) > 0:
			b.WriteString("<opaque/>")
		default:
			b.WriteString(item.Text)
			if item.ImageBase64 != "" {

				fmt.Fprintf(&b, "\n<image %s/>", item.ImageMIME)
			}
		}
	}
	return b.String()
}

func (p *MockProvider) Answer(input ModelInput) (ModelOutput, error) {
	prompt := MockPrompt(input)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.used == nil {
		p.used = map[int]int{}
	}
	for i, rule := range p.script() {
		if rule.When != "" && !strings.Contains(prompt, rule.When) {
			continue
		}
		if rule.Unless != "" && strings.Contains(prompt, rule.Unless) {
			continue
		}
		if rule.Times > 0 && p.used[i] >= rule.Times {
			continue
		}
		p.used[i]++
		out := ModelOutput{Provider: p.ID(), Model: "mock", StopReason: "end_turn"}
		out.hold = rule.Hold
		out.unannounced = rule.Unannounced
		out.Searches = rule.Searches
		out.Reasoning = rule.Reasoning
		if rule.Call != nil {
			p.callNo++
			arguments := strings.TrimSpace(fill(rule.Call.Arguments, prompt))
			if arguments == "" {
				arguments = "{}"
			}
			out.Calls = []FunctionCall{{
				ID:        fmt.Sprintf("call_%d", p.callNo),
				Name:      rule.Call.Name,
				Arguments: json.RawMessage(arguments),
			}}
			for _, also := range rule.Also {
				p.callNo++
				more := strings.TrimSpace(fill(also.Arguments, prompt))
				if more == "" {
					more = "{}"
				}
				out.Calls = append(out.Calls, FunctionCall{
					ID:        fmt.Sprintf("call_%d", p.callNo),
					Name:      also.Name,
					Arguments: json.RawMessage(more),
				})
			}
			out.StopReason = "tool_calls"
			out.Usage = mockUsage(prompt, arguments)
			return out, nil
		}
		out.Text = fill(rule.Reply, prompt)
		out.Usage = mockUsage(prompt, out.Text)
		return out, nil
	}
	return ModelOutput{}, &ErrNoMockRule{Head: head(prompt)}
}

func mockUsage(prompt, reply string) *Usage {
	return &Usage{
		InputTokens:  (len(prompt) + 3) / 4,
		OutputTokens: (len(reply) + 3) / 4,
	}
}

func (p *MockProvider) Reply(input ModelInput) (string, error) {
	out, err := p.Answer(input)
	if err != nil {
		return "", err
	}
	if len(out.Calls) > 0 {
		return out.Calls[0].String(), nil
	}
	return out.Text, nil
}

func (p *MockProvider) Complete(ctx context.Context, input ModelInput, _ string, onStream func(StreamEvent)) (ModelOutput, error) {
	started := time.Now()
	p.mu.Lock()
	p.asked = append(p.asked, input)
	p.mu.Unlock()
	out, err := p.Answer(input)
	if err != nil {
		return ModelOutput{}, err
	}
	if out.hold != nil {
		select {
		case <-out.hold:
		case <-ctx.Done():
			return ModelOutput{}, ctx.Err()
		}
	}
	if onStream != nil && !out.unannounced {
		for _, call := range out.Calls {
			onStream(CallEvent(call.Name))
		}
	}
	runes := []rune(out.Text)
	chunk := (len(runes) + 7) / 8
	if chunk < 20 {
		chunk = 20
	}
	for i := 0; i < len(runes); i += chunk {
		end := i + chunk
		if end > len(runes) {
			end = len(runes)
		}
		if onStream != nil {
			onStream(TextEvent(string(runes[i:end])))
		}
		if p.ChunkDelay > 0 {
			select {
			case <-ctx.Done():
				return ModelOutput{}, ctx.Err()
			case <-time.After(p.ChunkDelay):
			}
		}
	}
	out.DurationMs = time.Since(started).Milliseconds()
	return out, nil
}

const anID = `[a-z]+(?:\d+|-[0-9A-HJKMNP-TV-Z]{26})`

var reInputID = regexp.MustCompile(
	`(?:<(?:input|artifact) id="|artifact="|"artifact":")(` + anID + `)"` +
		`|\[screenshot (` + anID + `)\]`)

var reWorkerID = regexp.MustCompile(`<worker id="(` + anID + `)"`)

var reEntryID = regexp.MustCompile(
	`"entry":"(` + anID + `)"|<item id="(` + anID + `)" kind="entry"`)

var (
	reReadDocument = regexp.MustCompile(
		`<document id="(` + anID + `)"[^>]*note="read by this task"`)

	reStandingDocument = regexp.MustCompile(`<document id="(` + anID + `)" title=`)
	reArtifact         = regexp.MustCompile(`<document id="(` + anID + `)" kind=`)
)

func fill(reply, user string) string {
	if strings.Contains(reply, "{{entry}}") {
		id := ""
		for _, found := range reEntryID.FindAllStringSubmatch(user, -1) {
			if id = found[1]; id == "" {
				id = found[2]
			}
		}
		reply = strings.ReplaceAll(reply, "{{entry}}", id)
	}
	if strings.Contains(reply, "{{document}}") {
		id := ""
		if found := reReadDocument.FindStringSubmatch(user); found != nil {
			id = found[1]
		} else if found := reStandingDocument.FindStringSubmatch(user); found != nil {
			id = found[1]
		}
		reply = strings.ReplaceAll(reply, "{{document}}", id)
	}
	if strings.Contains(reply, "{{artifact}}") {
		id := ""
		if found := reArtifact.FindStringSubmatch(user); found != nil {
			id = found[1]
		}
		reply = strings.ReplaceAll(reply, "{{artifact}}", id)
	}
	if strings.Contains(reply, "{{worker}}") {
		id := ""
		if found := reWorkerID.FindAllStringSubmatch(user, -1); len(found) > 0 {
			id = found[len(found)-1][1]
		}
		reply = strings.ReplaceAll(reply, "{{worker}}", id)
	}
	// {{last:<field>}} is the last JSON string the prompt holds under that field.
	for strings.Contains(reply, "{{last:") {
		start := strings.Index(reply, "{{last:")
		end := strings.Index(reply[start:], "}}")
		if end < 0 {
			break
		}
		field := reply[start+len("{{last:") : start+end]
		value := ""
		if found := regexp.MustCompile(`"`+regexp.QuoteMeta(field)+`":"((?:[^"\\]|\\.)*)"`).
			FindAllStringSubmatch(user, -1); len(found) > 0 {
			value = found[len(found)-1][1]
		}
		reply = reply[:start] + value + reply[start+end+2:]
	}
	if !strings.Contains(reply, "{{input") {
		return reply
	}
	seen := map[string]bool{}
	ids := []string{}
	for _, m := range reInputID.FindAllStringSubmatch(user, -1) {
		id := m[1]
		if id == "" {
			id = m[2]
		}
		if id != "" && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}

	sort.SliceStable(ids, func(i, j int) bool {
		if len(ids[i]) != len(ids[j]) {
			return len(ids[i]) < len(ids[j])
		}
		return ids[i] < ids[j]
	})
	first := ""
	if len(ids) > 0 {
		first = ids[0]
	}
	reply = strings.ReplaceAll(reply, "{{inputs}}", strings.Join(ids, ", "))
	return strings.ReplaceAll(reply, "{{input1}}", first)
}

func head(prompt string) string {
	trimmed := strings.TrimSpace(prompt)
	if len(trimmed) > 200 {
		trimmed = trimmed[:200] + "…"
	}
	return strings.ReplaceAll(trimmed, "\n", " ⏎ ")
}
