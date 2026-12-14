package cli

import (
	"net/http"
	"strings"
	"testing"
)

const turns = `{"n":1,"at":"2026-09-17T18:00:00Z","kind":"item","role":"agent","tool_output":"book the flight"}
{"n":2,"at":"2026-09-17T18:00:04Z","kind":"model","role":"worker","model":"gpt-5.6-luna","raw_reply":"searching"}
{"n":3,"at":"2026-09-17T18:00:09Z","kind":"tool","role":"worker","tool_name":"search","tool_input":"{\"q\":\"BA 2490\"}","tool_output":"three results"}
`

func servingTurns(t *testing.T, wantPath string) *string {
	t.Helper()
	seen := new(string)
	serving(t, func(w http.ResponseWriter, r *http.Request) {
		*seen = r.URL.Path
		if r.URL.Path != wantPath {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"not found"}`))
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = w.Write([]byte(turns))
	})
	return seen
}

func TestTranscriptsReadPrintsOneLinePerTurn(t *testing.T) {
	servingTurns(t, "/steps/s242/turns")
	code, out, errOut := invoke(t, "transcripts", "read", "--step", "s242")
	if code != exitOK {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) != 3 {
		t.Fatalf("printed %d lines:\n%s", len(lines), out)
	}
	for _, want := range []string{"book the flight", "gpt-5.6-luna searching",
		"search", "three results", "2026-09-17T18:00:09Z"} {
		if !strings.Contains(out, want) {
			t.Errorf("the record does not show %q:\n%s", want, out)
		}
	}
}

func TestTranscriptsReadTakesATaskByItsOwnRoute(t *testing.T) {
	seen := servingTurns(t, "/tasks/t102/turns")
	if code, _, errOut := invoke(t, "transcripts", "read", "--task", "t102"); code != exitOK {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	if *seen != "/tasks/t102/turns" {
		t.Errorf("the call went to %s", *seen)
	}
}

func TestKindNarrowsToOneKindOfTurn(t *testing.T) {
	servingTurns(t, "/steps/s242/turns")
	code, out, _ := invoke(t, "transcripts", "read", "--step", "s242", "--kind", "tool")
	if code != exitOK {
		t.Fatalf("exited %d", code)
	}
	if strings.Count(out, "\n") != 1 || !strings.Contains(out, "search") {
		t.Errorf("--kind tool printed:\n%s", out)
	}
}

func TestLimitKeepsTheNewestTurns(t *testing.T) {
	servingTurns(t, "/steps/s242/turns")
	code, out, _ := invoke(t, "transcripts", "read", "--step", "s242", "--limit", "1")
	if code != exitOK {
		t.Fatalf("exited %d", code)
	}
	if strings.Count(out, "\n") != 1 || !strings.Contains(out, "three results") {
		t.Errorf("--limit 1 printed:\n%s", out)
	}
}

func TestJSONIsTheTurnsAsTheServerWroteThem(t *testing.T) {
	servingTurns(t, "/steps/s242/turns")
	code, out, _ := invoke(t, "transcripts", "read", "--step", "s242", "--json")
	if code != exitOK {
		t.Fatalf("exited %d", code)
	}
	if out != turns {
		t.Errorf("--json rewrote the record:\n%s", out)
	}
}

func TestALongTurnIsCutOnItsLineAndWholeInJSON(t *testing.T) {
	long := strings.Repeat("x", 400)
	line := `{"n":1,"kind":"model","role":"worker","raw_reply":"` + long + `"}`
	serving(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(line + "\n"))
	})
	_, out, _ := invoke(t, "transcripts", "read", "--step", "s1")
	if strings.Contains(out, long) || !strings.Contains(out, "…") {
		t.Errorf("the line was not cut:\n%s", out)
	}
	_, whole, _ := invoke(t, "transcripts", "read", "--step", "s1", "--json")
	if !strings.Contains(whole, long) {
		t.Errorf("--json cut the turn")
	}
}

func TestAMissingStepIsTheServersRefusal(t *testing.T) {
	servingTurns(t, "/steps/s242/turns")
	code, _, errOut := invoke(t, "transcripts", "read", "--step", "nope")
	if code != exitRefused {
		t.Fatalf("exited %d, want %d", code, exitRefused)
	}
	if strings.TrimSpace(errOut) != "not found" {
		t.Errorf("stderr is %q", errOut)
	}
}
