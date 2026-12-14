package turnlog

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// EnvBenchLog names a copy of a real turn log. The growth benchmarks skip without it.
const EnvBenchLog = "ERRATA_BENCH_TURNLOG"

// BenchmarkNextNumber times count and lastN on prefixes of the log in EnvBenchLog, cut at whole lines.
func BenchmarkNextNumber(b *testing.B) {
	source := strings.TrimSpace(os.Getenv(EnvBenchLog))
	if source == "" {
		b.Skip(EnvBenchLog + " is not set")
	}
	info, err := os.Stat(source)
	if err != nil {
		b.Fatal(err)
	}
	for _, mb := range []int64{36, 131, 264, 400, 527, 705} {
		size := mb << 20
		if size > info.Size() {
			size = info.Size()
		}
		path := prefix(b, source, size)
		b.Run(fmt.Sprintf("count/%dMB", mb), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := count(path); err != nil {
					b.Fatal(err)
				}
			}
		})
		b.Run(fmt.Sprintf("lastN/%dMB", mb), func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if _, err := lastN(path); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

// BenchmarkAppendModelLine times a whole Appended call with a model turn the size of a real one.
func BenchmarkAppendModelLine(b *testing.B) {
	for _, kb := range []int{3, 140, 390} {
		b.Run(fmt.Sprintf("%dKB", kb), func(b *testing.B) {
			dir := b.TempDir()
			turn := Turn{Kind: KindModel, Seat: SeatAgent, Prompt: strings.Repeat("p", kb<<10)}
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if _, err := Appended(dir, "channel/loop.jsonl", turn); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func prefix(b *testing.B, source string, size int64) string {
	b.Helper()
	in, err := os.Open(source)
	if err != nil {
		b.Fatal(err)
	}
	defer in.Close()
	raw, err := io.ReadAll(io.LimitReader(in, size))
	if err != nil {
		b.Fatal(err)
	}
	if cut := strings.LastIndexByte(string(raw), '\n'); cut >= 0 {
		raw = raw[:cut+1]
	}
	path := filepath.Join(b.TempDir(), "loop.jsonl")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		b.Fatal(err)
	}
	return path
}
