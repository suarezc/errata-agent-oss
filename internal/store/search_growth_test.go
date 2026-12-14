package store

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/embed"
)

// SEARCH_GROWTH_DB names a directory holding a copy of errata-agent.db (and,
// optionally, a memory/ tree) to run the real search_record path against.
// Unset, the growth benchmark and its stage breakdown are skipped.
const growthDBEnv = "SEARCH_GROWTH_DB"

const growthModelEnv = "SEARCH_GROWTH_MODEL"

const growthServerEnv = "SEARCH_GROWTH_LLAMA_SERVER"

type growthQuery struct{ text, scope string }

// growthQueries are search_record calls from a real turn log, picked for holding no since/until/task filter, so the same words are asked of
// every corpus size.
var growthQueries = []growthQuery{
	{"tech-forward hotel San Francisco SF", ""},
	{"San Francisco hotel asked recommendation startup modern", "conversation"},
	{"tech hotel robot app key San Francisco stay", ""},
	{"DCA PIA return flight Washington Reagan Peoria departure", ""},
	{"AA5550 DCA PIA date time September 2026", ""},
	{"Harbor Hostel address New York current lodging September 25", ""},
	{"tech forward SF hotel", ""},
	{"SF hotel citizenM YOTEL Hotel Vesta tech", ""},
}

// growthWords is tools.terms, copied so the benchmark splits words the way
// the search_record handler does without importing internal/tools here.
func growthWords(text string) []string {
	out := []string{}
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !('a' <= r && r <= 'z' || '0' <= r && r <= '9' || r == '%' || r == '.')
	}) {
		if len(word) > 1 {
			out = append(out, word)
		}
	}
	return out
}

func growthLlamaServer() string {
	if found, err := exec.LookPath("llama-server"); err == nil {
		return found
	}
	for _, path := range []string{
		os.ExpandEnv("$HOME/.local/llama-b11112/llama-server"),
		os.ExpandEnv("$HOME/llama.cpp/build/bin/llama-server"),
	} {
		if _, err := os.Stat(path); err == nil {
			return path
		}
	}
	return ""
}

func growthModelFile() string {
	if file := strings.TrimSpace(os.Getenv(growthModelEnv)); file != "" {
		return file
	}
	return os.ExpandEnv("$HOME/errata-agent/data/models/embeddinggemma-300M-Q8_0.gguf")
}

// growthEmbedder starts a llama-server of its own, on its own port, so the
// benchmark never shares the live server's sidecar. It falls back to the
// fake embedder when no server binary or model file is found locally.
func growthEmbedder(t testing.TB) (embed.Embedder, func(), bool) {
	binary := strings.TrimSpace(os.Getenv(growthServerEnv))
	if binary == "" {
		binary = growthLlamaServer()
	}
	model := growthModelFile()
	if binary == "" {
		t.Log("no llama-server binary found: the growth benchmark uses the fake embedder")
		return &embed.Fake{Name: "fake-growth"}, func() {}, false
	}
	if _, err := os.Stat(model); err != nil {
		t.Log("no local model file found: the growth benchmark uses the fake embedder")
		return &embed.Fake{Name: "fake-growth"}, func() {}, false
	}
	sidecar := &embed.Sidecar{
		Binary: binary, File: model, Spec: embed.Specs[embed.Gemma],
		Threads: 2, Parallel: 1, Log: io.Discard,
	}
	sidecar.Start()
	client := &embed.Client{
		Spec: embed.Specs[embed.Gemma], Base: sidecar.URL, Tokenize: true,
		Timeout: 30 * time.Second, Ready: sidecar.Wait, Version: embed.FileVersion(model),
	}
	return client, sidecar.Stop, true
}

// growthWaitVectors polls Vectors() while waiting, so a run that needs to
// embed a real backlog (the fake-model prune, or missing history) shows its
// progress instead of sitting quiet until the deadline.
func growthWaitVectors(t testing.TB, s *Store, ctx context.Context) {
	t.Helper()
	settled := make(chan error, 1)
	go func() { settled <- s.WaitVectors(ctx) }()
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case err := <-settled:
			if err != nil {
				t.Fatalf("vectors did not settle: %v", err)
			}
			return
		case <-ticker.C:
			status, _ := s.Vectors()
			t.Logf("vectors: model=%s passages=%d embedded=%d pending=%d skipped=%d attempts=%d",
				status.Model, status.Passages, status.Embedded, status.Pending, status.Skipped,
				s.VectorAttempts())
		}
	}
}

func growthOpen(t testing.TB) (*Store, func(), bool) {
	dir := strings.TrimSpace(os.Getenv(growthDBEnv))
	if dir == "" {
		return nil, func() {}, false
	}
	s, err := OpenFile(filepath.Join(dir, DBFile))
	if err != nil {
		t.Fatalf("open %s: %v", dir, err)
	}
	return s, func() { s.Close() }, true
}

type stageTimes struct {
	byWords, subjectWords, embedOnly, locate, fuse, total time.Duration
	hits, subjects                                        int
}

