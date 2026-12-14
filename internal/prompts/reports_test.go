package prompts

import (
	"strings"
	"testing"
)

// A tool result says what happened and never what to do next.
func TestTheBrowserResultsReportAndDoNotInstruct(t *testing.T) {
	said := []string{
		BrowserOpening("", "", false, false),
		BrowserOpening("", "https://home.example/", false, false),
		BrowserOpening("https://live.example/", "", true, false),
		BrowserOpening("https://live.example/", "", false, true),
		BrowserOpening("https://live.example/", "", true, true),
		BrowserActionOutput(BrowserOutput{Result: "clicked", ScreenshotID: "a1", Asked: true,
			Snapshot: "- button [ref=e2]"}),
		BrowserActionOutput(BrowserOutput{Result: "clicked", ScreenshotID: "a1", PageID: "a2",
			Snapshot: "- button [ref=e2]"}),
		BrowserActionOutput(BrowserOutput{Result: "clicked", ScreenshotID: "a1",
			Snapshot: "- button [ref=e2]", Cut: SnapshotCut{Full: 900, Shown: 500, Cap: 500},
			Compact: PageFold{On: true, Shown: 10, Of: 90, Containers: 3, Text: 70}}),
		BrowserActionOutput(BrowserOutput{Result: "clicked", Snapshot: "- button [ref=e2]",
			Changes: PageChanges{On: true, Added: 2, Gone: 1, Same: 40,
				GoneSaid: []string{"Sold out"}}}),
		BrowserImageNote("a1"), AskedImageNote("a1", ViewPage), LookImageNote("a1", "", false), LookImageNote("a1", "a2", false),
		LookImageNote("a1", "a2", true),
		LookAnswer(LookOutput{ScreenshotID: "a1", URL: "https://shop.example/"}),
		LookAnswer(LookOutput{ScreenshotID: "a1", PageID: "a2", URL: "https://shop.example/"}),
		FoundAnswer(FoundOutput{Words: "Book now"}),
		FoundAnswer(FoundOutput{Words: "Book", Lines: []string{`- button "Book" [ref=e4]`},
			More: 30}),
		NotesMarker(9, 3),
		pageFoldLine(2, 20, "e3"),
	}
	for _, text := range said {
		for _, instruction := range []string{"Cite", "cite", "`look`", "look at", "Act on",
			"narrow", "navigate", "Take one", "Do one", "read what", "say more",
			"search_record", "should", "must", "please", "try", "do not", "don't"} {
			if strings.Contains(text, instruction) {
				t.Errorf("the result tells the model what to do (%q):\n%s", instruction, text)
			}
		}
	}
}

// Each screenshot says whether it is the whole page or the window, and how it
// was taken.
func TestAScreenshotSaysWhatItShowsAndHowItWasTaken(t *testing.T) {
	both := BrowserActionOutput(BrowserOutput{Result: "clicked", ScreenshotID: "w1", PageID: "p1"})
	for _, want := range []string{"[screenshot p1] — the whole page after this action",
		"[screenshot w1] — the browser window after this action", "taken automatically"} {
		if !strings.Contains(both, want) {
			t.Errorf("the result lacks %q:\n%s", want, both)
		}
	}
	window := BrowserActionOutput(BrowserOutput{Result: "clicked", ScreenshotID: "w1"})
	if !strings.Contains(window, "the browser window after this action") ||
		!strings.Contains(window, "The whole page was not captured.") {
		t.Errorf("a window alone is not said to be one:\n%s", window)
	}
	asked := BrowserActionOutput(BrowserOutput{Result: "clicked", ScreenshotID: "w1", Asked: true,
		View: ViewElement})
	if !strings.Contains(asked, "[screenshot w1] — one part of the page, the screenshot this call took") {
		t.Errorf("a screenshot the call asked for is not said to be one, or of what:\n%s", asked)
	}
	if note := AskedImageNote("w1", ViewPage); !strings.Contains(note, "the whole page, top to bottom") {
		t.Errorf("the note on a picture the call asked for does not say what it shows: %s", note)
	}
}
