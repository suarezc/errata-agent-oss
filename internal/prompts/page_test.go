package prompts

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func word(n int) string {
	names := strings.Fields("zeroth first second third fourth fifth sixth seventh " +
		"eighth ninth tenth eleventh twelfth thirteenth fourteenth fifteenth " +
		"sixteenth seventeenth eighteenth nineteenth twentieth")
	if n < len(names) {
		return names[n]
	}
	return names[n%len(names)] + "-again"
}

func aPage(url string, tree ...string) string {
	return "### Page\n- Page URL: " + url + "\n- Page Title: A page\n### Snapshot\n" +
		"```yaml\n" + strings.Join(tree, "\n") + "\n```\n"
}

func theTree(t *testing.T, snapshot string) string {
	t.Helper()
	_, body, found := strings.Cut(snapshot, "```yaml\n")
	if !found {
		t.Fatalf("no tree in:\n%s", snapshot)
	}
	body, _, _ = strings.Cut(body, "\n```")
	return body
}

func TestEveryControlIsWrittenWithItsRef(t *testing.T) {
	page := aPage("https://shop.example/cart",
		`- generic [ref=e1]:`,
		`  - generic [ref=e2]:`,
		`    - button "Place order" [ref=e3] [cursor=pointer]`,
		`    - textbox "Coupon" [ref=e4]`,
		`    - checkbox "Email me" [checked] [ref=e5]`,
		`    - combobox "Country" [ref=e6]`,
		`    - link "Terms" [ref=e7]:`,
		`      - /url: /terms`,
	)
	compact, fold := CompactSnapshot(page, Compacting{})
	if !fold.On {
		t.Fatal("the page was not compacted")
	}
	for _, want := range []string{
		`- button "Place order" [ref=e3]`,
		`- textbox "Coupon" [ref=e4]`,
		`- checkbox "Email me" [checked] [ref=e5]`,
		`- combobox "Country" [ref=e6]`,
		`- link "Terms" [ref=e7]:`,
		`- /url: /terms`,
	} {
		if !strings.Contains(compact, want) {
			t.Errorf("lost %q from:\n%s", want, compact)
		}
	}

	if strings.Contains(compact, "generic") {
		t.Errorf("a box that says nothing was written:\n%s", compact)
	}
	if fold.Containers != 2 {
		t.Errorf("folded containers = %d, want the two boxes", fold.Containers)
	}
}

func TestThePointerComesOffAndTheStateStays(t *testing.T) {
	page := aPage("https://shop.example/cart",
		`- button "Place order" [disabled] [ref=e3] [cursor=pointer]`)
	compact, _ := CompactSnapshot(page, Compacting{})
	if strings.Contains(compact, "cursor=") {
		t.Errorf("the pointer survived:\n%s", compact)
	}
	if !strings.Contains(compact, `[disabled]`) {
		t.Errorf("the state did not:\n%s", compact)
	}
}

func TestAHeadingANamedLandmarkAndADialogAreKept(t *testing.T) {
	page := aPage("https://shop.example/cart",
		`- generic [ref=e1]:`,
		`  - heading "Your basket" [level=1] [ref=e2]`,
		`  - navigation "Breadcrumb" [ref=e3]:`,
		`    - text: Home / Basket`,
		`  - navigation [ref=e4]:`,
		`    - text: an unnamed box of links with no links in it`,
		`  - dialog "Are you sure?" [ref=e5]:`,
		`    - text: This cannot be undone.`,
	)
	compact, _ := CompactSnapshot(page, Compacting{})
	for _, want := range []string{
		`- heading "Your basket" [level=1] [ref=e2]`,
		`- navigation "Breadcrumb" [ref=e3]:`,
		`- dialog "Are you sure?" [ref=e5]:`,
	} {
		if !strings.Contains(compact, want) {
			t.Errorf("lost %q from:\n%s", want, compact)
		}
	}
	if strings.Contains(compact, "an unnamed box of links") {
		t.Errorf("an unnamed region was kept for being a region:\n%s", compact)
	}
}

