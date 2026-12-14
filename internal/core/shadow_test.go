package core

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

// shadowMarker is a line of the shadow prompt that the live prompt does not hold.
const shadowMarker = "The memory has four layers."

func shadowWrites(files map[string]string) model.MockRule {
	rule := model.DeskWrites(files)
	rule.When = shadowMarker
	return rule
}

func shadowing(t *testing.T, files map[string]string) *Core {
	t.Helper()
	needsDesk(t)
	c := loop(t, shadowWrites(files), rollsUp("09:12 the owner named the Yanagiya.", "Open"))
	if _, _, err := c.Store.UpdateOwner(store.OwnerUpdate{
		Name: ptr("Alex Rivera"), Timezone: ptr("America/New_York"),
	}); err != nil {
		t.Fatal(err)
	}
	writtenDown(t, c, "**Book somewhere with parking.**")
	spoke(t, c, "My contact at the Yanagiya is Mika Tanaka.")
	return c
}

// liveInputs is everything a live turn or the live writer's next pass reads.
func liveInputs(t *testing.T, c *Core, date string) map[string]string {
	t.Helper()
	out := map[string]string{}
	root := filepath.Join(c.Store.DataDir(), store.MemoryDir)
	_ = filepath.WalkDir(c.Store.DataDir(), func(where string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(c.Store.DataDir(), where)
		if entry.IsDir() {
			switch rel {
			case ShadowTreeDir, ShadowDir, DeskDir:
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasPrefix(entry.Name(), store.DBFile) {
			return nil
		}
		raw, err := os.ReadFile(where)
		if err != nil {
			return err
		}
		out["file "+rel] = string(raw)
		return nil
	})
	head, _ := gitIn(root, "rev-parse", "HEAD")
	out["memory HEAD"] = head
	events, err := c.Store.EventsBetween(store.Stamp(time.Unix(0, 0)),
		store.Stamp(time.Now().Add(time.Hour)), nil)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(events)
	out["events"] = string(raw)
	documents, err := c.Store.AllStandingDocuments()
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(documents)
	out["standing"] = string(raw)
	hits, err := c.Store.SearchTranscripts([]string{"Yanagiya"}, "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = json.Marshal(hits)
	out["transcripts"] = string(raw)
	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	out["loop state"] = LoopState(state)
	out["worker known"] = WorkerKnown(state)
	out["one-pager"] = c.OnePager()
	today, err := c.dayText(today(c))
	if err != nil {
		t.Fatal(err)
	}
	out["next record"] = today
	out["writer brief"] = c.deskBrief(occasion{kind: store.KindDay, title: date, date: date})
	return out
}

func gitIn(dir string, args ...string) (string, error) { return shadowGit(dir, args...) }

func TestTheShadowPassChangesNothingALiveTurnReads(t *testing.T) {
	date := ""
	c := shadowing(t, map[string]string{
		ShadowTopFile:           "Alex is in Kyoto in December. See [[yanagiya]].",
		"pages/yanagiya.md":     "Mika Tanaka runs the front desk, said by the owner.",
		"days/placeholder.md":   "The owner named the Yanagiya.",
		"pages/not-markdown.sh": "echo kept out",
	})
	t.Setenv(EnvShadowMemory, "1")
	date = today(c)

	_, occ, err := c.consolidateDay(context.Background(), date)
	if err != nil {
		t.Fatal(err)
	}
	before := liveInputs(t, c, date)
	c.shadowAfter(context.Background(), occ)
	after := liveInputs(t, c, date)

	for name, was := range before {
		if after[name] != was {
			t.Errorf("%s changed in the shadow pass:\nwas %q\nnow %q", name, was, after[name])
		}
	}
	for name := range after {
		if _, ok := before[name]; !ok {
			t.Errorf("the shadow pass added %s to the live data", name)
		}
	}
	top, err := os.ReadFile(filepath.Join(c.ShadowTree(), ShadowTopFile))
	if err != nil || !strings.Contains(string(top), "[[yanagiya]]") {
		t.Errorf("the shadow top page reads %q (%v), want the pass's page", top, err)
	}
	if _, err := os.Stat(filepath.Join(c.ShadowTree(), "pages", "not-markdown.sh")); err == nil {
		t.Errorf("the shadow tree holds a file that is not Markdown")
	}
	own, err := store.Open(filepath.Join(c.Store.DataDir(), ShadowDir))
	if err != nil {
		t.Fatal(err)
	}
	defer own.Close()
	passed, err := own.EventsOfType(EventShadowPassed, 1)
	if err != nil || len(passed) != 1 {
		t.Fatalf("the shadow store holds %d passes (%v), want 1", len(passed), err)
	}
	turns, err := turnlog.Read(own.DataDir(), turnlog.ChannelPath(ShadowLog))
	if err != nil || len(turns) == 0 {
		t.Errorf("the shadow's turns are not in its own log: %d, %v", len(turns), err)
	}
}

func TestTheSwitchRunsTheShadowAfterTheLiveDay(t *testing.T) {
	for _, on := range []bool{false, true} {
		c := shadowing(t, map[string]string{ShadowTopFile: "Alex is in Kyoto."})
		if on {
			t.Setenv(EnvShadowMemory, "1")
		} else {
			t.Setenv(EnvShadowMemory, "")
		}
		written, err := c.ConsolidateDay(context.Background(), today(c))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(written.Notes, "Yanagiya") {
			t.Errorf("switch %v: the live day reads %q, want the live writer's", on, written.Notes)
		}
		_, err = os.Stat(filepath.Join(c.ShadowTree(), ShadowTopFile))
		if on && err != nil {
			t.Errorf("with the switch on, the shadow tree has no top page: %v", err)
		}
		for _, dir := range []string{ShadowTreeDir, ShadowDir} {
			if _, err := os.Stat(filepath.Join(c.Store.DataDir(), dir)); !on && err == nil {
				t.Errorf("with the switch off, %s was made", dir)
			}
		}
	}
}

func TestAShadowTopPageOverTheCapLeavesTheOldOne(t *testing.T) {
	c := shadowing(t, map[string]string{
		ShadowTopFile:  strings.Repeat("word ", 1500),
		"days/note.md": "A note.",
	})
	pass, err := c.ShadowDay(context.Background(), today(c))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(c.ShadowTree(), ShadowTopFile)); err == nil {
		t.Errorf("a top page of 1,500 words was written")
	}
	if len(pass.Skipped) != 1 || !strings.Contains(pass.Skipped[0].Why, "1500 words") {
		t.Errorf("skipped %v, want the top page with its count", pass.Skipped)
	}
	if len(pass.Written) != 1 || pass.Written[0] != "days/note.md" {
		t.Errorf("written %v, want the note", pass.Written)
	}
}
