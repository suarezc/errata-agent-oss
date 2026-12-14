package trial

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

func TestALaneWithNoGitOnItsPathStillRuns(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	t.Setenv(model.EnvProvider, model.ProviderMock)
	dir := t.TempDir()
	seeded, err := Seed(dir)
	if err != nil {
		t.Fatalf("seed: %v", err)
	}
	db, err := store.Open(dir)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { db.Close() })
	path := db.StandingPath(seeded.Standing)
	if path == "" {
		t.Fatalf("the seeded subject has no file")
	}
	if _, err := os.Stat(filepath.Join(dir, store.MemoryDir, ".git")); !os.IsNotExist(err) {
		t.Errorf("a repository appeared with no git to make one (%v)", err)
	}

	models := model.NewRegistry(nil)
	c := core.New(db, models, browser.NewFake())
	t.Cleanup(c.Wait)

	notes := "The rail passes go on sale on the 1st."
	if _, err := c.UpdateStanding(seeded.Standing, store.StandingUpdate{Notes: &notes}); err != nil {
		t.Fatalf("an owner edit failed without git: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, store.MemoryDir, filepath.FromSlash(path)))
	if err != nil || !strings.Contains(string(raw), notes) {
		t.Errorf("the file = %q (%v)", raw, err)
	}
	failed, err := db.EventsOfType(core.EventMemoryCommitFailed, 10)
	if err != nil || len(failed) == 0 {
		t.Fatalf("commit failures = %d (%v)", len(failed), err)
	}
	for _, event := range failed {
		if !strings.Contains(string(event.Payload), `"why":`) {
			t.Errorf("a failure without its reason: %s", event.Payload)
		}
	}
}