func TestAPriceNowhereNearTheButtonIsKept(t *testing.T) {
	prose := []string{`- generic [ref=e1]:`}
	for i := 0; i < 60; i++ {
		prose = append(prose, fmt.Sprintf(
			`  - paragraph [ref=p%s]: Kyoto is a city of temples and long quiet streets, `+
				`and this paragraph is here to be folded away like the rest of them.`,
			word(i)))
	}
	prose = append(prose,
		`  - generic [ref=e9]: Total US$412.60`,
		`  - generic [ref=e10]: Deposit US$41.26 due today`,
		`  - text: Doors 7:30 PM`,
		`  - button "Book" [ref=e11]`,
	)
	compact, fold := CompactSnapshot(aPage("https://hostel.example/room", prose...),
		Compacting{})
	for _, want := range []string{
		"Total US$412.60", "Deposit US$41.26 due today", "Doors 7:30 PM",
		`- button "Book" [ref=e11]`,
	} {
		if !strings.Contains(compact, want) {
			t.Errorf("lost %q from:\n%s", want, compact)
		}
	}
	if fold.Text != 60 {
		t.Errorf("folded text lines = %d, want the 60 paragraphs", fold.Text)
	}
	if !strings.Contains(compact, "60 text lines folded") {
		t.Errorf("the fold did not say what it folded:\n%s", compact)
	}
}

func TestAFoldSaysWhatItHidAndWhereToReadIt(t *testing.T) {
	tree := []string{`- generic [ref=e1]:`, `  - button "Go" [ref=e2]`, `  - generic [ref=e3]:`}
	for i := 0; i < 20; i++ {
		tree = append(tree, fmt.Sprintf(
			`    - generic [ref=g%s]: a line of prose with nothing to act on in it`, word(i)))
	}
	compact, fold := CompactSnapshot(aPage("https://shop.example/x", tree...), Compacting{})

	want := "- … 1 container and 20 text lines folded under ref=e3"
	if !strings.Contains(compact, want) {
		t.Errorf("want %q in:\n%s", want, compact)
	}
	if fold.Containers != 2 || fold.Text != 20 {
		t.Errorf("folded = %d containers, %d text; want 2 and 20 (e1 is scaffolding)",
			fold.Containers, fold.Text)
	}
}

func TestAFoldNeverCostsMoreThanTheLinesItHid(t *testing.T) {
	page := aPage("https://shop.example/x",
		`- generic [ref=e1]:`,
		`  - button "Go" [ref=e2]`,
		`  - text: a`,
	)
	compact, fold := CompactSnapshot(page, Compacting{})
	if strings.Contains(compact, "folded") {
		t.Errorf("a one-character line was folded behind a sentence:\n%s", compact)
	}
	if fold.Text != 0 {
		t.Errorf("folded text = %d, want none", fold.Text)
	}
	if !strings.Contains(compact, "- text: a") {
		t.Errorf("the line went missing instead:\n%s", compact)
	}
}

func TestTheLinesShownAndTheLinesFoldedAreEveryLineOfThePage(t *testing.T) {
	for _, path := range corpus(t) {
		name, whole := aCorpusPage(t, path)
		_, fold := CompactSnapshot(whole, Compacting{})
		if got := fold.Shown + fold.Containers + fold.Text; got != fold.Of {
			t.Errorf("%s: %d shown + %d boxes + %d text = %d, and the tree is %d lines",
				name, fold.Shown, fold.Containers, fold.Text, got, fold.Of)
		}
		if fold.Folded() != fold.Containers+fold.Text {
			t.Errorf("%s: Folded() disagrees with its own parts", name)
		}
	}
}

func TestSomethingThatChangedIsKeptWhereItWouldOtherwiseFold(t *testing.T) {
	before := []string{`- generic [ref=e1]:`, `  - button "Go" [ref=e2]`}
	after := []string{`- generic [ref=f1]:`, `  - button "Go" [ref=f2]`}
	for i := 0; i < 30; i++ {
		line := `  - paragraph: an unremarkable sentence, the ` + word(i) + ` of them`
		before = append(before, line)
		after = append(after, line)
	}
	after = append(after, `  - paragraph: Your booking could not be held.`)
	first := aPage("https://shop.example/x", before...)
	second := aPage("https://shop.example/x", after...)

	cold, _ := CompactSnapshot(second, Compacting{})
	if strings.Contains(cold, "could not be held") {
		t.Fatalf("the fixture folds nothing without the diff:\n%s", cold)
	}
	warm, _ := CompactSnapshot(second, Compacting{Previous: first})
	if !strings.Contains(warm, "Your booking could not be held.") {
		t.Errorf("the one line that changed was folded away:\n%s", warm)
	}
}

