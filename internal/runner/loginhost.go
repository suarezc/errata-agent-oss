package runner

import (
	"fmt"
	"strings"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/vault"
)

const (
	EventCredentialRefused = "credential.refused"
)

const UntrustedHost = "untrusted host"

// refuseHost answers a vault_fill of a login or a secret on a page it does not fill on.
func (b *browserTools) refuseHost(in schema.VaultFillArgs, bound vault.Bound,
	host string) string {
	sites := bound.Sites()
	_ = b.runner.Store.Append(EventCredentialRefused, b.eventIDs, b.boundPayload(in, bound,
		map[string]any{"sites": sites, "host": host, "reason": UntrustedHost}))
	return untrustedLine(in.Kind, store.SiteHost(host), sites)
}

func (b *browserTools) usedOn(in schema.VaultFillArgs, bound vault.Bound, host string) {
	_ = b.runner.Store.Append(EventCredentialUsed, b.eventIDs, b.boundPayload(in, bound,
		map[string]any{"integration": bound.Site, "host": host}))
}

func (b *browserTools) boundPayload(in schema.VaultFillArgs, bound vault.Bound,
	extra map[string]any) map[string]any {
	payload := map[string]any{
		"kind": in.Kind, "name": in.Name, "field": in.Field, "stepId": b.step.ID,
	}
	if in.Kind == vault.KindLogin {
		payload["account"] = bound.ID
	}
	for key, value := range extra {
		payload[key] = value
	}
	return payload
}

func untrustedLine(kind, page string, sites []string) string {
	where := "this page is on " + page
	if page == "" {
		where = "this page will not say where it is"
	}
	fills := fmt.Sprintf("the %s fills on no site", kind)
	if len(sites) > 0 {
		fills = fmt.Sprintf("the %s fills on %s", kind, strings.Join(sites, ", "))
	}
	return fmt.Sprintf("a %s fills only on its own site: %s, and %s, so nothing was typed.",
		kind, where, fills)
}
