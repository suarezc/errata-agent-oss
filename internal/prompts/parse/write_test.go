package parse

import (
	"encoding/json"
	"testing"
)

func TestAWriteIsAPathAndItsContent(t *testing.T) {
	got, fault := ParseWrite(json.RawMessage(
		`{"path": " rooms.html ", "content": "<h1>The two rooms</h1>"}`))
	if fault != nil {
		t.Fatal(fault)
	}
	if got.Path != "rooms.html" || got.Content != "<h1>The two rooms</h1>" {
		t.Fatalf("written = %+v", got)
	}
}

func TestAWrittenPathStaysUnderTheTasksFiles(t *testing.T) {
	for raw, want := range map[string]string{
		"rooms.html":           "rooms.html",
		"/rooms.html":          "rooms.html",
		"out/./rooms.html":     "out/rooms.html",
		"../../etc/passwd":     "etc/passwd",
		`out\rooms.html`:       "out/rooms.html",
		"  ":                   "",
		"/":                    "",
		"out/../../rooms.html": "rooms.html",
	} {
		if got := FilePath(raw); got != want {
			t.Errorf("FilePath(%q) = %q, want %q", raw, got, want)
		}
	}
}

func TestAWriteIsRefusedWhenItNamesNoFile(t *testing.T) {
	for name, tc := range map[string]struct{ args, rule string }{
		"no path":    {`{"path": " ", "content": "b"}`, RulePathMissing},
		"no content": {`{"path": "a.txt", "content": "  "}`, RuleContentMissing},
		"arguments that are not an object": {
			`"written!"`, RuleWriteUnreadable},
	} {
		t.Run(name, func(t *testing.T) {
			got, fault := ParseWrite(json.RawMessage(tc.args))
			if fault == nil {
				t.Fatalf("accepted: %+v", got)
			}
			if fault.Rule != tc.rule {
				t.Errorf("rule = %q, want %q (%s)", fault.Rule, tc.rule, fault.Detail)
			}
			if fault.Reason != ResultMalformed {
				t.Errorf("reason = %q", fault.Reason)
			}
			if fault.Detail == "" {
				t.Error("the refusal gives no detail")
			}
		})
	}
}
