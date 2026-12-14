package runner

import (
	"regexp"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/store"
)

type Trail struct {
	mu      sync.Mutex
	touched []store.Source

	spent int
}

func (t *Trail) Touch(url string, at time.Time) {
	url = strings.TrimSpace(url)
	if t == nil || url == "" || !looksLikeURL(url) {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if n := len(t.touched); n > 0 && t.touched[n-1].URL == url {
		return
	}
	t.touched = append(t.touched, store.Source{
		URL: url, Retrieved: at.UTC().Format(time.RFC3339),
	})
}

func (t *Trail) TouchAll(text string, at time.Time) {
	for _, url := range urlsIn(text) {
		t.Touch(url, at)
	}
}

func (t *Trail) Last() string {
	if t == nil {
		return ""
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if n := len(t.touched); n > 0 {
		return t.touched[n-1].URL
	}
	return ""
}

func (t *Trail) Take() []store.Source {
	if t == nil {
		return nil
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	fresh := t.touched[t.spent:]
	t.spent = len(t.touched)
	out := make([]store.Source, 0, len(fresh))
	seen := map[string]bool{}
	for i := len(fresh) - 1; i >= 0; i-- {
		if seen[fresh[i].URL] {
			continue
		}
		seen[fresh[i].URL] = true
		out = append(out, fresh[i])
	}
	return out
}

var pageURL = regexp.MustCompile(`(?m)^- Page URL:\s*(\S+)`)

func PageURLOf(output string) string {
	if m := pageURL.FindStringSubmatch(output); m != nil {
		return m[1]
	}
	return ""
}

var links = regexp.MustCompile(`https?://[^\s<>")\]]+`)

func urlsIn(text string) []string {
	found := links.FindAllString(text, -1)
	out := make([]string, 0, len(found))
	for _, url := range found {
		out = append(out, strings.TrimRight(url, ".,;:"))
	}
	return out
}

func looksLikeURL(url string) bool {
	return strings.HasPrefix(url, "http://") || strings.HasPrefix(url, "https://")
}
