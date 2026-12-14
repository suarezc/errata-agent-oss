package vault

import "strings"

func (v *Vault) All() ([]View, error) { return v.listing(true) }

func (view View) Secrets() []string {
	out := []string{}
	for _, field := range view.Fields {
		if field.Plain != "" {
			out = append(out, field.Name)
		}
	}
	return out
}

func (view View) Is(kind, name string) bool {
	kind = strings.TrimSpace(strings.ToLower(kind))
	if kind == "" || strings.TrimSpace(name) == "" {
		return false
	}
	if view.Kind != kind {
		return false
	}
	if view.Name == Key(kind, name) {
		return true
	}
	return kind == KindLogin && view.Site() == strings.ToLower(strings.TrimSpace(name))
}

// Site is a login's host: a login asked about by its site is every login on that site.
func (view View) Site() string {
	for _, field := range view.Fields {
		if field.Name == "host" {
			return field.Value
		}
	}
	return ""
}

type Listed struct {
	Kind   string   `json:"kind"`
	Name   string   `json:"name"`
	Fields []string `json:"fields"`
}

func Listing(views []View) []Listed {
	out := []Listed{}
	for _, view := range views {
		out = append(out, Listed{
			Kind: view.Kind, Name: view.Name, Fields: view.Secrets(),
		})
	}
	return out
}
