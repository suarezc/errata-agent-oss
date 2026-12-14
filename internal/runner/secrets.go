package runner

import (
	"encoding/json"
	"html"
	"strings"
	"sync"
)

const SecretMask = "(secret, not recorded)"

const SecretFloor = 4

type Secrets struct {
	mu    sync.Mutex
	forms []string
}

func (s *Secrets) Keep(value string) {
	if s == nil {
		return
	}
	value = strings.TrimSpace(value)
	if len(value) < SecretFloor {
		return
	}
	for _, form := range writtenForms(value) {
		s.add(form)
	}
}

func (s *Secrets) add(form string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, known := range s.forms {
		if known == form {
			return
		}
	}
	s.forms = append(s.forms, form)
}

func writtenForms(value string) []string {
	forms := []string{value, jsonInner(value, true), jsonInner(value, false),
		markupEscaped(value), html.EscapeString(value)}
	out := []string{}
	for _, form := range forms {
		if form == "" || (len(out) > 0 && contains(out, form)) {
			continue
		}
		out = append(out, form)
	}
	return out
}

func jsonInner(value string, escapeHTML bool) string {
	var b strings.Builder
	encoder := json.NewEncoder(&b)
	encoder.SetEscapeHTML(escapeHTML)
	if encoder.Encode(value) != nil {
		return ""
	}
	return strings.TrimSuffix(strings.Trim(strings.TrimSpace(b.String()), `"`), `"`)
}

func markupEscaped(value string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(value)
}

func contains(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}

func (s *Secrets) Scrub(text string) string {
	if s == nil || text == "" {
		return text
	}
	s.mu.Lock()
	forms := append([]string(nil), s.forms...)
	s.mu.Unlock()
	for _, form := range forms {
		text = strings.ReplaceAll(text, form, SecretMask)
	}
	return text
}

func (s *Secrets) ScrubMap(payload map[string]any) map[string]any {
	if s == nil || len(payload) == 0 {
		return payload
	}
	out := make(map[string]any, len(payload))
	for key, value := range payload {
		out[key] = s.scrubValue(value)
	}
	return out
}

func (s *Secrets) scrubValue(value any) any {
	switch typed := value.(type) {
	case string:
		return s.Scrub(typed)
	case []string:
		out := make([]string, len(typed))
		for i, item := range typed {
			out[i] = s.Scrub(item)
		}
		return out
	case map[string]any:
		return s.ScrubMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = s.scrubValue(item)
		}
		return out
	}
	return value
}

func (r *Runner) secretsFor(stepID string) *Secrets {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.handled == nil {
		r.handled = map[string]*Secrets{}
	}
	if held, found := r.handled[stepID]; found {
		return held
	}
	held := &Secrets{}
	r.handled[stepID] = held
	return held
}

func (r *Runner) forgetSecrets(stepID string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	delete(r.handled, stepID)
}

func (r *Runner) scrub(stepID, text string) string {
	r.mu.Lock()
	held := r.handled[stepID]
	r.mu.Unlock()
	return held.Scrub(text)
}
