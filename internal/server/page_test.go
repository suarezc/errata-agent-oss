package server

import (
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func pageScript(t *testing.T) string {
	t.Helper()
	rec := record(New(&Context{Config: Config{Token: testToken}}),
		authless(http.MethodGet, "/"))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET / = %d", rec.Code)
	}
	body := rec.Body.String()
	open := strings.Index(body, "<script>")
	shut := strings.LastIndex(body, "</script>")
	if open < 0 || shut < open {
		t.Fatal("the page carries no script")
	}
	return body[open+len("<script>") : shut]
}

func TestThePageParses(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not on PATH")
	}
	path := filepath.Join(t.TempDir(), "page.js")
	if err := os.WriteFile(path, []byte(pageScript(t)), 0o600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command(node, "--check", path).CombinedOutput(); err != nil {
		t.Fatalf("node --check: %v\n%s", err, out)
	}
}

func TestThePageShowsWhatARefusedControlAnsweredWith(t *testing.T) {
	script := pageScript(t)
	for what, fragment := range map[string]string{
		"a refusal is kept, not written into a node that may be gone": "actionError",
		"and painted into whatever the current render put on screen":  "data-error-slot",
		"every render paints it again, so a poll cannot lose it":      "paintError();",
		"a caught refusal is shown":                                   "catch (err) { showError(slot, err.message); }",
		"a step card has a slot for its refusal":                      `errorSlot("step-" + step.id)`,
	} {
		if !strings.Contains(script, fragment) {
			t.Errorf("%s: the page does not carry %q", what, fragment)
		}
	}

	if strings.Contains(script, `id="thread-error"`) {
		t.Error("the page still writes refusals into one fixed element")
	}
	if strings.Contains(script, `const error = $("thread-error")`) {
		t.Error("the page still looks the error element up before the request goes out")
	}
}