func TestTheDiffIsOnlyAgainstThePageYouWereAlreadyOn(t *testing.T) {
	tree := []string{`- generic [ref=e1]:`, `  - button "Go" [ref=e2]`}
	for i := 0; i < 30; i++ {
		tree = append(tree, `  - paragraph: a sentence, the `+word(i)+` of them`)
	}
	here := aPage("https://shop.example/here", tree...)
	elsewhere := aPage("https://shop.example/elsewhere", `- generic [ref=z1]:`,
		`  - button "Other" [ref=z2]`)
	compact, fold := CompactSnapshot(here, Compacting{Previous: elsewhere})
	if fold.Text == 0 || strings.Contains(compact, "the eighth of them") {
		t.Errorf("a page nobody had seen was kept whole as 'changed':\n%s", compact)
	}
}

func TestThePageSaysWhatTheSubmitDidEvenAtANewAddress(t *testing.T) {
	_, before := aCorpusPage(t, "testdata/pages/code-sent-code-form.txt")
	_, after := aCorpusPage(t, "testdata/pages/code-sent-wrong-code.txt")
	const said = "That code is not right. Check your phone and try again."

	cold, _ := CompactSnapshot(after, Compacting{At: "ref=f2e13"})
	if strings.Contains(cold, said) {
		t.Fatalf("the fixture no longer folds the line this test is about:\n%s", cold)
	}
	warm, fold := CompactSnapshot(after, Compacting{Previous: before, At: "ref=f2e13"})
	if !strings.Contains(warm, said) {
		t.Errorf("the page's answer to the submit was folded away:\n%s", warm)
	}

	if fold.Shown != 10 {
		t.Errorf("shown = %d, want the nine lines of before and the answer", fold.Shown)
	}
	if strings.Contains(warm, "Signed in as tester@errata.example.") {
		t.Errorf("a line that was already there came back as 'changed':\n%s", warm)
	}
	if got := fold.Shown + fold.Folded(); got != fold.Of {
		t.Errorf("%d shown + %d folded is not the page's %d lines",
			fold.Shown, fold.Folded(), fold.Of)
	}
}

func TestAtANewAddressOnlyTheShortLinesCountAsChanged(t *testing.T) {
	long := "The house rules run to some length: " + strings.Repeat(
		"the kitchen closes at ten and the gate is locked from midnight, ", 5)
	shared := []string{`- generic [ref=e1]:`, `  - button "Send" [ref=e2]`}
	for i := 0; i < 30; i++ {
		shared = append(shared, `  - paragraph: an unremarkable sentence, the `+word(i)+` of them`)
	}
	after := append(append([]string{}, shared...),

		`  - generic [ref=e80]:`,
		`    - paragraph: We could not send that.`,

		`  - generic [ref=e90]:`,
		`    - paragraph: `+long,
	)
	first := aPage("https://shop.example/form", shared...)
	second := aPage("https://shop.example/form?sent=1", after...)

	compact, _ := CompactSnapshot(second, Compacting{Previous: first})
	if !strings.Contains(compact, "We could not send that.") {
		t.Errorf("the short new line was folded:\n%s", compact)
	}
	if strings.Contains(compact, "the gate is locked from midnight") {
		t.Errorf("a paragraph of prose came in as an outcome:\n%s", compact)
	}
	if strings.Contains(compact, "ref=e90") && !strings.Contains(compact, "folded") {
		t.Errorf("a box came in for being new:\n%s", compact)
	}
	if strings.Contains(compact, "the eighth of them") {
		t.Errorf("what did not change came back with it:\n%s", compact)
	}
}

