// Package treecompare reads two memory trees, the live one and the shadow one,
// and reports their size by layer, the words of the page each injects into
// every turn, and whether each passes the checks in trials/memory.json. It
// reads the files alone, so a tree with no store behind it is read the same way.
package treecompare

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
	"errata-agent/internal/trial"
)

const (
	LayerTop   = "top"
	LayerNotes = "notes"
	LayerPages = "pages"
	LayerOther = "other"
)

var Layers = []string{LayerTop, LayerNotes, LayerPages, LayerOther}

// TopFiles are the pages each tree injects into every turn.
var TopFiles = []string{"one-pager.md", "top.md"}

type Count struct {
	Files int `json:"files"`
	Bytes int `json:"bytes"`
}

type Tree struct {
	Name   string           `json:"name"`
	Root   string           `json:"root"`
	Layers map[string]Count `json:"layers"`
	// InRange counts the notes dated inside the range; the other layers are
	// counted whole, as the tree stands.
	InRange  Count              `json:"notesInRange"`
	TopWords int                `json:"topWords"`
	Checks   []trial.RoadResult `json:"checks"`
	files    map[string]string
	names    map[string][]string
}

// Read loads every file of the tree at root, outside .git.
func Read(name, root, from, to string) (Tree, error) {
	t := Tree{Name: name, Root: root, Layers: map[string]Count{}, files: map[string]string{},
		names: map[string][]string{}}
	info, err := os.Stat(root)
	if err != nil {
		return t, err
	}
	if !info.IsDir() {
		return t, fmt.Errorf("%s is not a directory", root)
	}
	err = filepath.WalkDir(root, func(where string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		rel, err := filepath.Rel(root, where)
		if err != nil {
			return err
		}
		rel = filepath.ToSlash(rel)
		raw, err := os.ReadFile(where)
		if err != nil {
			return err
		}
		t.files[rel] = string(raw)
		layer := LayerOf(rel)
		count := t.Layers[layer]
		count.Files++
		count.Bytes += len(raw)
		t.Layers[layer] = count
		if layer == LayerNotes && inRange(rel, from, to) {
			t.InRange.Files++
			t.InRange.Bytes += len(raw)
		}
		if layer == LayerTop {
			t.TopWords = prompts.OnePagerWords(body(string(raw)))
		}
		if strings.HasSuffix(rel, ".md") {
			for _, n := range namesOf(rel, string(raw)) {
				t.names[n] = append(t.names[n], rel)
			}
		}
		return nil
	})
	return t, err
}

func LayerOf(rel string) string {
	switch {
	case slicesHas(TopFiles, rel):
		return LayerTop
	case strings.HasPrefix(rel, "timeline/") || strings.HasPrefix(rel, "days/") ||
		strings.HasPrefix(rel, "weeks/"):
		return LayerNotes
	case rel == store.ReadmeFile || !strings.HasSuffix(rel, ".md"):
		return LayerOther
	}
	return LayerPages
}

func slicesHas(list []string, s string) bool {
	for _, item := range list {
		if item == s {
			return true
		}
	}
	return false
}

var isoWeek = regexp.MustCompile(`^(\d{4})-W(\d{2})$`)

// noteDate is the date a note is for: a day's date, or the Sunday a week ends on.
func noteDate(rel string) string {
	stem := strings.TrimSuffix(path.Base(rel), ".md")
	if _, err := time.Parse("2006-01-02", stem); err == nil {
		return stem
	}
	if m := isoWeek.FindStringSubmatch(stem); m != nil {
		year, _ := strconv.Atoi(m[1])
		week, _ := strconv.Atoi(m[2])
		jan4 := time.Date(year, 1, 4, 0, 0, 0, 0, time.UTC)
		monday := jan4.AddDate(0, 0, -((int(jan4.Weekday())+6)%7)+(week-1)*7)
		return monday.AddDate(0, 0, 6).Format("2006-01-02")
	}
	return ""
}

