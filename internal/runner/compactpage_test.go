package runner

import (
	"strconv"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/mcp"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
)

const foldedBrief = "find out what the small print says and get on with it"

const aFoldedPage = `- Page URL: https://hostel.example/room
- Page Title: Kyoto Guesthouse Kumo
- Page Snapshot:
` + "```yaml" + `
- generic [ref=e1]:
  - heading "Kyoto Guesthouse Kumo" [level=1] [ref=e2]
  - button "Continue" [ref=e4]
  - generic [ref=e9]:
    - text: the reception is behind the covered market and up the stairs
    - text: towels are on request and the lockers take your own padlock
    - text: guests arriving late should ring the bell rather than knocking
    - text: the kitchen is shared and is closed while breakfast is served
` + "```"

const smallPrint = "the reception is behind the covered market and up the stairs\n" +
	"towels are on request and the lockers take your own padlock\n" +
	"guests arriving late should ring the bell rather than knocking\n" +
	"the kitchen is shared and is closed while breakfast is served"

func TestARefOnlyAFoldPointedAtStillResolves(t *testing.T) {
	s := scriptedStep(t, foldedBrief,
		model.MockRule{
			When: foldedBrief, Unless: `name="browser_navigate"`, Times: 1,
			Call: model.Calls("browser_navigate", `{"url":"https://hostel.example/room"}`),
		},

		model.MockRule{
			When: "text lines folded under ref=e9", Unless: "covered market",
			Times: 1,
			Call:  model.Calls("look", `{"at":"ref=e9","find":null,"role":null,"name":null,"whole_page":null}`),
		},

		model.MockRule{
			When: "covered market", Unless: `"name":"the small print"`, Times: 1,
			Call: model.Calls("click",
				`{"at":"ref=e9","name":"the small print","role":null,"nth":null}`),
		},
		model.MockRule{
			When:  `"name":"the small print"`,
			Reply: "Read the small print and pressed on.",
		})
	s.fake.Snapshots = []string{aFoldedPage}

	s.fake.Refs = map[string]string{
		"e2": `heading "Kyoto Guesthouse Kumo"`,
		"e4": `button "Continue"`,
		"e9": `the small print`,
	}

	s.fake.Answer = func(_ string, args map[string]any) (mcp.CallResult, error) {
		code, _ := args["code"].(string)
		if browser.AriaRef(code) == "e9" && !browser.IsActing(code) {
			return mcp.CallResult{Text: `{"errata":true,"frame":"","value":` +
				strconv.Quote(smallPrint) + `}`}, nil
		}
		if browser.AriaRef(code) != "" {
			return s.fake.Last().AriaRefAnswer(code)
		}
		return mcp.CallResult{Text: "### Result\nran on the fake browser."}, nil
	}

	status, summary := s.run(t)
	if status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}

	pages := []string{}
	for _, prompt := range s.promptsAfter(t, 0) {
		pages = append(pages, prompt)
	}
	if len(pages) < 2 {
		t.Fatalf("model turns = %d, want the page and what followed it", len(pages))
	}
	page := pages[1]
	if !strings.Contains(page, `<snapshot cut="no" compact="yes">`) {
		t.Fatalf("the page did not arrive compact:\n%s", page)
	}

	if strings.Contains(page, "covered market") {
		t.Errorf("the prose was not folded, so this test proves nothing:\n%s", page)
	}
	if !strings.Contains(page, "4 text lines folded under ref=e9") {
		t.Errorf("the fold does not name what it hid or where to read it:\n%s", page)
	}

	for _, line := range strings.Split(page, "\n") {
		if strings.Contains(line, "ref=e9") && !strings.Contains(line, "folded") {
			t.Errorf("ref=e9 was on the page after all: %s", line)
		}
	}

	last := pages[len(pages)-1]
	if !strings.Contains(last, "covered market") {
		t.Errorf("look at the folded ref did not read it:\n%s", oneLine(last))
	}

	acted := false
	for _, call := range s.fake.Last().Calls() {
		if strings.Contains(call, "aria-ref=e9") && strings.Contains(call, "click") {
			acted = true
		}
	}
	if !acted {
		t.Errorf("no hand ever reached ref=e9: %v", s.fake.Last().Actions())
	}
}

func TestThePageIsCompactedUnlessAFixtureAsksForTheWholeTree(t *testing.T) {
	for _, tc := range []struct {
		name, set, want string
	}{
		{"nobody set it", "", SnapshotCompact},
		{"whole", SnapshotWhole, SnapshotWhole},
		{"compact", SnapshotCompact, SnapshotCompact},
		{"a word this build does not know", "shorter please", SnapshotCompact},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := (&Runner{SnapshotForm: tc.set}).snapshotForm(); got != tc.want {
				t.Errorf("snapshotForm = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestTheWholeTreeIsKeptForTheDiffAndNotSent(t *testing.T) {
	s := scriptedStep(t, foldedBrief,
		model.MockRule{
			When: foldedBrief, Unless: `name="browser_navigate"`, Times: 1,
			Call: model.Calls("browser_navigate", `{"url":"https://hostel.example/room"}`),
		},
		model.MockRule{
			When: "folded", Unless: "room?second", Times: 1,
			Call: model.Calls("browser_navigate", `{"url":"https://hostel.example/room?second"}`),
		},
		model.MockRule{
			When:  "room?second",
			Reply: "Done.",
		})
	s.fake.Snapshots = []string{aFoldedPage}

	if status, summary := s.run(t); status != store.StepDone {
		t.Fatalf("status = %s: %s", status, summary)
	}
	for _, prompt := range s.promptsAfter(t, 0) {
		if strings.Count(prompt, "the kitchen is shared") > 0 {
			t.Errorf("the whole tree was sent after all:\n%s", oneLine(prompt))
		}
	}

	pages := eventsOfType(t, s.store, EventBrowserPage)
	if len(pages) < 2 {
		t.Fatalf("browser.page events = %d, want one per action", len(pages))
	}
	for i, event := range pages {
		wants := []string{`"shown"`, `"of"`, `"foldedContainers"`, `"foldedText"`}
		if i > 0 {
			wants = []string{`"added"`, `"gone"`, `"same"`}
		}
		for _, want := range wants {
			if !strings.Contains(string(event.Payload), want) {
				t.Errorf("the event does not say %s: %s", want, event.Payload)
			}
		}
	}
}

func TestTheWholeFormIsThePageExactlyAsItWas(t *testing.T) {
	_, whole := prompts.ReadTabs(aFoldedPage)
	compact, fold := prompts.CompactSnapshot(whole, prompts.Compacting{})
	if !fold.On || compact == whole {
		t.Fatal("the fixture is not one this trims")
	}
	out := prompts.BrowserActionOutput(prompts.BrowserOutput{Result: "ok", Snapshot: whole})
	if !strings.Contains(out, "the kitchen is shared") {
		t.Error("the whole form lost a line")
	}
	if !strings.Contains(out, `compact="no"`) {
		t.Error("the whole form does not say it is whole")
	}
}
