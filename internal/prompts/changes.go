package prompts

import (
	"fmt"
	"regexp"
	"strings"
)

// PageChanges is what a snapshot adds to and drops from the last snapshot the
// model was shown whole.
type PageChanges struct {
	On bool

	Added, Gone, Same int

	GoneSaid []string
}

// PageChangesMost is the share of a page's lines past which the page is shown
// whole instead of as its changes.
const PageChangesMost = 0.4

const pageGoneSaid = 8

// pageBare is a line with a role and nothing else: no name, no text, no value.
var pageBare = regexp.MustCompile(`^[a-z/]+( \[[^\]]*\])*:?$`)

// ChangedSnapshot lists the lines of snapshot that differ from base or from
// previous, each under the nearest heading above it. A line that changed and
// then changed back matches base but not previous, so it is listed. It returns
// false when snapshot and base are not mostly the same page or the list is long.
func ChangedSnapshot(snapshot, base, previous string) (string, PageChanges) {
	lines := strings.Split(snapshot, "\n")
	opened, closed := pageTreeFence(lines)
	baseTree, baseOK := pageTree(base)
	if opened < 0 || !baseOK {
		return "", PageChanges{}
	}
	tree := lines[opened+1 : closed]
	if !pageMostlyEachOther(pageLineSet(tree), pageLineSet(baseTree)) {
		return "", PageChanges{}
	}
	againstBase, goneBase, order := pageUnmatched(tree, baseTree)
	againstPrevious, gonePrevious := againstBase, goneBase
	if previousTree, ok := pageTree(previous); ok && previous != base {
		var more []string
		againstPrevious, gonePrevious, more = pageUnmatched(tree, previousTree)
		order = append(order, more...)
	}

	var changes PageChanges
	added := make([]bool, len(tree))
	items := 0
	for i, line := range tree {
		found := pageItem.FindStringSubmatch(line)
		if found == nil {
			continue
		}
		items++
		if !againstBase[i] && !againstPrevious[i] {
			changes.Same++
			continue
		}
		if pageBare.MatchString(pageNormal(found[2])) {
			continue
		}
		added[i] = true
		changes.Added++
	}
	if float64(changes.Added) > PageChangesMost*float64(items) {
		return "", PageChanges{}
	}
	listed := map[string]bool{}
	for _, key := range order {
		gone := max(goneBase[key], gonePrevious[key])
		if gone == 0 || listed[key] || pageBare.MatchString(key) {
			continue
		}
		listed[key] = true
		changes.Gone += gone
		if len(changes.GoneSaid) < pageGoneSaid {
			changes.GoneSaid = append(changes.GoneSaid, strings.ReplaceAll(key, " :", ":"))
		}
	}

	var out strings.Builder
	for _, line := range lines[:opened] {
		if strings.TrimSpace(line) == "### Snapshot" {
			continue
		}
		out.WriteString(line + "\n")
	}
	out.WriteString("### Changed since the last snapshot shown in full\n" + pageTreeOpen + "\n")
	var shown []string
	heading, said := -1, -1
	for i, line := range tree {
		if found := pageItem.FindStringSubmatch(line); found != nil &&
			strings.HasPrefix(pageNormal(found[2]), "heading ") {
			heading = i
		}
		if !added[i] {
			continue
		}
		if heading >= 0 && heading != i && heading > said {
			shown = append(shown, tree[heading])
		}
		shown = append(shown, line)
		said = i
	}
	left := -1
	for _, line := range shown {
		if indent := len(line) - len(strings.TrimLeft(line, " ")); left < 0 || indent < left {
			left = indent
		}
	}
	for _, line := range shown {
		out.WriteString(line[max(left, 0):] + "\n")
	}
	if changes.Added == 0 {
		out.WriteString("- (nothing new)\n")
	}
	out.WriteString(pageTreeClose)
	changes.On = true
	return out.String(), changes
}

func pageTree(snapshot string) ([]string, bool) {
	lines := strings.Split(snapshot, "\n")
	opened, closed := pageTreeFence(lines)
	if opened < 0 {
		return nil, false
	}
	return lines[opened+1 : closed], true
}

// pageUnmatched marks the items of tree that other does not hold, counting
// repeats, and returns how many of each of other's lines tree lacks, in order.
func pageUnmatched(tree, other []string) ([]bool, map[string]int, []string) {
	theirs, order := map[string]int{}, []string{}
	for _, line := range other {
		if found := pageItem.FindStringSubmatch(line); found != nil {
			key := pageNormal(found[2])
			if theirs[key] == 0 {
				order = append(order, key)
			}
			theirs[key]++
		}
	}
	unmatched := make([]bool, len(tree))
	for i, line := range tree {
		found := pageItem.FindStringSubmatch(line)
		if found == nil {
			continue
		}
		key := pageNormal(found[2])
		if theirs[key] > 0 {
			theirs[key]--
			continue
		}
		unmatched[i] = true
	}
	return unmatched, theirs, order
}

func changesFooter(c PageChanges) string {
	gone := "No line is gone."
	if c.Gone > 0 {
		quoted := make([]string, len(c.GoneSaid))
		for i, said := range c.GoneSaid {
			quoted[i] = fmt.Sprintf("%q", clipText(said, 80))
		}
		gone = fmt.Sprintf("%s gone, among them %s.", pageLines(c.Gone), strings.Join(quoted, ", "))
		if c.Gone <= len(quoted) {
			gone = fmt.Sprintf("Gone: %s.", strings.Join(quoted, ", "))
		}
	}
	return fmt.Sprintf("%s new or changed, with the heading above each. %s The other %s "+
		"read as in the last snapshot shown in full, and their refs still work.\n",
		pageLines(c.Added), gone, pageLines(c.Same))
}

func pageLines(n int) string {
	if n == 1 {
		return "1 line"
	}
	return thousands(n) + " lines"
}

func clipText(s string, n int) string {
	runes := []rune(s)
	if len(runes) <= n {
		return s
	}
	return string(runes[:n-1]) + "…"
}

func PageRefLine(line string) (string, string, bool) {
	found := pageItem.FindStringSubmatch(line)
	if found == nil {
		return "", "", false
	}
	ref := pageRef.FindStringSubmatch(found[2])
	if ref == nil {
		return "", "", false
	}
	return ref[1], pageNormal(found[2]), true
}
