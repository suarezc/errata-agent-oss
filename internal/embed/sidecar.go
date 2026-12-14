package embed

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
)

type Sidecar struct {
	Binary string
	File   string
	Spec   Spec

	Threads  int
	Parallel int
	Port     int

	Args []string

	Env []string

	Log io.Writer

	HealthEvery time.Duration

	HealthMisses int

	mu      sync.Mutex
	url     string
	pid     int
	started bool
	stop    chan struct{}
	done    chan struct{}
	healthy atomic.Bool
	starts  atomic.Int64
}

const (
	DefaultThreads  = 2
	DefaultParallel = 1

	DefaultHealthEvery  = 5 * time.Second
	DefaultHealthMisses = 3
)

var ErrStopped = errors.New("embed: the sidecar is stopped")

func (s *Sidecar) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.started {
		return
	}
	s.started = true
	s.stop = make(chan struct{})
	s.done = make(chan struct{})
	go s.supervise()
}

func (s *Sidecar) Stop() {
	s.mu.Lock()
	if !s.started {
		s.mu.Unlock()
		return
	}
	select {
	case <-s.stop:
	default:
		close(s.stop)
	}
	done := s.done
	s.mu.Unlock()
	<-done
}

func (s *Sidecar) URL() string {
	if !s.healthy.Load() {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.url
}

func (s *Sidecar) PID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.pid
}

func (s *Sidecar) Starts() int { return int(s.starts.Load()) }

func (s *Sidecar) Wait(ctx context.Context) error {
	for {
		if s.healthy.Load() {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("embed: the sidecar is not up: %w", ctx.Err())
		case <-s.stopped():
			return ErrStopped
		case <-time.After(100 * time.Millisecond):
		}
	}
}

func (s *Sidecar) stopped() <-chan struct{} {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stop == nil {
		never := make(chan struct{})
		return never
	}
	return s.stop
}

func (s *Sidecar) arguments(port int) []string {
	threads, parallel := s.Threads, s.Parallel
	if threads <= 0 {
		threads = DefaultThreads
	}
	if parallel <= 0 {
		parallel = DefaultParallel
	}
	ctx := strconv.Itoa(s.Spec.Tokens * parallel)
	batch := strconv.Itoa(s.Spec.Tokens)
	args := []string{
		"-m", s.File, "--embedding", "--cache-ram", "0", "--pooling", s.Spec.Pooling,
		"-c", ctx, "-b", batch, "-ub", batch,
		"-np", strconv.Itoa(parallel), "-t", strconv.Itoa(threads),
		"--host", "127.0.0.1", "--port", strconv.Itoa(port), "--log-verbosity", "2",
	}
	return append(args, s.Args...)
}

func (s *Sidecar) supervise() {
	lockThread()
	defer close(s.done)
	backoff := time.Second
	for {
		ran := time.Now()
		s.runOnce()
		select {
		case <-s.stop:
			return
		default:
		}
		if time.Since(ran) > time.Minute {
			backoff = time.Second
		}
		select {
		case <-s.stop:
			return
		case <-time.After(backoff):
		}
		backoff = min(backoff*2, time.Minute)
	}
}

func (s *Sidecar) runOnce() {
	port := s.Port
	if port <= 0 {
		free, err := FreePort()
		if err != nil {
			s.logf("embed: no free port: %v\n", err)
			return
		}
		port = free
	}
	cmd := exec.Command(s.Binary, s.arguments(port)...)
	cmd.Env = s.Env
	if cmd.Env == nil {
		cmd.Env = ChildEnv()
	}
	cmd.Stdout, cmd.Stderr = s.Log, s.Log
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	dieWithParent(cmd.SysProcAttr)
	if err := cmd.Start(); err != nil {
		s.logf("embed: %s did not start: %v\n", s.Binary, err)
		return
	}
	s.starts.Add(1)
	url := "http://127.0.0.1:" + strconv.Itoa(port)
	s.mu.Lock()
	s.url, s.pid = url, cmd.Process.Pid
	s.mu.Unlock()
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	wedged := make(chan struct{})
	go s.watchHealth(url, exited, wedged)
	select {
	case <-exited:
		s.logf("embed: %s exited\n", s.Binary)
	case <-wedged:
		s.logf("embed: %s stopped answering its health check; restarting it\n", s.Binary)
		terminate(cmd.Process.Pid, exited)
	case <-s.stop:
		terminate(cmd.Process.Pid, exited)
	}
	s.healthy.Store(false)
	s.mu.Lock()
	s.url, s.pid = "", 0
	s.mu.Unlock()
}

func (s *Sidecar) watchHealth(url string, exited <-chan struct{}, wedged chan<- struct{}) {
	every, misses := s.HealthEvery, s.HealthMisses
	if every <= 0 {
		every = DefaultHealthEvery
	}
	if misses <= 0 {
		misses = DefaultHealthMisses
	}
	client := &http.Client{Timeout: every}
	poll, missed, up := 200*time.Millisecond, 0, false
	for {
		select {
		case <-exited:
			s.healthy.Store(false)
			return
		case <-time.After(poll):
		}
		response, err := client.Get(url + "/health")
		ok := err == nil && response.StatusCode == http.StatusOK
		if response != nil {
			response.Body.Close()
		}
		switch {
		case ok:
			missed, up, poll = 0, true, every
			s.healthy.Store(true)
		case up:
			missed++
			if missed >= misses {
				s.healthy.Store(false)
				close(wedged)
				return
			}
		}
	}
}

func terminate(pid int, exited <-chan struct{}) {
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	_ = syscall.Kill(-pid, syscall.SIGCONT)
	select {
	case <-exited:
		return
	case <-time.After(5 * time.Second):
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	<-exited
}

func (s *Sidecar) logf(format string, args ...any) {
	out := s.Log
	if out == nil {
		out = os.Stderr
	}
	fmt.Fprintf(out, format, args...)
}

var childEnv = []string{"PATH", "HOME", "TMPDIR", "LANG", "LC_ALL", "LD_LIBRARY_PATH"}

func ChildEnv() []string {
	out := []string{}
	for _, name := range childEnv {
		if value, set := os.LookupEnv(name); set {
			out = append(out, name+"="+value)
		}
	}
	return out
}

func FreePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}
