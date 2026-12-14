package tools

import (
	"context"
	"errors"
	"io/fs"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/boxes"
	"errata-agent/internal/execd"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

type realBox struct {
	work, memory string
	set          *Set
}

func boxOver(t *testing.T, db *store.Store) *realBox {
	t.Helper()
	root := t.TempDir()
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				_ = os.Chmod(path, 0o755)
			}
			return nil
		})
	})
	work := filepath.Join(root, "work")
	daemon := &execd.Daemon{Token: "box-token", Root: work}
	handler, err := daemon.Handler()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	wasDir, wasHead := MemoryOnBox, MemoryHeadOnBox
	MemoryOnBox = filepath.Join(root, "memory")
	MemoryHeadOnBox = filepath.Join(root, "run", "errata-memory.head")
	t.Cleanup(func() { MemoryOnBox, MemoryHeadOnBox = wasDir, wasHead })

	session, err := boxes.Dial(store.Box{VMID: 9300, Address: server.URL}, "box-token")
	if err != nil {
		t.Fatal(err)
	}
	return &realBox{work: work, memory: MemoryOnBox, set: &Set{Seat: schema.Agent, Store: db,
		Shell: func(context.Context) (boxes.Session, boxes.Revival, error) { return session, boxes.Revival{}, nil }}}
}

func treeFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		if entry.IsDir() {
			if rel == ".git" {
				return fs.SkipDir
			}
			return nil
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out[filepath.ToSlash(rel)] = string(raw)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func sameTree(t *testing.T, server, box string) {
	t.Helper()
	want, got := treeFiles(t, server), treeFiles(t, box)
	if len(want) == 0 {
		t.Fatal("the server's memory tree has no files")
	}
	if _, ok := got[store.ReadmeFile]; !ok {
		t.Errorf("the box has no %s", store.ReadmeFile)
	}
	for path, text := range want {
		if got[path] != text {
			t.Errorf("%s on the box is not the server's file:\n%q\nwant:\n%q", path, got[path], text)
		}
	}
	for path := range got {
		if _, ok := want[path]; !ok {
			t.Errorf("the box has %s, which the server's tree does not", path)
		}
	}
}

func bashOK(t *testing.T, set *Set, command string) schema.BashResult {
	t.Helper()
	answer := set.BashAnswer(context.Background(), command, 0)
	if answer.Status != schema.StatusOK || answer.Exit != 0 {
		t.Fatalf("%q answered %+v", command, answer)
	}
	return answer
}

func TestTheMemoryTreeReachesTheBoxAndANewCommitReachesTheNextCommand(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on this machine")
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	lease, err := db.CreateStandingDocument(store.StandingInput{Title: "Lease", Notes: "renews in May"})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.CommitMemory("Lease opened"); err != nil {
		t.Fatal(err)
	}
	if db.MemoryCommit() == "" {
		t.Fatal("the store committed no memory tree")
	}
	box := boxOver(t, db)
	server := filepath.Join(db.DataDir(), store.MemoryDir)

	bashOK(t, box.set, "true")
	sameTree(t, server, box.memory)
	if _, err := os.Stat(filepath.Join(box.work, memoryUpload)); err == nil {
		t.Error("the upload was left in the workspace")
	}
	if info, err := os.Stat(filepath.Join(box.memory, store.ReadmeFile)); err != nil ||
		info.Mode().Perm()&0o222 != 0 {
		t.Errorf("the copy of %s is writable: %v %v", store.ReadmeFile, info.Mode(), err)
	}

	notes := "renews in June"
	if _, _, err := db.UpdateStandingDocument(lease.ID, store.StandingUpdate{Notes: &notes}); err != nil {
		t.Fatal(err)
	}
	if err := db.CommitMemory("Lease moved"); err != nil {
		t.Fatal(err)
	}
	read := bashOK(t, box.set, "cat "+shellQuote(filepath.Join(box.memory,
		"workstreams", "lease.md")))
	if !strings.Contains(read.Stdout, "renews in June") {
		t.Errorf("the next command read the old file:\n%s", read.Stdout)
	}
	sameTree(t, server, box.memory)
}

func TestARecordWithNoMemoryTreePutsNoTreeOnTheBox(t *testing.T) {
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if head := db.MemoryCommit(); head != "" {
		t.Fatalf("an empty record has memory commit %q", head)
	}
	box := boxOver(t, db)
	if got := bashOK(t, box.set, "echo ran").Stdout; got != "ran" {
		t.Errorf("the command answered %q", got)
	}
	if _, err := os.Stat(box.memory); err == nil {
		t.Error("a record with no memory tree put a tree on the box")
	}
}

func TestTheBashDescriptionNamesWhereTheMemoryCopyIs(t *testing.T) {
	if !strings.Contains(schema.BashTool.Text, MemoryOnBox) {
		t.Errorf("`bash` does not name %s", MemoryOnBox)
	}
}

type failingBox struct {
	put error
	run func(command string) (boxes.Result, error)
}

func (b failingBox) Run(_ context.Context, command string, _ int) (boxes.Result, error) {
	return b.run(command)
}

func (b failingBox) Put(context.Context, string, string) error { return b.put }

func TestAFailedMemorySyncIsRecordedAndTheCommandStillRuns(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on this machine")
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.CreateStandingDocument(store.StandingInput{Title: "Lease", Notes: "May"}); err != nil {
		t.Fatal(err)
	}
	if err := db.CommitMemory("Lease opened"); err != nil {
		t.Fatal(err)
	}
	for step, box := range map[string]failingBox{
		"put": {put: errors.New("disk full"), run: func(command string) (boxes.Result, error) {
			return boxes.Result{Exit: 1, Stdout: "ran"}, nil
		}},
		"install": {run: func(command string) (boxes.Result, error) {
			if strings.Contains(command, "tar -xzf") {
				return boxes.Result{Exit: 2, Stderr: "tar: bad archive"}, nil
			}
			return boxes.Result{Exit: 1, Stdout: "ran"}, nil
		}},
	} {
		set := &Set{Seat: schema.Agent, Store: db,
			Shell: func(context.Context) (boxes.Session, boxes.Revival, error) { return box, boxes.Revival{}, nil }}
		if got := set.BashAnswer(context.Background(), "echo ran", 5); got.Stdout != "ran" {
			t.Errorf("%s: the command did not run: %+v", step, got)
		}
	}
	events, err := db.EventsOfType(EventMemoryBoxSyncFailed, 0)
	if err != nil || len(events) != 2 {
		t.Fatalf("%s events = %d (%v), want one per failed sync", EventMemoryBoxSyncFailed,
			len(events), err)
	}
	joined := string(events[0].Payload) + string(events[1].Payload)
	for _, want := range []string{`"step":"put"`, "disk full", `"step":"install"`,
		"tar: bad archive"} {
		if !strings.Contains(joined, want) {
			t.Errorf("the events do not carry %q: %s", want, joined)
		}
	}
}

func TestAFailedMemorySyncIsRecordedOnceWhileItPersists(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on this machine")
	}
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	if _, err := db.CreateStandingDocument(store.StandingInput{Title: "Lease", Notes: "May"}); err != nil {
		t.Fatal(err)
	}
	if err := db.CommitMemory("Lease opened"); err != nil {
		t.Fatal(err)
	}
	head := db.MemoryCommit()
	failing := failingBox{put: errors.New("disk full"), run: func(command string) (boxes.Result, error) {
		return boxes.Result{Exit: 1, Stdout: "ran"}, nil
	}}
	synced := failingBox{run: func(command string) (boxes.Result, error) {
		if strings.Contains(command, MemoryHeadOnBox) {
			return boxes.Result{Stdout: head}, nil
		}
		return boxes.Result{Stdout: "ran"}, nil
	}}
	count := func() int {
		events, err := db.EventsOfType(EventMemoryBoxSyncFailed, 0)
		if err != nil {
			t.Fatal(err)
		}
		return len(events)
	}
	for i, step := range []struct {
		box  failingBox
		want int
	}{{failing, 1}, {failing, 1}, {failing, 1}, {synced, 1}, {failing, 2}} {
		box := step.box
		set := &Set{Seat: schema.Agent, Store: db,
			Shell: func(context.Context) (boxes.Session, boxes.Revival, error) { return box, boxes.Revival{}, nil }}
		set.BashAnswer(context.Background(), "echo ran", 5)
		if got := count(); got != step.want {
			t.Fatalf("after command %d: %d %s events, want %d", i+1, got,
				EventMemoryBoxSyncFailed, step.want)
		}
	}
}
