package runner

import (
	"context"

	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/owner"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

type ownerTools struct {
	runner   *Runner
	caller   *Caller
	eventIDs store.EventIDs
	task     store.Task
	step     store.Step

	// site is the host of the page open in this step; a seat with no page has none.
	site func() string
}

func (i *instruments) owners() ownerTools {
	return ownerTools{runner: i.runner, caller: i.caller, eventIDs: i.eventIDs,
		task: i.task, step: i.step}
}

func (b *browserTools) owners(ctx context.Context) ownerTools {
	return ownerTools{runner: b.runner, caller: b.caller, eventIDs: b.eventIDs,
		task: b.task, step: b.step, site: func() string { return b.hostHere(ctx) }}
}

func (b ownerTools) shareArtifact(call model.FunctionCall) (toolOutput, bool) {
	if call.Name != schema.ShareArtifactTool {
		return toolOutput{}, false
	}
	started := time.Now()
	in := schema.ShareCall(call.Arguments)
	say := func(out schema.ShareResult) (toolOutput, bool) {
		text := schema.Answer(out)
		b.caller.Tool(b.eventIDs, call.Name, argumentsOf(call), text, time.Since(started))
		return toolOutput{Output: text}, true
	}
	if in.ArtifactID == "" {
		return say(schema.ShareResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven})
	}
	// Links are private unless the owner asked for a public one.
	mint, scope := owner.Private, schema.SharePrivate
	if in.Public {
		mint, scope = owner.Public, schema.SharePublic
	}
	share, err := mint(b.runner.Store, in.ArtifactID, "")
	if err != nil {
		return say(schema.ShareResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Artifact: in.ArtifactID, Detail: err.Error()})
	}
	out := schema.ShareResult{Status: schema.StatusOK, Artifact: share.ArtifactID,
		Share: share.ID, Scope: scope, Address: owner.ShareURL(b.runner.Store, share.Key)}
	if in.Public && share.ExpiresAt != nil {
		out.ExpiresAt = *share.ExpiresAt
	}

	recorded := out
	recorded.Address = ""
	_ = b.runner.Store.Append(EventArtifactShared, b.eventIDs, recorded)
	return say(out)
}
