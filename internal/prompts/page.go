package prompts

import (
	"fmt"
	"regexp"
	"strings"
)

type Compacting struct {
	Previous string

	At string
}

type PageFold struct {
	On bool

	Shown, Of int

	Containers, Text int
}

func (f PageFold) Folded() int { return f.Containers + f.Text }

const PageValueChars = 140

const PageOutcomeChars = 200

const PageSamePage = 0.5

const (
	PageNearSiblings = 3
	PageNearLevels   = 2
)

var pageActed = map[string]bool{
	"button": true, "link": true, "textbox": true, "searchbox": true,
	"combobox": true, "listbox": true, "option": true, "checkbox": true,
	"radio": true, "switch": true, "slider": true, "spinbutton": true,
	"menuitem": true, "menuitemcheckbox": true, "menuitemradio": true,
	"menu": true, "menubar": true, "tab": true, "treeitem": true,
	"textarea": true, "summary": true, "iframe": true,
}

var pageTells = map[string]bool{
	"heading": true, "dialog": true, "alertdialog": true, "alert": true,
	"status": true, "tooltip": true,
}

var pageLandmarks = map[string]bool{
	"banner": true, "navigation": true, "main": true, "region": true,
	"complementary": true, "contentinfo": true, "form": true, "search": true,
	"article": true, "tablist": true,
}

var pageGrid = map[string]bool{
	"table": true, "grid": true, "row": true, "cell": true, "gridcell": true,
	"columnheader": true, "rowheader": true, "rowgroup": true,
}

func pageFigure(n *pageNode) bool {
	said := n.text
	if said == "" {
		said = n.name
	}
	return said != "" && len(said) <= PageValueChars && pageDigit.MatchString(said)
}

const pageURLRole = "/url"

const (
	pageTreeOpen  = "```yaml"
	pageTreeClose = "```"
)

var pageItem = regexp.MustCompile(`^(\s*)- (.*)$`)

var pageRole = regexp.MustCompile(`^'?(/?[A-Za-z]+)`)

var pageName = regexp.MustCompile(`^'?/?[A-Za-z]+ "([^"]*)"`)

var pageRef = regexp.MustCompile(`\[ref=([^\]\s]+)\]`)

var pageCursor = regexp.MustCompile(`\s\[cursor=[^\]]*\]`)

var pageDigit = regexp.MustCompile(`[0-9]`)

type pageNode struct {
	indent int
	body   string

	more []string

	role, name, ref, text string
	kids                  []*pageNode

	want, keep bool
}

func (n *pageNode) count(containers, text *int) {
	if len(n.kids) > 0 {
		*containers += 1 + len(n.more)
	} else {
		*text += 1 + len(n.more)
	}
	for _, kid := range n.kids {
		kid.count(containers, text)
	}
}

func CompactSnapshot(snapshot string, in Compacting) (string, PageFold) {
	lines := strings.Split(snapshot, "\n")
	opened, closed := pageTreeFence(lines)
	if opened < 0 {
		return snapshot, PageFold{}
	}
	tree := lines[opened+1 : closed]
	root := readPageTree(tree)
	if len(root.kids) == 0 {
		return snapshot, PageFold{}
	}
	seen := &pageSight{at: strings.TrimPrefix(strings.TrimSpace(in.At), "ref=")}
	seen.before, seen.outcomes = pageLinesBefore(tree, in.Previous,
		pageURLOf(snapshot))
	markPage(root, seen)
	keepNear(root, seen)
	fold := PageFold{On: true, Of: len(tree)}
	var out strings.Builder
	writePage(&out, root, 0, "", &fold)
	written := strings.Split(strings.TrimRight(out.String(), "\n"), "\n")
	kept := append([]string{}, lines[:opened+1]...)
	kept = append(kept, written...)
	kept = append(kept, lines[closed:]...)
	return strings.Join(kept, "\n"), fold
}

func pageTreeFence(lines []string) (int, int) {
	opened := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case opened < 0 && trimmed == pageTreeOpen:
			opened = i
		case opened >= 0 && trimmed == pageTreeClose:
			return opened, i
		}
	}
	return -1, -1
}

