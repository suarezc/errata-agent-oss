package store

import (
	"encoding/json"
	"strings"
	"time"
)

const (
	MetaSources = "sources"

	MetaRetrievedAt = "retrievedAt"
)

type Source struct {
	URL string `json:"url"`

	Retrieved string `json:"retrieved,omitempty"`
}

func SourcesToMeta(sources []Source) []any {
	out := make([]any, 0, len(sources))
	for _, source := range sources {
		entry := map[string]any{"url": source.URL}
		if source.Retrieved != "" {
			entry["retrieved"] = source.Retrieved
		}
		out = append(out, entry)
	}
	return out
}

func SourcesFromMeta(meta map[string]any) []Source {
	raw, ok := meta[MetaSources]
	if !ok {
		return nil
	}
	encoded, err := json.Marshal(raw)
	if err != nil {
		return nil
	}
	var out []Source
	if json.Unmarshal(encoded, &out) != nil {
		return nil
	}
	kept := out[:0]
	for _, source := range out {
		if strings.TrimSpace(source.URL) != "" {
			kept = append(kept, source)
		}
	}
	return kept
}

func RetrievedFromMeta(meta map[string]any) string {
	at, _ := meta[MetaRetrievedAt].(string)
	return strings.TrimSpace(at)
}

func WithSources(meta map[string]any, sources []Source) map[string]any {
	if len(sources) == 0 {
		return meta
	}
	if meta == nil {
		meta = map[string]any{}
	}
	meta[MetaSources] = SourcesToMeta(sources)
	if at := newest(sources); at != "" {
		meta[MetaRetrievedAt] = at
	}
	return meta
}

func newest(sources []Source) string {
	best, at := "", time.Time{}
	for _, source := range sources {
		parsed, err := time.Parse(time.RFC3339, source.Retrieved)
		if err != nil {
			continue
		}
		if best == "" || parsed.After(at) {
			best, at = source.Retrieved, parsed
		}
	}
	return best
}
