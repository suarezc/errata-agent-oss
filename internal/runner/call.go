package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/turnlog"
)

const (
	EventRequestCompleted = "request.completed"
	EventRequestFailed    = "request.failed"
	EventToolCalled       = "tool.called"
	EventBrowserOpened    = "browser.opened"

	EventBrowserWaited     = "browser.waited"
	EventBrowserKept       = "browser.kept"
	EventBrowserReattached = "browser.reattached"
	EventBrowserIntent     = "browser.intent"
	EventBrowserResult     = "browser.result"

	EventNoteWritten = "note.written"

	EventMemoryProposed  = "memory.proposed"
	EventBrowserClosed   = "browser.closed"
	EventStepClaimed     = "step.claimed"
	EventStepFinished    = "step.finished"
	EventArtifactCreated = "artifact.created"

	EventWindowFreezing = "window.freezing"

	EventWindowSquashed = "window.squashed"

	EventStepTold       = "step.told"
	EventStepLooped     = "step.looped"
	EventCredentialUsed = "credential.used"

	EventCredentialStored  = "credential.stored"
	EventCredentialDeleted = "credential.deleted"

	EventArtifactShared = "artifact.shared_by_step"

	// EventPictureShown is written when a model is handed the picture an artifact holds.
	EventPictureShown = "picture.shown"

	EventUnexpressed = "schema.unexpressed"
)

type Caller struct {
	Store   *store.Store
	Models  *model.Registry
	LogPath string

	StepID string

	ToolsHash string

	Input any

	Secrets *Secrets

	HostedSearch bool
	// WebDomains limits the hosted search to these domains. Empty searches the whole web.
	WebDomains []string

	Effort string

	LogSeat string

	owed store.Usage
}

var meterMu sync.Mutex

func (c *Caller) OnStep(stepID string) {
	meterMu.Lock()
	owed, first := c.owed, c.StepID == ""
	c.owed = store.Usage{}
	c.StepID = stepID
	meterMu.Unlock()
	if first && stepID != "" {
		_ = c.Store.AddStepUsage(stepID, owed)
	}
}

type InputRef struct {
	ID   string `json:"id"`
	Kind string `json:"kind,omitempty"`

	Version int    `json:"version,omitempty"`
	Title   string `json:"title,omitempty"`
}

func ArtifactRefs(artifacts []store.Artifact) []InputRef {
	out := make([]InputRef, 0, len(artifacts))
	for _, a := range artifacts {
		out = append(out, InputRef{ID: a.ID, Kind: string(a.Kind), Title: a.Title})
	}
	return out
}

func StandingRefs(documents []store.StandingDocument) []InputRef {
	out := make([]InputRef, 0, len(documents))
	for _, d := range documents {
		out = append(out, InputRef{ID: d.ID, Version: d.Version, Title: d.Title})
	}
	return out
}

func (c *Caller) Call(ctx context.Context, seat model.Seat, ids store.EventIDs, system, user string) (string, error) {
	out, err := c.send(ctx, seat, ids, model.ModelInput{
		System: system, User: user, WebSearch: c.HostedSearch, WebDomains: c.WebDomains,
	})
	return out.Text, err
}

func (c *Caller) Turn(ctx context.Context, seat model.Seat, ids store.EventIDs,
	system string, conv []model.Item, tools []model.ToolDef) (model.ModelOutput, error) {

	parallel := true
	return c.send(ctx, seat, ids, model.ModelInput{
		System: system, Items: conv, Tools: tools, WebSearch: c.HostedSearch, WebDomains: c.WebDomains,
		ToolChoice: model.ToolChoiceRequired, ParallelToolCalls: &parallel,
	})
}

func (c *Caller) Looking(ctx context.Context, seat model.Seat, ids store.EventIDs,
	system string, conv []model.Item, tools []model.ToolDef) (model.ModelOutput, error) {

	parallel := true
	return c.send(ctx, seat, ids, model.ModelInput{
		System: system, Items: conv, Tools: tools, WebSearch: c.HostedSearch, WebDomains: c.WebDomains,
		ToolChoice: model.ToolChoiceAuto, ParallelToolCalls: &parallel,
	})
}

func cacheBoundaryOf(input model.ModelInput) int {
	conv := input.Conversation()
	if len(conv) == 0 {
		return 0
	}
	first := conv[0]
	if first.Call != nil || first.CallOutput != nil || len(first.Opaque) > 0 {
		return 0
	}
	if first.Role != "" && first.Role != model.RoleUser {
		return 0
	}
	return len(first.Text)
}

