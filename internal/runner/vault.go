package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"errata-agent/internal/access"
	"errata-agent/internal/home"
	"errata-agent/internal/model"
	"errata-agent/internal/owner"
	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/vault"
)

func (b ownerTools) vaultTools(call model.FunctionCall) (toolOutput, bool) {
	started := time.Now()
	held := b.runner.Vault
	say := func(out any) (toolOutput, bool) {
		text := schema.Answer(out)
		b.caller.Tool(b.eventIDs, call.Name, argumentsOf(call), text, time.Since(started))
		return toolOutput{Output: text}, true
	}

	switch call.Name {
	case schema.VaultListTool:
		if held == nil {
			return say(schema.VaultListResult{Status: schema.StatusRefused,
				Reason: schema.ReasonNotOnThisServer})
		}
		return say(schema.VaultListResult{Status: schema.StatusOK, Held: held.Tell(),
			Page: owner.VaultURL(b.runner.Store)})

	case schema.RequestFromOwnerTool:
		in := schema.RequestCall(call.Arguments)
		if held == nil {
			return say(schema.RequestResult{Status: schema.StatusRefused,
				Reason: schema.ReasonNotOnThisServer})
		}

		onFile, missing := held.Split(in.Kind, in.Name, in.Fields)
		out := schema.RequestResult{OnFile: onFile}
		if !in.Show && in.Also == "" && len(onFile) > 0 && len(missing) == 0 {
			out.Status = RequestHeld
			return say(out)
		}
		site := in.Site
		if site == "" && b.site != nil && vault.IsBound(in.Kind) {
			site = b.site()
		}
		request, err := held.Request(vault.Ask{
			Kind: in.Kind, Name: in.Name, Site: site, Username: in.Username, Also: in.Also,
			Fields: missing, Why: in.Why,
			Show:   in.Show,
			TaskID: b.task.ID, StepID: b.step.ID,
		})
		if err != nil {

			return say(schema.RequestResult{Status: schema.StatusRefused,
				Reason: schema.ReasonBadArguments, Detail: err.Error()})
		}
		question := askQuestion(request, home.Base(b.runner.Store))
		out.Status, out.Request = RequestAsked, request.ID
		out.Fields, out.Minutes = request.Fields, int(vault.Window.Minutes())

		_ = b.runner.Store.Append(vault.EventRequested, b.eventIDs, map[string]any{
			"id": request.ID, "kind": request.Kind, "name": request.Name, "site": request.Site,
			"username": request.Username, "also": request.Also, "fields": request.Fields,
			"show":   request.Show,
			"stepId": b.step.ID,
		})
		answer, _ := say(out)
		answer.Asked = question
		return answer, true
	}
	return toolOutput{}, false
}

const (
	RequestAsked = "asked"

	RequestHeld = "held"
)

func askQuestion(request *vault.Request, base string) string {
	tail := fmt.Sprintf("The link works once and expires in %d minutes.",
		int(vault.Window.Minutes()))
	if len(request.Fields) == 0 {
		tail = fmt.Sprintf("The link expires in %d minutes.",
			int(vault.Window.Minutes()))
	}
	link := request.Link(base) + "\n" + tail
	if need := strings.TrimSpace(request.Why); need != "" {
		return need + "\n" + link
	}
	return link
}

func (b *browserTools) vaultFill(ctx context.Context,
	call model.FunctionCall) (model.FunctionCall, string) {

	in := schema.VaultFillCall(call.Arguments)
	in.Name = vault.Key(in.Kind, in.Name)
	b.expiry = nil
	if in.Kind == vault.KindCard && in.Field == vault.ExpiryField {
		return b.expiryCall(ctx, call, in)
	}
	held := b.runner.Vault
	value, onFile := "", false
	switch {
	case held == nil:
	case vault.IsBound(in.Kind):
		host := b.hostHere(ctx)
		bound := held.BoundTo(in.Kind, in.Name)
		if bound.Found && !bound.FillsOn(host) {
			return call, b.refuseHost(in, bound, host)
		}
		value, onFile = held.ValueOn(in.Kind, in.Name, in.Field, host)
		if onFile && value != "" {
			b.usedOn(in, bound, host)
		}
	default:
		value, onFile = held.Value(in.Kind, in.Name, in.Field)
	}
	if !onFile || value == "" {
		_ = b.runner.Store.Append(vault.EventRefused, b.eventIDs, map[string]any{
			"kind": in.Kind, "name": in.Name, "field": in.Field,
			"stepId": b.step.ID, "reason": "nothing on file",
		})
		return call, nothingOnFile(in.Kind, in.Name, in.Field)
	}
	// vault_list shows a login's username, so the record keeps it.
	if in.Kind != vault.KindLogin || in.Field != "username" {
		b.secrets.Keep(value)
	}
	typed, err := json.Marshal(schema.FillArgs{Label: in.Label, Text: value, At: in.At})
	if err != nil {
		return call, PlainToolError(schema.VaultFillTool, err.Error())
	}
	call.Name, call.Arguments = schema.LocatorFill, typed
	return call, ""
}

func nothingOnFile(kind, name, field string) string {
	what := field
	if def, known := vault.FieldOf(kind, field); known {
		what = strings.ToLower(def.Label)
	}
	return fmt.Sprintf("the owner has no %s on file for %s.", what, whichOne(kind, name))
}

func whichOne(kind, name string) string {
	switch {
	case kind == vault.KindCard && name != "":
		return "the card ending " + name
	case name != "":
		return fmt.Sprintf("the %s %q", kind, name)
	}
	return "that " + kind
}

func (b *browserTools) hostHere(ctx context.Context) string {
	if host := access.HostOf(b.where(b.tabs, "")); host != "" {
		return host
	}
	return parse.AccessDomain(b.siteOfPage(ctx))
}
