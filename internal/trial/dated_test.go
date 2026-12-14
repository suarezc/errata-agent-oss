package trial

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAConditionThatNamesADateNeedsItsClockPinned(t *testing.T) {
	dir := t.TempDir()
	write := func(body string) string {
		path := filepath.Join(dir, "dated.json")
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	for _, body := range []string{
		`[{"name": "x", "goal": "Book the room for 8 October"}]`,
		`[{"name": "x", "goal": "Book it", "answer": [{"when": "date", "text": "October 8"}]}]`,
		`[{"name": "x", "goal": "Book the room for 2026-10-08", "now": "2026-10-01T10:00:00-04:00"}]`,
	} {
		if _, err := Load(write(body)); err == nil || !strings.Contains(err.Error(), "keepDate") {
			t.Errorf("%s loaded with %v", body, err)
		}
	}
	pinned := `[{"name": "x", "goal": "Book the room for 8 October", ` +
		`"now": "2026-10-01T10:00:00-04:00", "keepDate": true}]`
	if _, err := Load(write(pinned)); err != nil {
		t.Errorf("a pinned condition did not load: %v", err)
	}
}
