package treecompare

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/trial"
)

func plant(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, text := range files {
		where := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(where), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(where, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestBothLayoutsAreCountedByLayerAndRange(t *testing.T) {
	live, err := Read("live", plant(t, map[string]string{
		"one-pager.md":                 "---\nid: doc-1\ntitle: Facts\n---\n\none two three",
		"README.md":                    "the map",
		"timeline/daily/2026-10-31.md": "a day",
		"timeline/daily/2026-10-20.md": "an older day",
		"timeline/weekly/2026-W44.md":  "a week",
		"workstreams/kyoto-ryokan.md":  "---\nid: doc-2\ntitle: Kyoto ryokan\naliases: [ryokan-in-kyoto]\n---\n\nprivate bath",
	}), "2026-10-26", "2026-11-01")
	if err != nil {
		t.Fatal(err)
	}
	if live.TopWords != 3 {
		t.Errorf("the one-pager counts %d words below its frontmatter, want 3", live.TopWords)
	}
	if got := live.Layers[LayerNotes].Files; got != 3 {
		t.Errorf("%d notes, want 3", got)
	}
	if live.InRange.Files != 2 {
		t.Errorf("%d notes in range, want the day and week W44", live.InRange.Files)
	}
	if live.Layers[LayerOther].Files != 1 || live.Layers[LayerPages].Files != 1 {
		t.Errorf("layers %v, want README in other and one page", live.Layers)
	}
	if got := live.Resolve("ryokan-in-kyoto"); got != "workstreams/kyoto-ryokan.md" {
		t.Errorf("the alias reads %q", got)
	}

	shadow, err := Read("shadow", plant(t, map[string]string{
		"top.md":                "Alex. See [[kyoto-ryokan]].",
		"days/2026-10-31.md":    "a day, about [[kyoto-ryokan]]",
		"weeks/2026-11-01.md":   "a week",
		"trips/kyoto-ryokan.md": "The owner wants the private bath, said on 2026-10-28.",
	}), "2026-10-26", "2026-11-01")
	if err != nil {
		t.Fatal(err)
	}
	if shadow.InRange.Files != 2 || shadow.TopWords != 3 {
		t.Errorf("shadow: %d notes in range and %d top words, want 2 and 3",
			shadow.InRange.Files, shadow.TopWords)
	}
	checks := []trial.MemoryCheck{
		{Name: "page", File: "workstreams/*ryokan*.md"},
		{Name: "holds", Holds: "private bath", In: "workstreams/*ryokan*.md"},
		{Name: "linked", LinkedFrom: "timeline/daily/2026-10-31.md", To: "workstreams/*ryokan*.md"},
		{Name: "removed", Removed: "aisle seat"},
	}
	for _, check := range checks {
		if got := shadow.Check(check); !got.Passed {
			t.Errorf("shadow %s: %s", check.Name, got.Got)
		}
	}
	if got := live.Check(checks[2]); got.Passed {
		t.Errorf("the live day has no link, and the check passed: %s", got.Got)
	}

	shadow.RunChecks([]trial.Trial{{Name: "t", Memory: &trial.MemoryTrial{Checks: checks}}})
	live.RunChecks([]trial.Trial{{Name: "t", Memory: &trial.MemoryTrial{Checks: checks}}})
	var b bytes.Buffer
	Report(&b, "2026-10-26", "2026-11-01", live, shadow)
	if !strings.Contains(b.String(), "t: linked") || !strings.Contains(b.String(), "top page words") {
		t.Errorf("the report reads %q", b.String())
	}
}
