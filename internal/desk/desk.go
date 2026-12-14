// Package desk is the writer's workspace: a git clone of the memory tree with
// the occasion's record beside it, and bash run on it under bwrap with no
// network and nothing of this machine writable but the workspace.
package desk

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Mount is where the workspace is seen from inside the sandbox.
const Mount = "/desk"

// TreeDir is the clone of the memory tree inside the workspace.
const TreeDir = "memory"

// ScratchDir is the workspace directory the sandbox sees as /tmp.
const ScratchDir = "tmp"

const (
	DefaultTimeout = 2 * time.Minute
	MaxTimeout     = 10 * time.Minute
	OutputLimit    = 64 << 10
)

type Desk struct {
	Root string
	// Base is the commit the clone was made at; the changes are read against it.
	Base string
	// Env is set in every shell the desk runs.
	Env map[string]string
}

func Open(memoryRoot, under, name string) (*Desk, error) {
	if _, err := exec.LookPath("bwrap"); err != nil {
		return nil, errors.New("bwrap is not installed, and the writer's bash runs only under it")
	}
	if err := os.MkdirAll(under, 0o700); err != nil {
		return nil, err
	}
	root, err := os.MkdirTemp(under, name+"-")
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(root, ScratchDir), 0o700); err != nil {
		return nil, err
	}
	tree := filepath.Join(root, TreeDir)
	if !hasCommit(memoryRoot) {
		// A store that has written no file yet has no tree to clone; the desk starts empty.
		if err := os.MkdirAll(tree, 0o700); err != nil {
			return nil, err
		}
		if _, err := git(tree, "init", "-q"); err != nil {
			return nil, err
		}
		if _, err := git(tree, "commit", "-q", "--allow-empty", "-m", "Empty tree"); err != nil {
			return nil, err
		}
	} else if _, err := git(root, "clone", "-q", "--no-hardlinks", memoryRoot, tree); err != nil {
		return nil, err
	}
	base, err := git(tree, "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	return &Desk{Root: root, Base: strings.TrimSpace(base)}, nil
}

func (d *Desk) Put(rel, text string) error {
	where := filepath.Join(d.Root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(where), 0o700); err != nil {
		return err
	}
	return os.WriteFile(where, []byte(text), 0o600)
}

type Result struct {
	Exit     int    `json:"exit,omitempty"`
	Stdout   string `json:"stdout,omitempty"`
	Stderr   string `json:"stderr,omitempty"`
	TimedOut bool   `json:"timed_out,omitempty"`
	Cut      bool   `json:"cut,omitempty"`
}

func (d *Desk) Run(ctx context.Context, command string, timeout time.Duration) (Result, error) {
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	if timeout > MaxTimeout {
		timeout = MaxTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bwrap", append(sandbox(d.Root, d.Env), "bash", "-c", command)...)
	stdout, stderr := &capped{}, &capped{}
	cmd.Stdout, cmd.Stderr = stdout, stderr
	err := cmd.Run()
	out := Result{Stdout: stdout.String(), Stderr: stderr.String(), Cut: stdout.cut || stderr.cut}
	if ctx.Err() == context.DeadlineExceeded {
		out.TimedOut, out.Exit = true, 124
		return out, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		out.Exit = exit.ExitCode()
		return out, nil
	}
	return out, err
}

func sandbox(root string, env map[string]string) []string {
	args := []string{
		"--unshare-all", "--die-with-parent", "--new-session", "--clearenv",
		"--ro-bind", "/usr", "/usr",
		"--symlink", "usr/bin", "/bin", "--symlink", "usr/lib", "/lib",
		"--symlink", "usr/lib64", "/lib64", "--symlink", "usr/sbin", "/sbin",
	}
	for _, file := range []string{"/etc/alternatives", "/etc/ld.so.cache", "/etc/passwd",
		"/etc/group", "/etc/localtime"} {
		if _, err := os.Stat(file); err == nil {
			args = append(args, "--ro-bind", file, file)
		}
	}
	// /tmp is a directory of the desk, so a file written there lasts from one call to the next.
	names := make([]string, 0, len(env))
	for name := range env {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		args = append(args, "--setenv", name, env[name])
	}
	return append(args,
		"--proc", "/proc", "--dev", "/dev", "--bind", filepath.Join(root, ScratchDir), "/tmp",
		"--bind", root, Mount, "--chdir", Mount+"/"+TreeDir,
		"--setenv", "PATH", "/usr/bin",
		"--setenv", "HOME", Mount,
		"--setenv", "LANG", "C.UTF-8",
		"--setenv", "GIT_AUTHOR_NAME", "errata-agent writer",
		"--setenv", "GIT_AUTHOR_EMAIL", "agent@errata.example",
		"--setenv", "GIT_COMMITTER_NAME", "errata-agent writer",
		"--setenv", "GIT_COMMITTER_EMAIL", "agent@errata.example",
	)
}

type capped struct {
	bytes.Buffer
	cut bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := OutputLimit - c.Len(); room < len(p) {
		if room > 0 {
			c.Buffer.Write(p[:room])
		}
		c.cut = true
		return len(p), nil
	}
	return c.Buffer.Write(p)
}

// Change is one file of the tree that differs from the base commit. Text is
// empty for a file that is gone; Was is empty for a new one.
type Change struct {
	Path string
	Text string
	Was  string
	Gone bool
}

func (d *Desk) Changes() ([]Change, error) {
	tree := filepath.Join(d.Root, TreeDir)
	if _, err := git(tree, "add", "-A"); err != nil {
		return nil, err
	}
	listed, err := git(tree, "diff", "--cached", "--name-status", "--no-renames", "-z", d.Base)
	if err != nil {
		return nil, err
	}
	fields := strings.Split(strings.TrimSuffix(listed, "\x00"), "\x00")
	out := []Change{}
	for i := 0; i+1 < len(fields); i += 2 {
		status, path := fields[i], fields[i+1]
		change := Change{Path: path}
		if !strings.HasPrefix(status, "A") {
			change.Was, _ = git(tree, "show", d.Base+":"+path)
		}
		if strings.HasPrefix(status, "D") {
			change.Gone = true
		} else {
			raw, err := os.ReadFile(filepath.Join(tree, filepath.FromSlash(path)))
			if err != nil {
				return nil, err
			}
			change.Text = string(raw)
		}
		out = append(out, change)
	}
	return out, nil
}

func (d *Desk) Log() string {
	out, _ := git(filepath.Join(d.Root, TreeDir), "log", "--format=%s%n%b", d.Base+"..HEAD")
	return strings.TrimSpace(out)
}

func hasCommit(repo string) bool {
	if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
		return false
	}
	_, err := git(repo, "rev-parse", "-q", "--verify", "HEAD")
	return err == nil
}

func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	env := []string{}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	cmd.Env = append(env, "GIT_AUTHOR_NAME=errata-agent writer",
		"GIT_AUTHOR_EMAIL=agent@errata.example", "GIT_COMMITTER_NAME=errata-agent writer",
		"GIT_COMMITTER_EMAIL=agent@errata.example")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}
