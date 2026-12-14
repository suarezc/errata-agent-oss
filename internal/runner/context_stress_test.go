package runner

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/stress"
	"errata-agent/internal/turnlog"
)

const stressBrief = "read the opening hours off the Larkspur page"

func hugePage(chars, at int, fact string) (string, int) {
	body, _ := stress.Buried(701, chars, at, fact)
	var b strings.Builder
	b.WriteString("- Page URL: https://larkspur.example/hours\n")
	b.WriteString("- Page Title: Larkspur — opening hours\n")
	b.WriteString("- Page Snapshot:\n```yaml\n- generic [ref=e1]:\n")
	b.WriteString("  - heading \"Opening hours\" [level=1] [ref=e2]\n")
	for i, para := range strings.Split(body, stress.Separator) {
		fmt.Fprintf(&b, "  - paragraph [ref=e%d]: %s\n", i+10, para)
	}
	b.WriteString("  - button \"Print this page\" [ref=e9]\n```")
	page := b.String()
	return page, strings.Index(page, fact)
}

const pageEnd = `  - button "Print this page" [ref=e9]`

func measureTurns(t *testing.T, s *scripted, name string, at int) {
	t.Helper()
	n := 0
	for _, turn := range s.turns(t) {
		if turn.Kind != turnlog.KindModel {
			continue
		}
		n++
		t.Log(stress.Line(fmt.Sprintf("%s-%d", name, n),
			len(turn.System)+len(turn.Prompt), at))
	}
}

func TestUnderStressTheWorkerIsShownATwoHundredThousandCharacterPageWhole(t *testing.T) {
	fact := stress.Facts[0]
	page, at := hugePage(200_000, 150_000, fact.Text)

	s := scriptedStep(t, stressBrief,
		model.MockRule{
			When: stressBrief, Unless: `name="browser_navigate"`, Times: 1,
			Call: model.Calls("browser_navigate", `{"url":"https://larkspur.example/hours"}`),
		},
		model.MockRule{

			When:  fact.Text,
			Reply: "The reading room closes at 21:40 on the second Tuesday.",
		})
	s.fake.Snapshots = []string{page}
	s.runner.SnapshotForm = SnapshotWhole

	status, summary := s.run(t)
	measureTurns(t, s, "worker-200k", at)
	if status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}

	after := s.promptsAfter(t, 0)
	if len(after) < 2 {
		t.Fatalf("model turns = %d, want the one before the page and the one after", len(after))
	}
	last := after[len(after)-1]
	if !strings.Contains(last, fact.Text) {
		t.Errorf("the fact at character %d of a %d-character page is not in the turn",
			at, len(page))
	}
	if !strings.Contains(last, pageEnd) {
		t.Error("the page's last line is not in the turn")
	}
	if !strings.Contains(last, `<snapshot cut="no" compact="no">`) {
		t.Error("the turn does not say the page went in whole")
	}
}

func TestUnderStressTheEmergencyCapCutsThePageAndSaysSoInPlace(t *testing.T) {
	const cap = 50_000
	fact := stress.Facts[0]
	page, at := hugePage(200_000, 150_000, fact.Text)
	s := scriptedStep(t, stressBrief,
		model.MockRule{
			When: stressBrief, Unless: `name="browser_navigate"`, Times: 1,
			Call: model.Calls("browser_navigate", `{"url":"https://larkspur.example/hours"}`),
		},
		model.MockRule{
			When:  `<snapshot cut="yes" compact="no">`,
			Reply: "The page was cut and the hours were not on the part I could see.",
		})
	s.fake.Snapshots = []string{page}
	s.runner.SnapshotForm = SnapshotWhole
	s.runner.SnapshotBudget = cap

	status, summary := s.run(t)
	measureTurns(t, s, "worker-200k-capped-at-50k", at)
	if status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}

	after := s.promptsAfter(t, 0)
	last := after[len(after)-1]
	if !strings.Contains(last, `<snapshot cut="yes" compact="no">`) {
		t.Fatal("the cap was set and the turn does not say the page was cut")
	}

	const opened = "<snapshot cut=\"yes\" compact=\"no\">\n"
	head := strings.Index(last, opened)
	if head < 0 {
		t.Fatal("the turn carries no snapshot block")
	}
	body := last[head+len(opened):]
	marker := strings.Index(body, "\n… ")
	if marker < 0 {
		t.Fatal("the cut page carries no marker")
	}
	kept := body[:marker]
	if kept != page[:len(kept)] {
		t.Error("what went in is not the head of the page")
	}
	want := fmt.Sprintf("… %s of %s characters of the snapshot were cut at the emergency "+
		"cap (%s characters) and this is the head of it.",
		commas(len(page)-len(kept)), commas(len(page)), commas(cap))
	if !strings.Contains(last, want) {
		t.Errorf("the cut does not say how much in place.\nwant %s\ngot  %s",
			want, oneLineOf(body[marker+1:]))
	}

	if strings.Contains(last, fact.Text) {
		t.Error("a 50,000-character cap somehow kept a fact at 150,000")
	}
	if strings.Contains(last, pageEnd) {
		t.Error("a cut page still ended where the whole one did")
	}
	t.Logf("the cap left out %d of %d characters, the fact at %d among them, and the "+
		"turn says so in place: %s", len(page)-len(kept), len(page), at, want)
}

