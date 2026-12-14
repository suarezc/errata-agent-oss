package runner

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/mcp"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/testsite"
)

func needLocalBrowser(t *testing.T) {
	t.Helper()
	if _, err := browser.ChromiumPath(); err != nil {
		t.Skip("no local browser on this box: " + err.Error())
	}
	for _, tool := range []string{"Xvfb", "x11vnc", "websockify"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no local browser on this box: " + tool + " is not on PATH")
		}
	}
	if _, err := exec.LookPath("npx"); err != nil {
		t.Skip("no npx on PATH, so the Playwright MCP sidecar cannot start")
	}
	t.Setenv("npm_config_offline", "true")
}

func TestOnARealBrowserAGuardedRefFillsAndLeavesTheOtherRefsAlive(t *testing.T) {
	needLocalBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 180*time.Second)
	defer cancel()

	root := filepath.Join(testsite.RepoRoot(), testsite.DefaultFixtures)
	if _, err := os.Stat(root); err != nil {
		t.Skip("the test site's fixtures are not at " + root)
	}
	at := time.Date(2026, 9, 4, 20, 0, 0, 0, time.UTC)
	site := httptest.NewServer(testsite.New(root, func() time.Time { return at }))
	defer site.Close()

	provider := browser.NewLocal(t.TempDir())
	session, err := provider.Open(ctx, "")
	if err != nil {
		t.Fatalf("the local browser would not open: %v", err)
	}
	defer session.Close(ctx)
	toolbox, err := provider.Tools(ctx, session)
	if err != nil {
		t.Skip("the pinned " + browser.PlaywrightMCPPackage + " is not in this box's " +
			"npm cache, and `make test` does not go to the network: " + err.Error())
	}
	defer toolbox.Close()

	if _, err := toolbox.Call(ctx, "browser_navigate", map[string]any{
		"url": site.URL + "/fixtures/nameless-fields/"}); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	page, err := readSnapshot(ctx, toolbox)
	if err != nil {
		t.Fatalf("the page could not be read: %v", err)
	}

	refs := RefsOn(page)
	if len(refs) < 2 {
		t.Fatalf("the tree carries %d refs:\n%s", len(refs), page)
	}
	confirmation := textboxRefFor(t, ctx, toolbox, refs, "lodging[0][confirmation]")
	other := textboxRefFor(t, ctx, toolbox, refs, "lodging[1][confirmation]")
	t.Logf("the confirmation box is %s and the next card's is %s", confirmation, other)

	tools := &browserTools{toolbox: toolbox}
	attempts, refusal := locatorAttempts(model.FunctionCall{
		Name: schema.LocatorFill,
		Arguments: json.RawMessage(`{"label":"Confirmation #",` +
			`"text":"277119-555000198","at":"` + confirmation + `"}`),
	})
	if refusal != "" {
		t.Fatalf("the call was refused: %s", refusal)
	}
	if len(attempts) == 0 {
		t.Fatal("the address produced no attempt")
	}
	if strings.Contains(attempts[0].code, "ariaSnapshot") {
		t.Fatalf("the guard takes a snapshot: %s", attempts[0].code)
	}
	out := tools.runLocator(ctx, attempts[0])
	if !out.ok {
		t.Fatalf("the guarded fill at %s did not run: %s\n%s",
			confirmation, out.raw, attempts[0].code)
	}
	t.Logf("the guarded fill answered: %s", out.line)

	if value := evaluated(t, ctx, toolbox,
		`page.locator('[name="lodging[0][confirmation]"]').inputValue()`); value !=
		"277119-555000198" {
		t.Errorf("the field holds %q", value)
	}

	if count := evaluated(t, ctx, toolbox,
		`String(await page.locator('aria-ref=`+other+`').count())`); count != "1" {
		t.Errorf("after the guarded fill, aria-ref=%s resolves to %s elements — the "+
			"guard emptied the map its own ref lives in", other, count)
	}

	if count := evaluated(t, ctx, toolbox,
		`String(await page.locator('aria-ref=`+confirmation+`').count())`); count != "1" {
		t.Errorf("aria-ref=%s resolves to %s elements after being acted on",
			confirmation, count)
	}
}

func textboxRefFor(t *testing.T, ctx context.Context, toolbox browser.Toolbox,
	refs []string, name string) string {

	t.Helper()
	value, err := readThrough(ctx, toolbox, AddressCode(refs))
	if err != nil {
		t.Fatalf("the address probe failed: %v", err)
	}
	found := map[string]address{}
	if err := json.Unmarshal([]byte(strings.TrimSpace(value)), &found); err != nil {
		t.Fatalf("the probe answered %q: %v", value, err)
	}
	for ref, at := range found {
		if at.Name == name {
			return ref
		}
	}
	t.Fatalf("no control on the page carries name=%q; the probe found %v", name, found)
	return ""
}

func evaluated(t *testing.T, ctx context.Context, toolbox browser.Toolbox, expr string) string {
	t.Helper()
	result, err := toolbox.Call(ctx, RunCodeTool, map[string]any{
		"code": `async (page) => { const got = await ` + expr + `; ` +
			`return JSON.stringify({ errata: true, frame: '', value: String(got) }); }`,
	})
	if err != nil {
		t.Fatalf("%s: %v", expr, err)
	}
	if result.IsError {
		t.Fatalf("%s was refused: %s", expr, result.Text)
	}
	return strings.TrimSpace(readResolved(result.Text).Value)
}

var _ = mcp.CallResult{}