func readPageTree(tree []string) *pageNode {
	root := &pageNode{indent: -2}
	stack := []*pageNode{root}
	for _, line := range tree {
		found := pageItem.FindStringSubmatch(line)
		if found == nil {

			top := stack[len(stack)-1]
			if top == root {
				continue
			}
			top.more = append(top.more, line)
			continue
		}
		fresh := readPageNode(len(found[1]), found[2])
		for len(stack) > 1 && stack[len(stack)-1].indent >= fresh.indent {
			stack = stack[:len(stack)-1]
		}
		top := stack[len(stack)-1]
		top.kids = append(top.kids, fresh)
		stack = append(stack, fresh)
	}
	return root
}

func readPageNode(indent int, body string) *pageNode {
	n := &pageNode{indent: indent, body: body, text: pageValueOf(body)}
	if found := pageRole.FindStringSubmatch(body); found != nil {
		n.role = found[1]
	}
	if found := pageName.FindStringSubmatch(body); found != nil {
		n.name = found[1]
	}
	if found := pageRef.FindStringSubmatch(body); found != nil {
		n.ref = found[1]
	}
	return n
}

func pageValueOf(body string) string {
	quote, depth := byte(0), 0
	for i := 0; i < len(body); i++ {
		c := body[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '[':
			depth++
		case c == ']':
			if depth > 0 {
				depth--
			}
		case c == ':' && depth == 0:
			return strings.TrimSpace(body[i+1:])
		}
	}
	return ""
}

type pageSight struct {
	before map[string]bool

	outcomes bool

	at string
}

func markPage(n *pageNode, seen *pageSight) bool {
	n.want = pageWanted(n, seen)
	keep := n.want
	for _, kid := range n.kids {

		if n.want && kid.role == pageURLRole {
			kid.want = true
		}
		if markPage(kid, seen) {
			keep = true
		}
	}
	n.keep = keep
	return keep
}

func pageWanted(n *pageNode, seen *pageSight) bool {
	switch {
	case n.want:

		return true
	case pageActed[n.role], pageTells[n.role]:
		return true
	case pageLandmarks[n.role] && n.name != "":
		return true
	case pageGrid[n.role]:

		return true
	case pageFigure(n):

		return true
	case seen.before != nil && n.body != "" && !seen.before[pageNormal(n.body)]:

		return !seen.outcomes || pageOutcome(n)
	}
	return false
}

func pageOutcome(n *pageNode) bool {
	if len(n.kids) > 0 {
		return false
	}
	said := n.text
	if said == "" {
		said = n.name
	}
	return said != "" && len(said) <= PageOutcomeChars
}

func pageNormal(body string) string {
	body = pageRef.ReplaceAllString(body, "")
	body = pageCursor.ReplaceAllString(body, "")
	return strings.Join(strings.Fields(body), " ")
}

func pageLinesBefore(tree []string, before, url string) (map[string]bool, bool) {
	if strings.TrimSpace(before) == "" {
		return nil, false
	}
	lines := strings.Split(before, "\n")
	opened, closed := pageTreeFence(lines)
	if opened < 0 {
		return nil, false
	}
	theirs := pageLineSet(lines[opened+1 : closed])
	if url != "" && url == pageURLOf(before) {
		return theirs, false
	}

	if !pageMostlyEachOther(pageLineSet(tree), theirs) {
		return nil, false
	}
	return theirs, true
}

func pageLineSet(tree []string) map[string]bool {
	seen := map[string]bool{}
	for _, line := range tree {
		if found := pageItem.FindStringSubmatch(line); found != nil {
			seen[pageNormal(found[2])] = true
		}
	}
	return seen
}

func pageMostlyEachOther(mine, theirs map[string]bool) bool {
	if len(mine) == 0 || len(theirs) == 0 {
		return false
	}
	shared := 0
	for line := range mine {
		if theirs[line] {
			shared++
		}
	}
	return float64(shared) > PageSamePage*float64(len(mine)) &&
		float64(shared) > PageSamePage*float64(len(theirs))
}

func pageURLOf(snapshot string) string { return lineAfter(snapshot, "- Page URL:") }

func keepNear(root *pageNode, seen *pageSight) {
	chain := pageAnchor(root, seen, nil)
	if len(chain) == 0 {
		return
	}
	claimPage(chain[len(chain)-1])
	for level := 1; level <= PageNearLevels && level < len(chain); level++ {
		parent := chain[len(chain)-1-level]
		parent.want, parent.keep = true, true
		at := -1
		for i, kid := range parent.kids {
			if kid == chain[len(chain)-level] {
				at = i
			}
		}
		for i, kid := range parent.kids {
			if at >= 0 && (i < at-PageNearSiblings || i > at+PageNearSiblings) {
				continue
			}
			kid.want, kid.keep = true, true
		}
	}
}