func (c *Caller) effortFor(seat model.Seat) string {
	if effort := strings.TrimSpace(c.Effort); effort != "" {
		return effort
	}
	return model.EffortFor(seat)
}

func (c *Caller) send(ctx context.Context, seat model.Seat, ids store.EventIDs,
	input model.ModelInput) (model.ModelOutput, error) {

	input.Effort, input.ServiceTier = c.effortFor(seat), model.ServiceTier()

	input.CacheBoundary = cacheBoundaryOf(input)
	provider, modelID, err := c.Models.For(seat)
	if err != nil {
		c.Failed(ids, seat, &parse.Fault{
			Reason: "provider_unavailable", Rule: "provider_unavailable", Detail: err.Error(),
		}, "")
		return model.ModelOutput{}, err
	}

	prompt, shot := input.User, ""
	if len(input.Items) > 0 {
		prompt = prompts.Transcript(input.Items)
		for _, item := range input.Items {
			if item.Screenshot != "" {
				shot = item.Screenshot
			}
		}
	}
	started := time.Now()
	out, err := provider.Complete(ctx, input, modelID, streamOf(ctx))
	elapsed := time.Since(started)
	turn := turnlog.Turn{
		Kind: turnlog.KindModel, Seat: c.turnSeat(seat), Provider: provider.ID(), Model: modelID,
		System: input.System, Prompt: prompt, Input: c.Input, Screenshot: shot,
		PromptHash: turnlog.Hash(input.System), ToolsHash: c.ToolsHash,
		Params:     paramsOf(input),
		DurationMs: elapsed.Milliseconds(),
		SentAt:     stampOf(started), DoneAt: stampOf(started.Add(elapsed)),
	}
	if err != nil {
		c.append(turn)
		_ = c.Store.Append(EventRequestFailed, ids, map[string]any{
			"role": string(seat), "provider": provider.ID(), "model": modelID,
			"reason": RuleCallFailed, "class": CallFailureClass(ctx, err),
			"detail": err.Error(), "rawReply": "",
			"sentAt": turn.SentAt, "doneAt": turn.DoneAt,
		})
		return model.ModelOutput{}, err
	}
	turn.FirstOutputAt = stampOf(out.FirstOutputAt)
	turn.Provider, turn.Model = out.Provider, out.Model

	for name, value := range out.Params {
		if turn.Params == nil {
			turn.Params = map[string]any{}
		}
		turn.Params[name] = value
	}
	turn.RawReply = replyOf(out)

	turn.Reasoning = out.Reasoning

	turn.Said = input.ToolChoice == model.ToolChoiceAuto &&
		len(out.Calls) == 0 && strings.TrimSpace(out.Text) != ""
	if out.Usage != nil {
		turn.Usage = out.Usage
	}

	turn.Unexpressed = c.unexpressed(ids, seat, out)
	c.append(turn)
	completed := map[string]any{
		"role": string(seat), "provider": out.Provider, "model": out.Model,
		"durationMs": elapsed.Milliseconds(), "replyChars": len(out.Text),
		"calls": len(out.Calls), "log": c.LogPath,
		"sentAt": turn.SentAt, "doneAt": turn.DoneAt,
	}
	if turn.FirstOutputAt != "" {
		completed["firstOutputAt"] = turn.FirstOutputAt
	}
	if out.Usage != nil {
		completed["inputTokens"] = out.Usage.InputTokens
		completed["cachedTokens"] = out.Usage.CacheReadTokens
		completed["outputTokens"] = out.Usage.OutputTokens
	}
	_ = c.Store.Append(EventRequestCompleted, ids, completed)
	c.searched(ids, seat, out.Searches)
	return out, nil
}