func TestUnderStressAHugePageIsCarriedWholeThenSquashedAway(t *testing.T) {
	fact := stress.Facts[2]
	page, at := hugePage(300_000, 180_000, fact.Text)

	s := scriptedStep(t, stressBrief,
		model.MockRule{
			When: stressBrief, Unless: `name="browser_navigate"`, Times: 1,
			Call: model.Calls("browser_navigate", `{"url":"https://larkspur.example/hours"}`),
		},
		model.MockRule{
			When: `name="browser_navigate"`, Unless: `name="search_record"`, Times: 1,
			Call: model.Calls("search_record", `{"query":"the hours page","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
		},
		model.MockRule{
			When:  `name="search_record"`,
			Reply: "The reading room closes at 21:40 on the second Tuesday.",
		})
	s.fake.Snapshots = []string{page}
	s.runner.SnapshotForm = SnapshotWhole

	t.Setenv(EnvWindowTokens, "1000")

	status, summary := s.run(t)
	measureTurns(t, s, "worker-300k-window", at)
	if status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}

	after := s.promptsAfter(t, 0)
	whole := ""
	for _, prompt := range after {
		if strings.Contains(prompt, pageEnd) {
			whole = prompt
			break
		}
	}
	if whole == "" {
		t.Fatal("no turn was shown the page whole")
	}
	if !strings.Contains(whole, fact.Text) {
		t.Errorf("the fact at character %d of the page is gone from the turn that asked for it", at)
	}

	if landed := eventsOfType(t, s.store, EventWindowSquashed); len(landed) == 0 {
		t.Error("a 300,000-character page under a 1,000-token budget squashed nothing")
	}
	last := after[len(after)-1]
	if strings.Contains(last, pageEnd) {
		t.Error("the page is still being carried after the worker moved off it")
	}
	t.Logf("the page was %d characters whole; the turn after the squash is %d est_tokens "+
		"against a %d budget", len(page), (len(last)+3)/4, 1000)
}

func TestUnderStressTheCompactPageKeepsTheControlsAndNamesWhatItFolded(t *testing.T) {
	fact := stress.Facts[0]
	page, at := hugePage(200_000, 150_000, fact.Text)

	s := scriptedStep(t, stressBrief,
		model.MockRule{
			When: stressBrief, Unless: `name="browser_navigate"`, Times: 1,
			Call: model.Calls("browser_navigate", `{"url":"https://larkspur.example/hours"}`),
		},
		model.MockRule{
			When:  "text lines folded",
			Reply: "The page came back trimmed and said what it had folded.",
		})
	s.fake.Snapshots = []string{page}

	status, summary := s.run(t)
	measureTurns(t, s, "worker-200k-compact", at)
	if status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}
	after := s.promptsAfter(t, 0)
	last := after[len(after)-1]
	if !strings.Contains(last, `<snapshot cut="no" compact="yes">`) {
		t.Fatal("the turn does not say the page was compacted")
	}

	if !strings.Contains(last, strings.TrimSpace(pageEnd)) {
		t.Error("the button at the foot of the page is gone")
	}
	if !strings.Contains(last, `- heading "Opening hours" [level=1] [ref=e2]`) {
		t.Error("the heading at the top of the page is gone")
	}

	if strings.Contains(last, fact.Text) {
		t.Error("the prose was not folded, so this fixture measures nothing")
	}
	if !strings.Contains(last, "text lines folded under ref=e1") {
		t.Error("the fold does not say what it hid or where the whole of it is")
	}

	pages := eventsOfType(t, s.store, EventBrowserPage)
	if len(pages) == 0 {
		t.Fatal("no browser.page event: the price of this is not on the record")
	}
	t.Logf("a %d-character page went in as %s", len(page), string(pages[0].Payload))
}

func commas(n int) string {
	digits := strconv.Itoa(n)
	out := ""
	for i, digit := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			out += ","
		}
		out += string(digit)
	}
	return out
}

func oneLineOf(text string) string {
	if at := strings.IndexByte(text, '\n'); at >= 0 {
		return text[:at]
	}
	return text
}
