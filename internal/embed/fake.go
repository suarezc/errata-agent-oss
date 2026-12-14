package embed

import (
	"context"
	"hash/fnv"
	"strings"
	"sync"
	"unicode"
)

type Fake struct {
	Name string

	Size int

	Same map[string]string

	mu     sync.Mutex
	texts  []string
	tried  []string
	fail   error
	refuse string
	gate   chan struct{}
}

func (f *Fake) Refuse(word string) {
	f.mu.Lock()
	f.refuse = word
	f.mu.Unlock()
}

func (f *Fake) Tried() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.tried...)
}

func (f *Fake) Model() string {
	if f.Name == "" {
		return "fake"
	}
	return f.Name
}

func (f *Fake) Dims() int {
	if f.Size <= 0 {
		return 256
	}
	return f.Size
}

func (f *Fake) Fail(err error) {
	f.mu.Lock()
	f.fail = err
	f.mu.Unlock()
}

func (f *Fake) Hold() {
	f.mu.Lock()
	f.gate = make(chan struct{})
	f.mu.Unlock()
}

func (f *Fake) Release() {
	f.mu.Lock()
	if f.gate != nil {
		close(f.gate)
		f.gate = nil
	}
	f.mu.Unlock()
}

func (f *Fake) Embedded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.texts...)
}

func (f *Fake) Embed(ctx context.Context, texts []string, role Role) ([][]float32, error) {
	f.mu.Lock()
	gate, fail, refuse := f.gate, f.fail, f.refuse
	if role == Document {
		f.tried = append(f.tried, texts...)
	}
	f.mu.Unlock()
	if gate != nil && role == Document {
		select {
		case <-gate:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if fail != nil && role == Document {
		return nil, fail
	}
	if refuse != "" && role == Document {
		for _, text := range texts {
			if strings.Contains(text, refuse) {
				return nil, &Refused{Why: "the fake refuses " + refuse}
			}
		}
	}
	out := make([][]float32, len(texts))
	for i, text := range texts {
		out[i] = f.vector(text)
	}
	if role == Document {
		f.mu.Lock()
		f.texts = append(f.texts, texts...)
		f.mu.Unlock()
	}
	return out, nil
}

func (f *Fake) vector(text string) []float32 {
	vec := make([]float32, f.Dims())
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, word := range words {
		if same, ok := f.Same[word]; ok {
			word = same
		}
		h := fnv.New32a()
		h.Write([]byte(word))
		vec[int(h.Sum32())%len(vec)]++
	}
	Normalize(vec)
	return vec
}