func (c *Caller) searched(ids store.EventIDs, seat model.Seat, searches []model.Search) {
	for _, search := range searches {
		input := string(jsonArgs(hostedSearchInput(search)))
		turn := turnlog.Turn{
			Kind: turnlog.KindTool, Seat: c.turnSeat(seat),
			ToolName: schema.Web, ToolInput: input,
			ToolOutput: c.Secrets.Scrub(hostedSearchOutput(search)),
			StartedAt:  stampOf(search.StartedAt), DoneAt: stampOf(search.DoneAt),
		}
		// DurationMs stays zero: the search ran inside the model turn, whose duration already counts toward the step's wall time.
		c.append(turn)
		payload := map[string]any{
			"tool": schema.Web, "via": tools.WebHosted,
			"input": c.Secrets.Scrub(input), "log": c.LogPath,
		}
		if turn.StartedAt != "" {
			payload["startedAt"] = turn.StartedAt
		}
		if turn.DoneAt != "" {
			payload["doneAt"] = turn.DoneAt
		}
		if cited := search.CitedURLs(); len(cited) > 0 {
			payload["sources"] = cited
		}

		if len(search.Retrieved) > 0 {
			payload["retrieved"] = search.Retrieved
		}
		if len(search.Results) > 0 {
			payload["results"] = len(search.Results)
		}
		_ = c.Store.Append(EventToolCalled, ids, payload)
	}
}

func stampOf(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return store.Stamp(at)
}

func hostedSearchInput(search model.Search) map[string]any {
	input := map[string]any{"query": search.Query}
	if len(search.Queries) > 1 {
		input["queries"] = search.Queries
	}
	if search.Action != "" && search.Action != "search" {
		input = map[string]any{"action": search.Action}
		if search.URL != "" {
			input["url"] = search.URL
		}
	}
	return input
}

func hostedSearchOutput(search model.Search) string {
	var out strings.Builder
	for i, result := range search.Results {
		fmt.Fprintf(&out, "%d. %s — %s\n", i+1, result.Title, result.URL)
		if result.Snippet != "" {
			out.WriteString(result.Snippet)
			out.WriteString("\n")
		}
	}
	if len(search.Retrieved) > 0 {
		fmt.Fprintf(&out, "\nread: %s\n", strings.Join(search.Retrieved, " "))
	}
	for _, cited := range search.Cited {
		fmt.Fprintf(&out, "cited: %s %s\n", cited.URL, cited.Title)
	}
	return strings.TrimSpace(out.String())
}

func (c *Caller) unexpressed(ids store.EventIDs, seat model.Seat, out model.ModelOutput) string {
	notes := []string{}
	said := func(function, note string) {
		if note == "" {
			return
		}
		notes = append(notes, note)
		_ = c.Store.Append(EventUnexpressed, ids, map[string]any{
			"function": function, "role": string(seat), "model": out.Model,
			"text": note, "taskId": ids.TaskID, "stepId": ids.StepID,
		})
	}
	for _, call := range out.Calls {
		said(call.Name, parse.Unexpressed(call.Arguments))
	}
	if text := strings.TrimSpace(out.Text); text != "" {
		note, _ := parse.UnexpressedIn(text)
		said(parse.ShapeOf(text), note)
	}
	return strings.Join(notes, " ")
}

func replyOf(out model.ModelOutput) string {
	reply := out.Text
	for _, call := range out.Calls {
		if reply != "" {
			reply += "\n"
		}
		reply += fmt.Sprintf("<call id=%q name=%q>%s</call>",
			call.ID, call.Name, argumentsOf(call))
	}
	return reply
}

func paramsOf(input model.ModelInput) map[string]any {
	params := map[string]any{}
	if input.ToolChoice != "" {
		params["tool_choice"] = input.ToolChoice
	}
	if input.ParallelToolCalls != nil {
		params["parallel_tool_calls"] = *input.ParallelToolCalls
	}
	if len(input.Tools) > 0 {
		params["tools"] = len(input.Tools)
	}
	if input.WebSearch {
		params["web_search"] = true
	}
	if input.WebSearch && len(input.WebDomains) > 0 {
		params["web_domains"] = input.WebDomains
	}
	if image, _ := input.FirstImage(); image != "" {
		params["image"] = true
	}
	if input.CacheBoundary > 0 {
		params["cache_boundary"] = input.CacheBoundary
	}
	if input.Effort != "" {
		params["effort"] = input.Effort
	}
	if input.ServiceTier != "" {
		params["service_tier"] = input.ServiceTier
	}
	if len(params) == 0 {
		return nil
	}
	return params
}

func (c *Caller) Failed(ids store.EventIDs, seat model.Seat, fault *parse.Fault, raw string) {
	reason, rule, detail := "unreadable_reply", "", ""
	if fault != nil {
		reason, rule, detail = fault.Reason, fault.Rule, fault.Detail
	}
	class := ClassProtocol
	_ = c.Store.Append(EventRequestFailed, ids, map[string]any{
		"role": string(seat), "reason": reason, "rule": rule, "class": class,
		"detail": detail, "rawReply": raw, "log": c.LogPath,
	})
}

