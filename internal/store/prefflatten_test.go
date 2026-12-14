package store

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const standingShape = "---\nid: errata-communication-style\ntype: preference\n" +
	"aliases: [communication, tone]\n---\n\n" +
	"Stated explicitly by [[user]] on 2026-09-19.\n\n" +
	"**Think first.** A heads-up comes before a long quiet stretch.\n\n" +
	"## What to do\n\n" +
	"- memory-01M33MGAPQWAGFA0FZDNG6BPS5 (rule, 38163): Send a short heads-up before the silence.\n" +
	"- m26 (rule, 34502): Think before sending.\n" +
	"- memory-01M2XTE77K89YQYWNERZ7FPQEC (observation): They enjoy short volleys.\n"

const proseShape = "---\nid: errata-communication-style\ntype: preference\n" +
	"aliases: [communication, tone]\n---\n\n" +
	"Stated explicitly by [[user]] on 2026-09-19.\n\n" +
	"**Think first.** A heads-up comes before a long quiet stretch.\n\n" +
	FlattenedHeading + "\n" +
	"- Send a short heads-up before the silence.\n" +
	"- Think before sending.\n\n" +
	FlattenedNoticed + "\n" +
	"- They enjoy short volleys.\n"

func TestStandingLinesBecomePlainBulletsBelowTheProseWithWhatWasNoticedApart(t *testing.T) {
	flat, changed := FlattenPreferenceFile(standingShape)
	if !changed || flat != proseShape {
		t.Fatalf("flattened (%v) to:\n%s\nwant:\n%s", changed, flat, proseShape)
	}
	again, changed := FlattenPreferenceFile(flat)
	if changed || again != flat {
		t.Errorf("a flattened file flattened again (%v):\n%s", changed, again)
	}
	file := ParsePreferenceFile(flat)
	if file.ID != "errata-communication-style" || strings.Contains(file.Text, "memory-") ||
		strings.Contains(file.Text, "38163") || !strings.HasSuffix(file.Text,
		"- They enjoy short volleys.") {
		t.Errorf("read back as %+v", file)
	}
}

func TestProseWithNoStandingLinesIsLeftAsItIs(t *testing.T) {
	prose := "---\nid: food\ntype: preference\naliases: []\n---\n\n" +
		"Stated by [[user]].\n\n## What to do\n\n- Ask first.\n"
	if flat, changed := FlattenPreferenceFile(prose); changed || flat != prose {
		t.Errorf("prose with no standing line was rewritten (%v):\n%s", changed, flat)
	}
}

func TestTheFirstOpenFlattensEveryFileOnceUnderOneEventAndOneCommit(t *testing.T) {
	dir := t.TempDir()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	root := s.PreferenceRoot()
	onDisk := map[string]string{
		"errata/communication-style.md": standingShape,
		"food.md": "---\nid: food\ntype: preference\naliases: [food]\n---\n\n" +
			"Inferred from one order.\n\n## What to do\n\n- m9 (observation): Offer the smaller portion.\n",
		"travel.md": "---\nid: travel\ntype: preference\naliases: [travel]\n---\n\n" +
			"Stated by [[user]]: an aisle seat.\n",
	}
	for path, raw := range onDisk {
		where := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(where), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(where, []byte(raw), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.Close()

	s = reopen(t, dir)
	read := func(path string) string {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	if got := read("errata/communication-style.md"); got != proseShape {
		t.Errorf("communication-style on disk:\n%s", got)
	}
	if got := read("food.md"); !strings.HasSuffix(got,
		"Inferred from one order.\n\n"+FlattenedNoticed+"\n- Offer the smaller portion.\n") {
		t.Errorf("food on disk:\n%s", got)
	}
	if got := read("travel.md"); got != onDisk["travel.md"] {
		t.Errorf("a file with no standing line was rewritten:\n%s", got)
	}

	flattened := eventsOf(t, s, EventPreferencesFlattened)
	if len(flattened) != 1 {
		t.Fatalf("%s events = %d, want one", EventPreferencesFlattened, len(flattened))
	}
	var payload struct {
		Files []struct {
			ID, Path, Before, After string
		} `json:"files"`
	}
	if err := json.Unmarshal(flattened[0].Payload, &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Files) != 2 {
		t.Fatalf("the event names %d files, want the two with standing lines", len(payload.Files))
	}
	for _, file := range payload.Files {
		if file.Path == PreferencesDir+"/errata/communication-style.md" &&
			(file.Before != standingShape || file.After != proseShape) {
			t.Errorf("the event holds before %q and after %q", file.Before, file.After)
		}
	}

	hits, err := s.SearchRecord([]string{"portion"})
	if err != nil || len(hits) == 0 || hits[0].ID != "food" {
		t.Errorf("a word of a flattened bullet found %+v (%v)", hits, err)
	}
	if _, err := exec.LookPath("git"); err == nil && s.treeOn() {
		log, err := git(filepath.Join(dir, MemoryDir), "log", "--format=%s", "-1")
		if err != nil || strings.TrimSpace(log) != FlattenedMessage {
			t.Errorf("the last memory commit = %q (%v), want %q", log, err, FlattenedMessage)
		}
	}
	s.Close()

	again := reopen(t, dir)
	if n := len(eventsOf(t, again, EventPreferencesFlattened)); n != 1 {
		t.Errorf("a second open wrote %d flatten events, want the one", n)
	}
}