func pageAnchor(n *pageNode, seen *pageSight, path []*pageNode) []*pageNode {
	for _, kid := range n.kids {
		down := append(append([]*pageNode{}, path...), n)
		switch {
		case seen.at != "" && kid.ref == seen.at:
			return append(down, kid)
		case seen.at == "" && pageActed[kid.role] && strings.Contains(kid.body, "[active]"):
			return append(down, kid)
		}
		if found := pageAnchor(kid, seen, down); len(found) > 0 {
			return found
		}
	}
	return nil
}

func claimPage(n *pageNode) {
	n.want, n.keep = true, true
	for _, kid := range n.kids {
		claimPage(kid)
	}
}

func pageScaffold(n *pageNode) bool { return n.keep && !n.want && n.name == "" }

func writePage(out *strings.Builder, n *pageNode, depth int, ancestor string, fold *PageFold) {
	run := []*pageNode{}
	flush := func() {
		if len(run) == 0 {
			return
		}
		containers, text := 0, 0
		for _, folded := range run {
			folded.count(&containers, &text)
		}

		at := ancestor
		if len(run) == 1 && run[0].ref != "" {
			at = run[0].ref
		}
		marker := pagePad(depth) + "- " + pageFoldLine(containers, text, at) + "\n"
		if pageRunLength(run, depth) <= len(marker) {

			for _, folded := range run {
				writeWhole(out, folded, depth, fold)
			}
			run = run[:0]
			return
		}
		out.WriteString(marker)
		fold.Containers += containers
		fold.Text += text
		run = run[:0]
	}
	for _, kid := range n.kids {
		if !kid.keep {
			run = append(run, kid)
			continue
		}
		flush()
		at := kid.ref
		if at == "" {
			at = ancestor
		}
		if pageScaffold(kid) {

			fold.Containers += 1 + len(kid.more)
			writePage(out, kid, depth, at, fold)
			continue
		}
		writePageLine(out, kid, depth, fold)
		writePage(out, kid, depth+1, at, fold)
	}
	flush()
}

func writePageLine(out *strings.Builder, n *pageNode, depth int, fold *PageFold) {
	out.WriteString(pagePad(depth) + "- " + pageCursor.ReplaceAllString(n.body, "") + "\n")
	fold.Shown++
	for _, more := range n.more {
		out.WriteString(pagePad(depth+1) + strings.TrimSpace(more) + "\n")
		fold.Shown++
	}
}

func writeWhole(out *strings.Builder, n *pageNode, depth int, fold *PageFold) {
	writePageLine(out, n, depth, fold)
	for _, kid := range n.kids {
		writeWhole(out, kid, depth+1, fold)
	}
}

func pageRunLength(run []*pageNode, depth int) int {
	total := 0
	for _, n := range run {
		total += pageNodeLength(n, depth)
	}
	return total
}

func pageNodeLength(n *pageNode, depth int) int {
	total := 2*depth + len("- ") + len(n.body) + 1
	for _, more := range n.more {
		total += 2*(depth+1) + len(strings.TrimSpace(more)) + 1
	}
	for _, kid := range n.kids {
		total += pageNodeLength(kid, depth+1)
	}
	return total
}

func pageFoldLine(containers, text int, ancestor string) string {
	said := ""
	switch {
	case containers > 0 && text > 0:
		said = fmt.Sprintf("… %s and %s folded", pageBoxes(containers), pageTexts(text))
	case containers > 0:
		said = fmt.Sprintf("… %s folded", pageBoxes(containers))
	default:
		said = fmt.Sprintf("… %s folded", pageTexts(text))
	}
	if ancestor == "" {
		return said
	}
	return said + fmt.Sprintf(" under ref=%s", ancestor)
}

func pageBoxes(n int) string {
	if n == 1 {
		return "1 container"
	}
	return thousands(n) + " containers"
}

func pageTexts(n int) string {
	if n == 1 {
		return "1 text line"
	}
	return thousands(n) + " text lines"
}

func pagePad(depth int) string { return strings.Repeat("  ", depth) }
