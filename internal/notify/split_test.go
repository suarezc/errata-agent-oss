package notify

import (
	"strings"
	"testing"
)

func TestLongItemsDivideBetweenTheirLines(t *testing.T) {
	items := []string{
		"1. Hotel Vesta — $289 — https://example.com/vesta " + strings.Repeat("x", 60),
		"2. Hotel Kabuki — $245 — https://example.com/kabuki " + strings.Repeat("x", 60),
		"3. Hotel Nikko — $232 — https://example.com/nikko " + strings.Repeat("x", 60),
	}
	parts := Parts(strings.Join(items, "\n"), 200)
	if len(parts) != 3 {
		t.Fatalf("parts = %d: %q", len(parts), parts)
	}
	for i, part := range parts {
		if !strings.Contains(part, items[i]) {
			t.Errorf("part %d = %q, want the whole of item %d", i+1, part, i+1)
		}
	}
}
