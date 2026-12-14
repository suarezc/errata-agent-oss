package parse

import (
	"encoding/json"
	"strings"
	"testing"
)

// A tool result says what happened and never what to do next.
func TestTheWritersRefusalsReportAndDoNotInstruct(t *testing.T) {
	said := []string{}
	if _, fault := ParseCompose(json.RawMessage(`{"memo":"  "}`), MemoContext{}); fault != nil {
		said = append(said, fault.Detail)
	} else {
		t.Error("an empty memo was taken")
	}
	for _, text := range said {
		for _, instruction := range []string{"write what", "write each", "Write", "Call ",
			"Keep it", "should", "must", "please", "instead"} {
			if strings.Contains(text, instruction) {
				t.Errorf("the refusal tells the writer what to do (%q): %s", instruction, text)
			}
		}
	}
}