func inRange(rel, from, to string) bool {
	date := noteDate(rel)
	return date != "" && (from == "" || date >= from) && (to == "" || date <= to)
}

func body(raw string) string {
	if rest, found := strings.CutPrefix(raw, "---\n"); found {
		if _, tail, closed := strings.Cut(rest, "\n---\n"); closed {
			return tail
		}
	}
	return raw
}

// namesOf are the names a link can use for a file: its file name, and its
// frontmatter id, title and aliases when it has them.
func namesOf(rel, raw string) []string {
	out := []string{key(strings.TrimSuffix(path.Base(rel), ".md"))}
	if d, ok := store.ParseDocument(raw); ok {
		out = append(out, key(d.ID), key(d.Title))
		for _, alias := range d.Aliases {
			out = append(out, key(alias))
		}
	}
	kept := []string{}
	for _, n := range out {
		if n != "" && !slicesHas(kept, n) {
			kept = append(kept, n)
		}
	}
	return kept
}

func key(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// Resolve answers the file a link reads, or "" when no file or more than one answers to it.
func (t Tree) Resolve(link string) string {
	held := t.names[key(link)]
	if len(held) != 1 {
		return ""
	}
	return held[0]
}

// Glob answers the files a check's path names. A path that matches nothing is
// matched again on its file name anywhere in the tree, because the two trees
// lay out their directories differently.
func (t Tree) Glob(pattern string) []string {
	found := []string{}
	for rel := range t.files {
		if ok, _ := path.Match(pattern, rel); ok {
			found = append(found, rel)
		}
	}
	if len(found) == 0 {
		base := path.Base(pattern)
		for rel := range t.files {
			if ok, _ := path.Match(base, path.Base(rel)); ok {
				found = append(found, rel)
			}
		}
	}
	sort.Strings(found)
	return found
}

func (t Tree) text(pattern string) (string, string) {
	for _, rel := range t.Glob(pattern) {
		return rel, t.files[rel]
	}
	return "", ""
}

func folded(text string) string {
	return strings.ToLower(strings.NewReplacer("‘", "'", "’", "'",
		"“", `"`, "”", `"`).Replace(text))
}

// lastCommit is the message of the tree's latest commit.
func (t Tree) lastCommit() string {
	cmd := exec.Command("git", "-C", t.Root, "log", "-1", "--format=%B")
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// Check reads one check of trials/memory.json against the tree.
func (t Tree) Check(c trial.MemoryCheck) trial.RoadResult {
	out := trial.RoadResult{Name: c.Name}
	switch {
	case c.File != "":
		out.Want = "the tree holds " + c.File
		found := t.Glob(c.File)
		out.Got, out.Passed = "no such file", len(found) > 0
		if out.Passed {
			out.Got = strings.Join(found, ", ")
		}
	case c.Gone != "":
		out.Want = "the tree has no " + c.Gone
		found := t.Glob(c.Gone)
		out.Got, out.Passed = "no such file", len(found) == 0
		if !out.Passed {
			out.Got = strings.Join(found, ", ")
		}
	case c.Holds != "" || c.Lacks != "":
		needle := c.Holds + c.Lacks
		rel, raw := t.text(c.In)
		has := strings.Contains(folded(raw), folded(needle))
		out.Want = c.In + " holds " + strconv.Quote(needle)
		if c.Lacks != "" {
			out.Want = c.In + " does not hold " + strconv.Quote(needle)
		}
		switch {
		case rel == "":
			out.Got, out.Passed = "no such file", c.Lacks != ""
		case has:
			out.Got, out.Passed = rel+" holds it", c.Holds != ""
		default:
			out.Got, out.Passed = rel+" does not hold it", c.Lacks != ""
		}
	case c.Link != "":
		out.Want = c.Link + " reads " + c.To
		want, _ := t.text(c.To)
		got := t.Resolve(c.Link)
		out.Got = fmt.Sprintf("%s reads %q", c.Link, got)
		out.Passed = want != "" && got == want
	case c.LinkedFrom != "":
		out.Want = "a link in " + c.LinkedFrom + " reads " + c.To
		want, _ := t.text(c.To)
		_, raw := t.text(c.LinkedFrom)
		out.Got = "no link in it reads " + orAbsent(want)
		for _, link := range store.Wikilinks(raw) {
			if want != "" && t.Resolve(link) == want {
				out.Got, out.Passed = "[["+link+"]] reads "+want, true
				break
			}
		}
	case len(c.Merged) > 0:
		out.Want = "one file answers to " + strings.Join(c.Merged, ", ") +
			", and the latest commit says why"
		held := map[string]bool{}
		for _, name := range c.Merged {
			held[t.Resolve(name)] = true
		}
		why := t.lastCommit()
		answered := len(held)
		if held[""] {
			answered--
		}
		out.Got = fmt.Sprintf("%d files answer to them (a name that reads none: %v); "+
			"the latest commit reads %q", answered, held[""], clip(why, 120))
		out.Passed = len(held) == 1 && !held[""] && why != ""
	case c.Removed != "":
		out.Want = "no file outside the notes holds " + strconv.Quote(c.Removed)
		holder := ""
		for _, rel := range sortedKeys(t.files) {
			layer := LayerOf(rel)
			if layer == LayerNotes || layer == LayerOther {
				continue
			}
			if strings.Contains(folded(t.files[rel]), folded(c.Removed)) {
				holder = rel
				break
			}
		}
		out.Got, out.Passed = fmt.Sprintf("held by %q", holder), holder == ""
		if c.Source != "" {
			out.Got += "; the cited seeded event is not checked, because a real tree " +
				"holds no seeded record"
		}
	}
	return out
}

func orAbsent(rel string) string {
	if rel == "" {
		return "the file, which is not there"
	}
	return rel
}

func clip(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return strings.TrimSpace(string(runes[:n])) + "…"
}

func sortedKeys(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// RunChecks reads every memory check of the trials against the tree.
func (t *Tree) RunChecks(trials []trial.Trial) {
	for _, condition := range trials {
		if condition.Memory == nil {
			continue
		}
		for _, check := range condition.Memory.Checks {
			result := t.Check(check)
			result.Name = condition.Name + ": " + result.Name
			t.Checks = append(t.Checks, result)
		}
	}
}

// Report writes the two trees side by side.
func Report(w io.Writer, from, to string, trees ...Tree) {
	span := from + " to " + to
	fmt.Fprintf(w, "memory trees, notes dated %s\n\n", span)
	fmt.Fprintf(w, "%-16s", "")
	for _, t := range trees {
		fmt.Fprintf(w, "%26s", t.Name)
	}
	fmt.Fprintln(w)
	row := func(label string, cell func(Tree) string) {
		fmt.Fprintf(w, "%-16s", label)
		for _, t := range trees {
			fmt.Fprintf(w, "%26s", cell(t))
		}
		fmt.Fprintln(w)
	}
	for _, layer := range Layers {
		layer := layer
		row(layer, func(t Tree) string {
			c := t.Layers[layer]
			return fmt.Sprintf("%d files, %d bytes", c.Files, c.Bytes)
		})
	}
	row("notes in range", func(t Tree) string {
		return fmt.Sprintf("%d files, %d bytes", t.InRange.Files, t.InRange.Bytes)
	})
	row("top page words", func(t Tree) string { return strconv.Itoa(t.TopWords) })
	if len(trees) == 0 || len(trees[0].Checks) == 0 {
		return
	}
	fmt.Fprintf(w, "\nchecks in %s, read against each tree as it stands\n", trial.MemoryFile)
	for i, check := range trees[0].Checks {
		fmt.Fprintf(w, "\n%s\n", check.Name)
		for _, t := range trees {
			if i >= len(t.Checks) {
				continue
			}
			mark := "fail"
			if t.Checks[i].Passed {
				mark = "pass"
			}
			fmt.Fprintf(w, "  %-8s %s: %s\n", t.Name, mark, t.Checks[i].Got)
		}
	}
}
