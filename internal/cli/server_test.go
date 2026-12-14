package cli

import (
	"net/http"
	"strings"
	"testing"
)

const statusAnswer = `{"provider":"codex-cli","tools":true,"browser":{"kind":"fake"},
"settings":{"model":"gpt-5.6-luna","effort":"medium"},"google":{},"clock":{"pinned":false}}`

func TestServerStatusPrintsOneLinePerField(t *testing.T) {
	serving(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/status" {
			t.Errorf("the call went to %s", r.URL.Path)
		}
		_, _ = w.Write([]byte(statusAnswer))
	})
	code, out, errOut := invoke(t, "server", "status")
	if code != exitOK {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	for _, want := range []string{"provider", "codex-cli", "browser.kind", "fake",
		"settings.model", "gpt-5.6-luna", "clock.pinned", "false"} {
		if !strings.Contains(out, want) {
			t.Errorf("status does not print %q:\n%s", want, out)
		}
	}

	if !strings.Contains(out, "google") || !strings.Contains(out, "(none)") {
		t.Errorf("an empty field vanished:\n%s", out)
	}
}

func TestServerStatusJSONIsTheServersOwnAnswer(t *testing.T) {
	serving(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(statusAnswer))
	})
	code, out, errOut := invoke(t, "server", "status", "--json")
	if code != exitOK {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	if out != statusAnswer {
		t.Errorf("--json rewrote the answer:\n%s", out)
	}
}

func TestAnAnswerThatIsNotJSONExitsThree(t *testing.T) {
	serving(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("<html>a proxy said hello</html>"))
	})
	code, _, errOut := invoke(t, "server", "status")
	if code != exitUnreached {
		t.Fatalf("exited %d, want %d", code, exitUnreached)
	}
	if !strings.Contains(errOut, "could not be read") {
		t.Errorf("stderr %q does not say the answer was unreadable", errOut)
	}
}

func TestFlattenFoldsAValueOntoItsLine(t *testing.T) {
	fields := flatten("", map[string]any{"writer": "onePager 12\nstatus ok"})
	if len(fields) != 1 || fields[0].value != "onePager 12 status ok" {
		t.Fatalf("flatten gave %+v", fields)
	}
}
