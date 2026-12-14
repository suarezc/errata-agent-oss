package runner

import (
	"context"
	"slices"
	"strings"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func (b *browserTools) credentials(ctx context.Context, call model.FunctionCall) (toolOutput, bool) {
	started := time.Now()
	said := func(output string) (toolOutput, bool) {
		b.caller.Tool(b.eventIDs, call.Name, argumentsOf(call), output, time.Since(started))
		return toolOutput{Output: output}, true
	}

	switch call.Name {
	case schema.CredentialsStoreTool:
		in := schema.CredentialsCall(call.Arguments)
		if in.Site == "" {
			in.Site = b.siteOfPage(ctx)
		}
		recordedArgs := prompts.CredentialsArgsRecorded(in)
		filed := func(out schema.CredentialsStoreResult) (toolOutput, bool) {
			answer := schema.Answer(out)
			b.caller.Tool(b.eventIDs, call.Name, recordedArgs, answer, time.Since(started))
			return toolOutput{Output: answer}, true
		}
		switch {
		case in.Site == "":
			return filed(schema.CredentialsStoreResult{Status: schema.StatusRefused,
				Reason: ReasonNoSiteNamed})
		case in.Name == "" || strings.TrimSpace(in.Password) == "":
			return filed(schema.CredentialsStoreResult{Status: schema.StatusRefused,
				Reason: schema.ReasonNothingGiven, Name: in.Name, Site: in.Site})
		case store.IsIntegration(in.Name):
			return filed(schema.CredentialsStoreResult{Status: schema.StatusRefused,
				Reason: ReasonNameReserved, Name: in.Name})
		}
		also, allowed := b.keptSites(in.Name, in.Also)
		if !allowed {
			return filed(schema.CredentialsStoreResult{Status: schema.StatusRefused,
				Reason: ReasonSiteNotAllowed, Name: in.Name, Site: in.Site})
		}

		b.secrets.Keep(in.Password)
		login, err := b.storeAccount(in.Name, in.Site, in.Username, in.Password, also)
		if err != nil {
			return filed(schema.CredentialsStoreResult{Status: schema.StatusError,
				Reason: schema.ReasonStoreError, Name: in.Name, Site: in.Site,
				Detail: err.Error()})
		}
		return filed(schema.CredentialsStoreResult{Status: schema.StatusOK,
			Name: in.Name, Site: login.Host, Also: login.Also, Username: in.Username})

	case schema.CredentialsDeleteTool:
		name := schema.CredentialsDeleteName(call.Arguments)
		login, found, err := b.login(name)
		if err == nil && found && store.IsIntegration(login.Name) {
			return said(schema.Answer(schema.CredentialsDeleteResult{
				Status: schema.StatusRefused, Reason: ReasonNameReserved, Name: name}))
		}
		if err == nil && found {
			err = b.runner.Store.Tx(func(tx *store.Store) error {
				if _, err := tx.DeleteAccount(login.ID); err != nil {
					return err
				}
				return tx.Append(EventCredentialDeleted, b.eventIDs, map[string]any{
					"integration": login.Host, "account": login.ID, "name": login.Name,
					"stepId": b.step.ID,
				})
			})
		}
		switch {
		case err != nil:
			return said(schema.Answer(schema.CredentialsDeleteResult{
				Status: schema.StatusError, Name: name, Detail: err.Error()}))
		case !found:
			return said(schema.Answer(schema.CredentialsDeleteResult{
				Status: schema.StatusNotFound, Name: name}))
		}
		return said(schema.Answer(schema.CredentialsDeleteResult{
			Status: schema.StatusOK, Name: login.Name, Site: login.Host}))
	}
	return toolOutput{}, false
}

func (b *browserTools) login(name string) (store.Login, bool, error) {
	if name == "" {
		return store.Login{}, false, nil
	}
	return b.runner.Store.NamedLogin(name)
}

// keptSites reads the hosts a store call keeps for a login: nil keeps the ones it has,
// and a list may drop hosts but adds none the owner has not approved.
func (b *browserTools) keptSites(name string, given []string) ([]string, bool) {
	if given == nil {
		return nil, true
	}
	login, _, err := b.login(name)
	if err != nil {
		return nil, false
	}
	kept := []string{}
	for _, site := range given {
		host := store.SiteHost(site)
		if !slices.Contains(login.Also, host) {
			return nil, false
		}
		if !slices.Contains(kept, host) {
			kept = append(kept, host)
		}
	}
	return kept, true
}

func (b *browserTools) storeAccount(name, site, username, password string,
	also []string) (store.Login, error) {
	var login store.Login
	err := b.runner.Store.Tx(func(tx *store.Store) error {
		account, err := tx.SetNamedAccount(name, site, username, password)
		if err != nil {
			return err
		}
		if also != nil {
			if err := tx.SetLoginAlso(account.ID, also); err != nil {
				return err
			}
		}
		if login, _, err = tx.NamedLogin(account.ID); err != nil {
			return err
		}
		return tx.Append(EventCredentialStored, b.eventIDs, map[string]any{
			"integration": site, "account": account.ID, "name": name, "also": login.Also,
			"stepId": b.step.ID,
		})
	})
	return login, err
}

const (
	ReasonNoSiteNamed    = "no_site_named"
	ReasonSiteNotAllowed = "site_not_allowed"
	ReasonNameReserved   = "name_reserved"
)

func (b *browserTools) siteOfPage(ctx context.Context) string {
	if b.toolbox == nil {
		return ""
	}
	snapshot, err := readSnapshot(ctx, b.toolbox)
	if err != nil {
		return ""
	}
	return prompts.SiteOfPage(snapshot)
}
