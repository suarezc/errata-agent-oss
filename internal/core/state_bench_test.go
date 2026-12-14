package core

import (
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

// EnvBenchRecord names a copy of a real record. The benchmarks below copy it again, open the copy and skip
// without it. Never point it at a live record: opening a record runs its migrations.
const EnvBenchRecord = "ERRATA_BENCH_RECORD"

func benchCore(b *testing.B) *Core {
	b.Helper()
	source := strings.TrimSpace(os.Getenv(EnvBenchRecord))
	if source == "" {
		b.Skip(EnvBenchRecord + " is not set")
	}
	dir := b.TempDir()
	in, err := os.Open(source)
	if err != nil {
		b.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(filepath.Join(dir, store.DBFile))
	if err != nil {
		b.Fatal(err)
	}
	if _, err := io.Copy(out, in); err != nil {
		b.Fatal(err)
	}
	if err := out.Close(); err != nil {
		b.Fatal(err)
	}
	s, err := store.Open(dir)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { s.Close() })
	return New(s, nil, nil)
}

// BenchmarkState times each part of the state the loop folds into the system prompt, on a copy of a real record.
func BenchmarkState(b *testing.B) {
	c := benchCore(b)
	tasks, err := c.Store.ListTasks()
	if err != nil {
		b.Fatal(err)
	}
	b.Logf("%d tasks", len(tasks))
	b.Run("State", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := c.State(); err != nil {
				b.Fatal(err)
			}
		}
	})
	b.Run("fold", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = c.fold("system")
		}
	})
	b.Run("seen-every-task", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			for _, task := range tasks {
				if _, err := c.seen(task); err != nil {
					b.Fatal(err)
				}
			}
		}
	})
	b.Run("closedTask-every-task", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			for _, task := range tasks {
				_ = c.closedTask(task)
			}
		}
	})
	b.Run("ListTasks", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_, _ = c.Store.ListTasks()
		}
	})
	b.Run("channelMessages", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = c.channelMessages(ChannelMessages)
		}
	})
	b.Run("OpenEntries", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_, _ = c.Store.OpenEntries()
		}
	})
	b.Run("StandingWakes", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_, _ = c.Store.StandingWakes()
		}
	})
	b.Run("StandingWindow", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_, _ = c.Store.StandingWindow(store.StandingWindowSize)
		}
	})
	b.Run("Preferences", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = runner.Preferences(c.Store)
		}
	})
	b.Run("OnePager", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			_ = runner.OnePager(c.Store)
		}
	})
}
