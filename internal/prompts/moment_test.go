package prompts

import (
	"strings"
	"testing"
	"time"
)

func TestARenderedNowIsInThePlaceRatherThanTheOffset(t *testing.T) {
	held := time.Date(2026, 9, 4, 9, 58, 0, 0, time.UTC)
	Now = func() time.Time { return held }
	defer func() { Now = time.Now }()

	var b strings.Builder
	NowBlock(&b, "America/New_York")
	if want := "<now>Friday, September 4, 2026, 5:58 AM EDT (UTC-04:00)</now>"; !strings.Contains(b.String(), want) {
		t.Errorf("now = %q, want %q", b.String(), want)
	}

	january := time.Date(2026, 1, 4, 9, 58, 0, 0, time.UTC)
	if got := InZone(january, "America/New_York").Format(MomentFormat); !strings.Contains(got, "EST") {
		t.Errorf("January in America/New_York = %q", got)
	}
}
