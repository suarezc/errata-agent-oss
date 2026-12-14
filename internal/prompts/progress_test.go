package prompts

import (
	"strings"
	"testing"
	"time"
)

func TestProgressLeavesOutWhatIsEmpty(t *testing.T) {
	if !(Progress{}).Empty() {
		t.Error("a step nothing has happened on has something to say")
	}
	var b strings.Builder
	ProgressLine(&b, "browser", &Progress{})
	ProgressLine(&b, "browser", nil)
	if b.Len() != 0 {
		t.Errorf("an empty progress was written: %q", b.String())
	}
	for _, c := range []struct {
		progress Progress
		want     string
	}{
		{Progress{Browser: "fake"}, "browser fake"},
		{Progress{Host: "example.com"}, "browser · on example.com"},
		{Progress{Hands: 1, LastHand: `click "Go"`}, `browser · 1 hand, last: click "Go"`},
		{Progress{Hands: 2, Refused: 1}, "browser · 2 hands, the last one refused"},
		{Progress{Artifacts: []string{"A note", "Another"}},
			`browser · artifacts: "A note", "Another"`},
	} {
		if got := c.progress.Line("browser"); got != c.want {
			t.Errorf("Line = %q, want %q", got, c.want)
		}
	}
}

func TestAgesAndDurationsAreReadableAtAGlance(t *testing.T) {
	at := time.Date(2026, 9, 6, 18, 0, 0, 0, time.UTC)
	Now = func() time.Time { return at }
	defer func() { Now = time.Now }()

	for _, c := range []struct {
		since time.Duration
		want  string
	}{
		{12 * time.Second, "12 s ago"},
		{4 * time.Minute, "4 min ago"},
		{3 * time.Hour, "3 h ago"},
		{5 * 24 * time.Hour, "5 d ago"},
	} {
		stamp := at.Add(-c.since).Format(time.RFC3339)
		if got := ago(stamp); got != c.want {
			t.Errorf("ago(%s) = %q, want %q", stamp, got, c.want)
		}
	}

	if got := ago("the other day"); got != "" {
		t.Errorf("ago = %q, want nothing", got)
	}
	for _, c := range []struct {
		ms   int64
		want string
	}{{0, ""}, {400, "400 ms"}, {30000, "30 s"}, {90000, "2 min"}} {
		if got := lasted(c.ms); got != c.want {
			t.Errorf("lasted(%d) = %q, want %q", c.ms, got, c.want)
		}
	}
}

func TestThePromptsShownProgressSayWhatItIsFor(t *testing.T) {
	for name, prompt := range map[string]string{
		"inbound": InboundSystem(),
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(prompt, "<progress>") {
				t.Errorf("this prompt is shown a progress line and never names it:\n%s", prompt)
			}
		})
	}

}