func TestOnlyAPageMostlyItselfIsDiffedAcrossAddresses(t *testing.T) {
	paths := corpus(t)
	same := 0
	for _, mine := range paths {
		myName, whole := aCorpusPage(t, mine)
		alone, _ := CompactSnapshot(whole, Compacting{})
		for _, theirs := range paths {
			if theirs == mine {
				continue
			}
			theirName, last := aCorpusPage(t, theirs)
			if pageMostlyEachOther(pageSetOfPage(t, whole), pageSetOfPage(t, last)) {
				same++
				t.Logf("the same page twice: %s after %s", myName, theirName)
				continue
			}
			together, _ := CompactSnapshot(whole, Compacting{Previous: last})
			if together != alone {
				t.Errorf("%s after %s: arriving somewhere new changed what is shown",
					myName, theirName)
			}
		}
	}

	if same != 2 {
		t.Errorf("pairs judged the same page = %d, want the sign-in and its answer", same)
	}
}

func pageSetOfPage(t *testing.T, snapshot string) map[string]bool {
	t.Helper()
	lines := strings.Split(snapshot, "\n")
	opened, closed := pageTreeFence(lines)
	if opened < 0 {
		t.Fatalf("no tree in:\n%s", snapshot)
	}
	return pageLineSet(lines[opened+1 : closed])
}

func TestTheTextAroundWhereTheHandWasIsKept(t *testing.T) {
	tree := []string{`- generic [ref=e1]:`}
	for i := 0; i < 20; i++ {
		tree = append(tree, `  - paragraph: far away prose, the `+word(i)+` of it`)
	}
	tree = append(tree,
		`  - generic [ref=e50]:`,
		`    - text: Kyoto Guesthouse Kumo, mixed dorm`,
		`    - text: shared bathroom, lockers on every bunk, towels on request`,
		`    - text: a quiet street behind the covered market, near the river`,
		`    - button "Choose" [ref=e51]`,
		`    - text: breakfast is not included`,
		`    - text: cancel free until the day before you arrive`,
		`    - text: the reception closes at midnight and opens again in the morning`,
	)
	page := aPage("https://hostel.example/room", tree...)
	away, _ := CompactSnapshot(page, Compacting{})
	if strings.Contains(away, "breakfast is not included") {
		t.Fatalf("the fixture folds nothing without an anchor:\n%s", away)
	}
	near, _ := CompactSnapshot(page, Compacting{At: "ref=e51"})
	for _, want := range []string{"Kyoto Guesthouse Kumo, mixed dorm", "breakfast is not included"} {
		if !strings.Contains(near, want) {
			t.Errorf("lost %q from around the hand:\n%s", want, near)
		}
	}
	if strings.Contains(near, "far away prose, the third of it") {
		t.Errorf("'around where you are' reached the whole page:\n%s", near)
	}
}

func TestFocusIsOnlyFollowedOntoAControl(t *testing.T) {
	tree := []string{`- generic [active] [ref=e1]:`}
	for i := 0; i < 30; i++ {
		tree = append(tree, `  - paragraph: prose, the `+word(i)+` of it`)
	}
	tree = append(tree, `  - button "Go" [ref=e2]`)
	_, fold := CompactSnapshot(aPage("https://shop.example/x", tree...), Compacting{})
	if fold.Text == 0 {
		t.Error("an active document held the whole page open")
	}
}

func TestEveryRefTheWorkerCanSeeIsARefOfTheWholeTree(t *testing.T) {
	onLine := regexp.MustCompile(`\bref=([^\]\s)]+)`)
	for _, path := range corpus(t) {
		name, whole := aCorpusPage(t, path)
		theirs := map[string]bool{}
		for _, found := range onLine.FindAllStringSubmatch(whole, -1) {
			theirs[found[1]] = true
		}
		compact, _ := CompactSnapshot(whole, Compacting{})
		seen := 0
		for _, found := range onLine.FindAllStringSubmatch(compact, -1) {
			seen++
			if !theirs[found[1]] {
				t.Errorf("%s: ref=%s is on the compact page and not on the whole tree",
					name, found[1])
			}
		}
		if seen == 0 {
			t.Errorf("%s: the compact page carries no refs at all", name)
		}
	}
}

