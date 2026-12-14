package vault

import (
	"strings"

	"errata-agent/internal/store"
)

// Bound is where a login or a secret fills: anywhere under Site's registered domain, and
// on each host in Also, which the owner approved.
type Bound struct {
	ID    string
	Site  string
	Also  []string
	Found bool
}

// IsBound says whether a kind fills only where its Bound allows.
func IsBound(kind string) bool {
	kind = strings.TrimSpace(strings.ToLower(kind))
	return kind == KindLogin || kind == KindSecret
}

func (b Bound) FillsOn(host string) bool {
	return b.Found && store.FillsOn(b.Site, b.Also, host)
}

// Sites lists where it fills, as vault_list writes them.
func (b Bound) Sites() []string {
	sites := []string{}
	if site := store.LoginSite(b.Site); site != "" {
		sites = append(sites, site)
	}
	return append(sites, b.Also...)
}

func (v *Vault) BoundTo(kind, name string) Bound {
	if v == nil || v.Store == nil {
		return Bound{}
	}
	switch kind = strings.TrimSpace(strings.ToLower(kind)); kind {
	case KindLogin:
		login, found, err := v.Store.NamedLogin(Key(KindLogin, name))
		if err != nil || !found || store.IsIntegration(login.Name) {
			return Bound{}
		}
		return Bound{ID: login.ID, Site: login.Host, Also: login.Also, Found: true}
	case KindSecret:
		fields, found, err := v.Store.VaultFields(KindSecret, Key(KindSecret, name))
		if err != nil || !found {
			return Bound{}
		}
		return Bound{Site: fields[SecretSite], Also: store.SplitSites(fields[SecretAlso]),
			Found: true}
	}
	return Bound{}
}

// ValueOn reads one field of a login or a secret for a page at host. It reads nothing
// where the item does not fill on host.
func (v *Vault) ValueOn(kind, name, field, host string) (string, bool) {
	if !IsBound(kind) || !v.BoundTo(kind, name).FillsOn(host) {
		return "", false
	}
	return v.read(kind, name, field)
}

// Value reads one field of a card, an address or a phone. A login and a secret are read
// with ValueOn, for the page they fill on.
func (v *Vault) Value(kind, name, field string) (string, bool) {
	if IsBound(kind) {
		return "", false
	}
	return v.read(kind, name, field)
}

func (v *Vault) read(kind, name, field string) (string, bool) {
	kind = strings.TrimSpace(strings.ToLower(kind))
	field = strings.TrimSpace(strings.ToLower(field))
	if v == nil || v.Store == nil || !Stored(kind, field) {
		return "", false
	}
	if kind == KindLogin {
		login, found, err := v.Store.NamedLogin(Key(KindLogin, name))
		if err != nil || !found || store.IsIntegration(login.Name) {
			return "", false
		}
		if field == "password" {
			return login.Password, login.Password != ""
		}
		username := strings.TrimSpace(login.Username)
		return username, username != ""
	}
	fields, found, err := v.Store.VaultFields(kind, Key(kind, name))
	if err != nil || !found {
		return "", false
	}
	if kind == KindCard && field == ExpiryField {
		expiry, on := ExpiryOf(fields)
		if !on {
			return "", false
		}
		return expiry.String(), true
	}
	value := strings.TrimSpace(fields[field])
	return value, value != ""
}
