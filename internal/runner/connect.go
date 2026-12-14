package runner

import (
	"strings"
	"time"

	"errata-agent/internal/google"
	"errata-agent/internal/home"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
)

const (
	EventGoogleAsked = "google.asked"

	ReasonNoClient        = "no_client"
	ReasonNoPublicAddress = "no_public_address"

	ConnectAsked = "asked"
)

func (b ownerTools) googleConnect(call model.FunctionCall) (toolOutput, bool) {
	if call.Name != schema.GoogleConnectTool {
		return toolOutput{}, false
	}
	started := time.Now()
	in := schema.GoogleConnectCall(call.Arguments)
	say := func(out schema.GoogleConnectResult) (toolOutput, bool) {
		text := schema.Answer(out)
		b.caller.Tool(b.eventIDs, call.Name, argumentsOf(call), text, time.Since(started))
		return toolOutput{Output: text}, true
	}
	refused := func(reason, detail string) (toolOutput, bool) {
		return say(schema.GoogleConnectResult{Status: schema.StatusRefused, Reason: reason,
			As: in.As, Scopes: in.Scopes, Detail: detail})
	}

	identity, err := google.ParseIdentity(in.As)
	if err != nil || in.As == "" {
		return refused(schema.ReasonBadArguments, "as is owner or agent")
	}
	if len(in.Scopes) == 0 {
		return refused(schema.ReasonBadArguments, "scopes names none of calendar, gmail")
	}
	scopes, err := google.ScopesFor(strings.Join(in.Scopes, ","))
	if err != nil {
		return refused(schema.ReasonBadArguments, err.Error())
	}
	db := b.runner.Store
	oauth, found, err := google.ReadOAuthClient(google.ClientFilePath(db.DataDir()))
	if err != nil || !found {
		detail := ""
		if err != nil {
			detail = err.Error()
		}
		return refused(ReasonNoClient, detail)
	}
	base := home.Base(db)
	if base == "" {
		return refused(ReasonNoPublicAddress, "")
	}
	consent, err := google.Begin(db, oauth, identity, base, scopes, b.task.ID, b.step.ID)
	if err != nil {
		return refused(schema.ReasonStoreError, err.Error())
	}
	_ = db.Append(EventGoogleAsked, b.eventIDs, map[string]any{
		"as": string(identity), "scopes": in.Scopes, "stepId": b.step.ID,
	})
	answer, _ := say(schema.GoogleConnectResult{Status: ConnectAsked, As: string(identity),
		Scopes: in.Scopes})
	answer.Asked = consent.URL
	if in.Why != "" {
		answer.Asked = in.Why + "\n" + consent.URL
	}
	return answer, true
}
