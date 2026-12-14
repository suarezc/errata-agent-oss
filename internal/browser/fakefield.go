package browser

import (
	"encoding/json"
	"regexp"
	"strings"
	"sync"

	"errata-agent/internal/mcp"
)

type FakeField struct {
	Shape string

	Max int

	Reads []string

	mu   sync.Mutex
	read int
	held string
}

func (f *FakeField) Held() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.held
}

func (f *FakeField) took(value string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.Max > 0 && len([]rune(value)) > f.Max {
		value = string([]rune(value)[:f.Max])
	}
	f.held = value
}

func (f *FakeField) reading() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.read < len(f.Reads) {
		value := f.Reads[f.read]
		f.read++
		return value
	}
	return f.held
}

var filledText = regexp.MustCompile(`\.fill\(("(?:[^"\\]|\\.)*")`)

var chosenOption = regexp.MustCompile(`\.selectOption\(\{ label: ("(?:[^"\\]|\\.)*")`)

func writtenBy(code string) (string, bool) {
	for _, pattern := range []*regexp.Regexp{filledText, chosenOption} {
		found := pattern.FindStringSubmatch(code)
		if found == nil {
			continue
		}
		var text string
		if json.Unmarshal([]byte(found[1]), &text) == nil {
			return text, true
		}
	}
	return "", false
}

func (f *Fake) fieldFor(code string) (*FakeField, bool) {
	for key, field := range f.Fields {
		if strings.Contains(code, key) {
			return field, true
		}
	}
	return nil, false
}

func (f *Fake) field(code string) (mcp.CallResult, bool) {
	field, known := f.fieldFor(code)
	if !known || field == nil {
		return mcp.CallResult{}, false
	}
	switch {
	case IsShapeProbe(code):
		return envelope(field.Shape), true
	case IsReadBack(code):
		return envelope(field.reading()), true
	}
	if written, wrote := writtenBy(code); wrote {
		field.took(written)
	}
	return mcp.CallResult{}, false
}

func envelope(value string) mcp.CallResult {
	said, err := json.Marshal(map[string]any{
		"errata": true, "frame": "", "value": value,
	})
	if err != nil {
		return mcp.CallResult{IsError: true, Text: err.Error()}
	}
	return mcp.CallResult{Text: string(said)}
}