// timedSearch mirrors Store.Search, stage by stage, so each stage's cost is
// visible on its own.
func timedSearch(t testing.TB, s *Store, ctx context.Context, q growthQuery) stageTimes {
	t.Helper()
	words := growthWords(q.text)
	kinds := hitKinds(q.scope)
	where, args := " AND kind IN ("+placeholders(len(kinds))+")", []any{}
	for _, kind := range kinds {
		args = append(args, kind)
	}
	var st stageTimes
	start := time.Now()

	t0 := time.Now()
	byWords, err := s.documents(words, where, args)
	st.byWords = time.Since(t0)
	if err != nil {
		t.Fatalf("documents: %v", err)
	}

	t1 := time.Now()
	subjectWords, err := s.documents(words, " AND kind = ?", []any{RecordStanding})
	st.subjectWords = time.Since(t1)
	if err != nil {
		t.Fatalf("documents(subjects): %v", err)
	}

	if v := s.vec.p.Load(); v != nil {
		te := time.Now()
		_, _ = v.embedder.Embed(ctx, []string{q.text}, embed.Query)
		st.embedOnly = time.Since(te)
	}

	keep := map[string]bool{}
	for _, kind := range kinds {
		keep[kind] = true
	}
	byMeaning, subjectMeaning := []Located{}, []Located{}
	var located LocateAnswer
	t2 := time.Now()
	if s.HasVectors() && strings.TrimSpace(q.text) != "" {
		located, err = s.Locate(ctx, LocateQuery{About: q.text})
		if err != nil {
			located = LocateAnswer{}
		}
	}
	st.locate = time.Since(t2)
	for _, row := range located.Rows {
		switch {
		case IsSubject(row.Kind):
			if len(subjectMeaning) < fusionDepth {
				subjectMeaning = append(subjectMeaning, row)
			}
		case keep[row.Kind]:
			if len(byMeaning) < fusionDepth {
				byMeaning = append(byMeaning, row)
			}
		}
	}

	t3 := time.Now()
	hits, err := s.fuse(byWords, byMeaning, RecencyWeight)
	if err != nil {
		t.Fatalf("fuse: %v", err)
	}
	subjects, err := s.fuse(subjectWords, subjectMeaning, 0)
	if err != nil {
		t.Fatalf("fuse(subjects): %v", err)
	}
	st.fuse = time.Since(t3)
	st.hits, st.subjects = len(hits), len(subjects)
	st.total = time.Since(start)
	return st
}

func avg(times []time.Duration) time.Duration {
	if len(times) == 0 {
		return 0
	}
	var sum time.Duration
	for _, t := range times {
		sum += t
	}
	return sum / time.Duration(len(times))
}

// TestSearchRecordGrowth runs the real search_record path against a copy of
// the record named by SEARCH_GROWTH_DB, per query and by stage, so a size
// comparison between two copies shows which stage grows.
func TestSearchRecordGrowth(t *testing.T) {
	s, closeStore, ok := growthOpen(t)
	if !ok {
		t.Skip(growthDBEnv + " is not set")
	}
	defer closeStore()

	embedder, stop, real := growthEmbedder(t)
	defer stop()
	s.AttachEmbedderLog(embedder, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	growthWaitVectors(t, s, ctx)
	if !real {
		t.Log("using the fake embedder: query-embedding time below is not the network round trip")
	}

	var byWords, subjectWords, embedOnly, locate, fuse, total []time.Duration
	for _, q := range growthQueries {
		st := timedSearch(t, s, ctx, q)
		byWords = append(byWords, st.byWords)
		subjectWords = append(subjectWords, st.subjectWords)
		embedOnly = append(embedOnly, st.embedOnly)
		locate = append(locate, st.locate)
		fuse = append(fuse, st.fuse)
		total = append(total, st.total)
		t.Logf("query=%q scope=%q byWords=%v subjectWords=%v embedOnly=%v locate=%v fuse=%v total=%v hits=%d subjects=%d",
			q.text, q.scope, st.byWords, st.subjectWords, st.embedOnly, st.locate, st.fuse, st.total,
			st.hits, st.subjects)
	}
	t.Logf("AVERAGE byWords=%v subjectWords=%v embedOnly=%v locate=%v fuse=%v total=%v",
		avg(byWords), avg(subjectWords), avg(embedOnly), avg(locate), avg(fuse), avg(total))
}

// BenchmarkSearchRecord drives Store.Search itself, unmodified, for a
// -cpuprofile of the real path.
func BenchmarkSearchRecord(b *testing.B) {
	s, closeStore, ok := growthOpen(b)
	if !ok {
		b.Skip(growthDBEnv + " is not set")
	}
	defer closeStore()

	embedder, stop, _ := growthEmbedder(b)
	defer stop()
	s.AttachEmbedderLog(embedder, nil)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	growthWaitVectors(b, s, ctx)

	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		q := growthQueries[i%len(growthQueries)]
		if _, err := s.Search(ctx, SearchQuery{Text: q.text, Words: growthWords(q.text), Scope: q.scope}); err != nil {
			b.Fatal(err)
		}
	}
}
