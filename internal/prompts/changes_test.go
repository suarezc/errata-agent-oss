package prompts

import (
	"strings"
	"testing"
)

func roomPage(url string, extra ...string) string {
	lines := []string{
		"- Page URL: " + url, "- Page Title: Rooms", "### Snapshot", "```yaml",
		`- heading "Rooms" [level=1] [ref=f1e1]`,
		`- button "Book the garden room" [ref=f1e2]`,
		`- button "Book the river room" [ref=f1e3]`,
		`- heading "Your stay" [level=2] [ref=f1e4]`,
		`- generic [ref=f1e5]: Two nights`,
		`- textbox "Name" [ref=f1e6]`,
		`- text: Breakfast is served from seven`,
		`- text: Checkout is at eleven`,
		`- text: Parking is on the street`,
	}
	lines = append(lines, extra...)
	return strings.Join(append(lines, "```"), "\n")
}

func TestAPageThatMostlyStaysIsShownAsItsChanges(t *testing.T) {
	base := roomPage("https://rooms.example/")
	now := strings.Replace(roomPage("https://rooms.example/?held=1",
		`- generic [ref=f2e9]: The garden room is held for you`),
		"Two nights", "Three nights", 1)
	now = strings.ReplaceAll(now, "[ref=f1e", "[ref=f2e")

	out, changes := ChangedSnapshot(now, base, base)
	if !changes.On {
		t.Fatal("a page that mostly stayed was not shown as its changes")
	}
	if changes.Added != 2 || changes.Gone != 1 {
		t.Errorf("added %d, gone %d; want 2 and 1", changes.Added, changes.Gone)
	}
	for _, want := range []string{"?held=1", "Three nights", "The garden room is held for you",
		`heading "Your stay"`} {
		if !strings.Contains(out, want) {
			t.Errorf("the changes miss %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "Book the river room") {
		t.Errorf("a line that did not change is in the changes:\n%s", out)
	}
	whole := BrowserActionOutput(BrowserOutput{Result: "ok", Snapshot: out, Changes: changes})
	if !strings.Contains(whole, `<snapshot changes="yes">`) || !strings.Contains(whole, `Gone: "generic: Two nights"`) {
		t.Errorf("the output does not say what changed and what is gone:\n%s", whole)
	}
}

func TestAnotherPageIsShownWhole(t *testing.T) {
	other := strings.Join([]string{"- Page URL: https://pay.example/", "```yaml",
		`- heading "Pay" [ref=f3e1]`, `- textbox "Card number" [ref=f3e2]`, "```"}, "\n")
	if _, changes := ChangedSnapshot(other, roomPage("https://rooms.example/"), ""); changes.On {
		t.Error("another page was shown as changes")
	}
}

func TestALineThatChangedBackIsShown(t *testing.T) {
	base := roomPage("https://rooms.example/")
	previous := strings.Replace(base, "Two nights", "Three nights", 1)
	now := strings.ReplaceAll(base, "[ref=f1e", "[ref=f2e")

	out, changes := ChangedSnapshot(now, base, previous)
	if !changes.On {
		t.Fatal("the page was not shown as its changes")
	}
	if changes.Added != 1 || !strings.Contains(out, "Two nights") {
		t.Errorf("the line that went back is not shown (added %d):\n%s", changes.Added, out)
	}
	if changes.Gone != 1 || changes.GoneSaid[0] != "generic: Three nights" {
		t.Errorf("gone = %d %q", changes.Gone, changes.GoneSaid)
	}
}