func (c *Caller) Tool(ids store.EventIDs, name, input, output string, elapsed time.Duration) int {
	return c.ToolVia(ids, name, input, output, elapsed, "")
}

func (c *Caller) ToolVia(ids store.EventIDs, name, input, output string, elapsed time.Duration, via string) int {
	turn := turnlog.Turn{
		Kind: turnlog.KindTool, Seat: c.logSeat(),
		ToolName: name, ToolInput: input, ToolOutput: output,
		DurationMs: elapsed.Milliseconds(),
	}
	// Only a caller that timed the call passes elapsed above zero.
	if elapsed > 0 {
		done := time.Now()
		turn.StartedAt, turn.DoneAt = stampOf(done.Add(-elapsed)), stampOf(done)
	}
	n := c.append(turn)
	payload := map[string]any{
		"tool": name, "input": c.Secrets.Scrub(input),
		"outputChars": len(output), "log": c.LogPath,
	}
	if turn.StartedAt != "" {
		payload["startedAt"], payload["doneAt"] = turn.StartedAt, turn.DoneAt
	}
	if via != "" {
		payload["via"] = via
	}
	if status, reason := answerStatus(output); status != "" && status != schema.StatusOK {
		payload["status"] = status
		if reason != "" {
			payload["reason"] = reason
		}
	}
	_ = c.Store.Append(EventToolCalled, ids, payload)
	return n
}

// answerStatus reads the status and reason of a tool result written by
// schema.Answer. It returns empty strings for any other output.
func answerStatus(output string) (string, string) {
	if !strings.HasPrefix(strings.TrimSpace(output), "{") {
		return "", ""
	}
	var answer struct {
		Status string `json:"status"`
		Reason string `json:"reason"`
	}
	if json.Unmarshal([]byte(output), &answer) != nil {
		return "", ""
	}
	return answer.Status, answer.Reason
}

func (c *Caller) Action(kind, input, output, raw, shot string, elapsed time.Duration) {
	c.append(turnlog.Turn{
		Kind: turnlog.KindAction, Seat: c.logSeat(),
		ToolName: kind, ToolInput: input, ToolOutput: output, ToolOutputRaw: raw,
		Screenshot: shot, DurationMs: elapsed.Milliseconds(),
	})
}

func (c *Caller) append(turn turnlog.Turn) int {
	if c.LogPath == "" {
		return 0
	}

	if c.Secrets != nil {
		turn.Prompt = c.Secrets.Scrub(turn.Prompt)
		turn.RawReply = c.Secrets.Scrub(turn.RawReply)
		turn.ToolInput = c.Secrets.Scrub(turn.ToolInput)
		turn.ToolOutput = c.Secrets.Scrub(turn.ToolOutput)
		turn.ToolOutputRaw = c.Secrets.Scrub(turn.ToolOutputRaw)
		turn.Unexpressed = c.Secrets.Scrub(turn.Unexpressed)
		for i, line := range turn.Reasoning {
			turn.Reasoning[i] = c.Secrets.Scrub(line)
		}
	}

	written, appendErr := turnlog.Appended(c.Store.DataDir(), c.LogPath, turn)

	meterMu.Lock()
	stepID := c.StepID
	if stepID == "" {
		c.owed.Add(store.UsageOfTurn(turn))
	}
	meterMu.Unlock()
	if appendErr == nil {
		c.Store.IndexTurnOrEvent(c.LogPath, written, store.EventIDs{StepID: stepID})
	}
	if stepID != "" {
		_ = c.Store.AddStepUsage(stepID, store.UsageOfTurn(turn))
	}
	if appendErr != nil {
		return 0
	}
	return written.N
}

func (c *Caller) turnSeat(seat model.Seat) string {
	if named := strings.TrimSpace(c.LogSeat); named != "" {
		return named
	}
	return string(seat)
}

func (c *Caller) logSeat() string {
	if named := strings.TrimSpace(c.LogSeat); named != "" {
		return named
	}
	return turnlog.SeatWorker
}

type streamKey struct{}

// streaming returns ctx carrying fn, which a model call hands each stream event.
func streaming(ctx context.Context, fn func(model.StreamEvent)) context.Context {
	return context.WithValue(ctx, streamKey{}, fn)
}

func streamOf(ctx context.Context) func(model.StreamEvent) {
	fn, _ := ctx.Value(streamKey{}).(func(model.StreamEvent))
	return fn
}