func TestNothingIsTakenOffTheTailOfThePage(t *testing.T) {
	control := regexp.MustCompile(`(?m)^\s*- (?:button|link|textbox|combobox|checkbox|option|tab) .*$`)
	for _, path := range corpus(t) {
		name, whole := aCorpusPage(t, path)
		compact, _ := CompactSnapshot(whole, Compacting{})
		found := control.FindAllString(theTree(t, whole), -1)
		if len(found) == 0 {
			t.Fatalf("%s: no controls to check", name)
		}

		last := strings.TrimSpace(pageCursor.ReplaceAllString(found[len(found)-1], ""))
		if !strings.Contains(compact, last) {
			t.Errorf("%s: the last control on the page is gone: %s", name, last)
		}
	}
}

func TestAPageWithNoTreeIsHandedBackAsItCame(t *testing.T) {
	for _, page := range []string{
		"",
		"### Page\n- Page URL: https://shop.example/x\n",
		"### Page\n- Page URL: https://shop.example/x\n### Snapshot\n```yaml\n```\n",
	} {
		compact, fold := CompactSnapshot(page, Compacting{})
		if compact != page || fold.On {
			t.Errorf("a page with no tree was rewritten:\n%s", compact)
		}
	}
}

func TestTheOutputSaysWhatWasFoldedAndWhereTheWholeIs(t *testing.T) {
	page := aPage("https://shop.example/x", `- button "Go" [ref=e2]`)
	compact, fold := CompactSnapshot(page, Compacting{})
	out := BrowserActionOutput(BrowserOutput{
		Result: "clicked", Snapshot: compact, Compact: fold,
	})
	for _, want := range []string{
		`<snapshot cut="no" compact="yes">`,
		"lines of the page are shown: what can be acted on, what changed, and the " +
			"text around where you are.",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("want %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "`look`") {
		t.Errorf("the footer tells the model what to call:\n%s", out)
	}
	if !HasWholeSnapshot(out) {
		t.Error("a compact page is not a page any more, as far as the record is concerned")
	}
	whole := BrowserActionOutput(BrowserOutput{Result: "clicked", Snapshot: "- button [ref=e2]"})
	if !strings.Contains(whole, `<snapshot cut="no" compact="no">`) {
		t.Errorf("an uncompacted page says otherwise:\n%s", whole)
	}
}

func TestTheCorpusKeepsWhatEachPageIsAboutAndSaysWhatItCost(t *testing.T) {
	need := map[string][]string{
		"showtimes-plus-theater": {"7:00p", "9:15p", "Lantern Hollow"},
		"bunkroom-room":          {"From US$38.50", "Book Hostels in Port Alder online"},
		"harbor-museum-visit":    {`cell "$24"`, `cell "Pay what you can"`, `cell "9 am–6 pm"`},
		"tablebook-restaurant":   {`option "12:00 AM"`, "$60 and over"},
		"tripboard-trip":         {"US$0.00", "Marlowe"},
		"stayfinder-search":      {"$612", "Harborlight Inn"},
		"code-sent-code-form":    {`textbox "6-digit code"`, `button "Verify and continue"`},
		"code-sent-wrong-code":   {`textbox "6-digit code"`, `button "Verify and continue"`},
	}
	for _, path := range corpus(t) {
		name, whole := aCorpusPage(t, path)
		compact, fold := CompactSnapshot(whole, Compacting{})
		t.Logf("%-24s whole=%7d compact=%7d ratio=%.3f shown=%d of=%d boxes=%d text=%d sum=%d",
			name,
			len(whole), len(compact), float64(len(compact))/float64(len(whole)),
			fold.Shown, fold.Of, fold.Containers, fold.Text,
			fold.Shown+fold.Containers+fold.Text)
		for _, want := range need[name] {
			if !strings.Contains(compact, want) {
				t.Errorf("%s lost %q", name, want)
			}
		}
	}
}

func corpus(t *testing.T) []string {
	t.Helper()
	paths, err := filepath.Glob("testdata/pages/*.txt")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no corpus: %v", err)
	}
	return paths
}

func aCorpusPage(t *testing.T, path string) (string, string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	_, whole := ReadTabs(string(raw))
	return strings.TrimSuffix(filepath.Base(path), ".txt"), whole
}
