package embed

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const fakeChild = "ERRATA_EMBED_FAKE_LLAMA"

func TestMain(m *testing.M) {
	if os.Getenv(fakeChild) == "1" {
		fakeLlama()
		return
	}
	os.Exit(m.Run())
}

func fakeLlama() {
	port := ""
	for i, arg := range os.Args {
		if arg == "--port" && i+1 < len(os.Args) {
			port = os.Args[i+1]
		}
	}
	if record := os.Getenv(fakeChild + "_ARGS"); record != "" {
		_ = os.WriteFile(record, []byte(strings.Join(os.Args[1:], " ")), 0o600)
	}
	mux := http.NewServeMux()
	var answered atomic.Int64
	hang := os.Getenv(fakeChild+"_HANG") == "1"
	mux.HandleFunc("/health", func(w http.ResponseWriter, r *http.Request) {
		if hang && answered.Add(1) > 1 {
			select {}
		}
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	})
	mux.HandleFunc("/v1/embeddings", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&in)
		data := []map[string]any{}
		for i := range in.Input {
			vec := make([]float32, 768)
			vec[i%768] = 1
			data = append(data, map[string]any{"index": i, "embedding": vec})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	})
	_ = http.ListenAndServe("127.0.0.1:"+port, mux)
}

func alive(pid int) bool {
	return pid > 0 && syscall.Kill(pid, 0) == nil
}

func fakeSidecar(t *testing.T) *Sidecar {
	t.Helper()
	record := t.TempDir() + "/args"
	return &Sidecar{
		Binary: os.Args[0], File: "/models/gemma.gguf", Spec: Specs[Gemma],
		Env: append(os.Environ(), fakeChild+"=1", fakeChild+"_ARGS="+record),
		Log: discard{},
	}
}

type discard struct{}

func (discard) Write(p []byte) (int, error) { return len(p), nil }

func waitUp(t *testing.T, s *Sidecar) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := s.Wait(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestTheSidecarStartsServesAndStopsWithNoOrphan(t *testing.T) {
	s := fakeSidecar(t)
	s.Start()
	waitUp(t, s)
	pid := s.PID()
	if !alive(pid) {
		t.Fatalf("the child %d is not running", pid)
	}
	client := &Client{Spec: Specs[Gemma], Base: s.URL, Ready: s.Wait}
	vecs, err := client.Embed(context.Background(), []string{"a", "b"}, Query)
	if err != nil || len(vecs) != 2 {
		t.Fatalf("the child answered %d vectors, %v", len(vecs), err)
	}
	s.Stop()
	deadline := time.Now().Add(5 * time.Second)
	for alive(pid) {
		if time.Now().After(deadline) {
			t.Fatalf("the child %d outlived Stop", pid)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if s.URL() != "" {
		t.Error("a stopped sidecar still names an address")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.Wait(ctx); !errors.Is(err, ErrStopped) {
		t.Errorf("waiting on a stopped sidecar answered %v", err)
	}
}

func TestTheSidecarComesBackAfterItDies(t *testing.T) {
	s := fakeSidecar(t)
	s.Start()
	defer s.Stop()
	waitUp(t, s)
	first := s.PID()
	if err := syscall.Kill(first, syscall.SIGKILL); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(20 * time.Second)
	for s.Starts() < 2 || s.URL() == "" {
		if time.Now().After(deadline) {
			t.Fatalf("the sidecar did not come back: %d starts", s.Starts())
		}
		time.Sleep(20 * time.Millisecond)
	}
	if second := s.PID(); second == first || !alive(second) {
		t.Errorf("the second child is %d after %d", second, first)
	}
}

func TestTheSidecarIsInvokedWithTheMeasuredFlags(t *testing.T) {
	s := &Sidecar{File: "m.gguf", Spec: Specs[MiniLM]}
	got := " " + strings.Join(s.arguments(18123), " ") + " "
	for _, want := range []string{
		" --embedding ", " --cache-ram 0 ", " --pooling mean ", " -np 1 ", " -t 2 ",
		" -c 512 ", " -ub 512 ", " --host 127.0.0.1 ", " --port 18123 ", " -m m.gguf ",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the invocation %q lacks %q", got, want)
		}
	}
	s = &Sidecar{File: "g.gguf", Spec: Specs[Gemma], Threads: 6, Parallel: 2}
	got = " " + strings.Join(s.arguments(1), " ") + " "
	for _, want := range []string{" -t 6 ", " -np 2 ", " -c 4096 ", " -ub 2048 ", " --pooling mean "} {
		if !strings.Contains(got, want) {
			t.Errorf("the overridden invocation %q lacks %q", got, want)
		}
	}
}

func TestAWedgedSidecarIsRestarted(t *testing.T) {
	for _, how := range []string{"stopped", "hanging"} {
		t.Run(how, func(t *testing.T) {
			s := fakeSidecar(t)
			s.HealthEvery, s.HealthMisses = 100*time.Millisecond, 3
			if how == "hanging" {
				s.Env = append(s.Env, fakeChild+"_HANG=1")
			}
			s.Start()
			defer s.Stop()
			waitUp(t, s)
			first := s.PID()
			if how == "stopped" {
				if err := syscall.Kill(first, syscall.SIGSTOP); err != nil {
					t.Fatal(err)
				}
			}
			deadline := time.Now().Add(30 * time.Second)
			for s.Starts() < 2 {
				if time.Now().After(deadline) {
					t.Fatalf("a %s sidecar was never restarted", how)
				}
				time.Sleep(50 * time.Millisecond)
			}
			for alive(first) {
				if time.Now().After(deadline) {
					t.Fatalf("the %s child %d outlived its restart", how, first)
				}
				time.Sleep(50 * time.Millisecond)
			}
		})
	}
}

func TestTheChildGetsNoKeys(t *testing.T) {
	t.Setenv("LINQ_API_KEY", "secret")
	t.Setenv("ERRATA_AGENT_EMBED_KEY", "secret")
	env := strings.Join(ChildEnv(), "\n")
	if strings.Contains(env, "secret") || !strings.Contains(env, "PATH=") {
		t.Errorf("the child's environment is %q", env)
	}
}
