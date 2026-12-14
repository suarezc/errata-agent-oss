package browser_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/browser"
	"errata-agent/internal/runner"
	"errata-agent/internal/testsite"
)

const (
	kernelPageHeading     = "### Page"
	kernelSnapshotHeading = "### Snapshot"

	kernelResultHeading = "### Result"
)

var kernelRef = regexp.MustCompile(`\[ref=(f\d+)?e\d+\]`)

func needLocalSidecar(t *testing.T) {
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

func theSite(t *testing.T) *httptest.Server {
	t.Helper()
	root := filepath.Join(testsite.RepoRoot(), testsite.DefaultFixtures)
	if _, err := os.Stat(root); err != nil {
		t.Skip("the test site's fixtures are not at " + root)
	}
	at := time.Date(2026, 9, 4, 20, 0, 0, 0, time.UTC)
	site := httptest.NewServer(testsite.New(root, func() time.Time { return at }))
	t.Cleanup(site.Close)
	return site
}

func TestTheLocalBrowserReadsThePageTheWayKernelDid(t *testing.T) {
	needLocalSidecar(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	site := theSite(t)
	provider := browser.NewLocal(t.TempDir())
	session, err := provider.Open(ctx, "")
	if err != nil {
		t.Fatalf("the local browser would not open: %v", err)
	}
	defer session.Close(ctx)

	tools, err := provider.Tools(ctx, session)
	if err != nil {
		t.Skip("the pinned " + browser.PlaywrightMCPPackage + " is not in this box's " +
			"npm cache, and `make test` does not go to the network: " + err.Error())
	}
	defer tools.Close()

	snapshot := navigateAndRead(t, ctx, tools, site.URL+"/fixtures/login-in-frame/")
	assertKernelShape(t, snapshot,
		site.URL+"/fixtures/login-in-frame/", "Bunkroom — sign in")
	if !strings.Contains(snapshot, "Continue with Email") {
		t.Errorf("the frame's own form is not in the tree:\n%s", snapshot)
	}
	frames := map[string]bool{}
	for _, found := range kernelRef.FindAllStringSubmatch(snapshot, -1) {
		frames[found[1]] = true
	}
	if len(frames) < 2 {
		t.Errorf("the tree carries refs from %d frame(s); the sign-in is in the "+
			"second one:\n%s", len(frames), snapshot)
	}
	if !strings.Contains(snapshot, "- iframe [ref=") {
		t.Errorf("the frame is not flattened into the tree, which is what the "+
			"press path is written against:\n%s", snapshot)
	}

	addresses := probe(t, ctx, tools, snapshot)
	byID := map[string]bool{}
	for _, at := range addresses {
		if at.ID != "" {
			byID[at.ID] = true
		}
	}
	for _, want := range []string{"email", "password"} {
		if !byID[want] {
			t.Errorf("the probe found no control with id %q; it found %v",
				want, addresses)
		}
	}

	paying := site.URL + "/fixtures/double-room/?paying=1&checkIn=2026-10-08&guests=1"
	snapshot = navigateAndRead(t, ctx, tools, paying)
	assertKernelShape(t, snapshot, paying,
		"Bunkroom — Hiroshima Riverside, private double")
	if !strings.Contains(snapshot, `button "Confirm Booking for $39.40"`) {
		t.Fatalf("the confirm button is not on the page:\n%s", snapshot)
	}

	addresses = probe(t, ctx, tools, snapshot)
	confirm := ""
	for ref, at := range addresses {
		if at.Name == "confirm" {
			confirm = ref
		}
	}
	if confirm == "" {
		t.Fatalf("the probe found no control at name=confirm; it found %v", addresses)
	}

	pressed, err := tools.Call(ctx, "browser_click", map[string]any{
		"element": "Confirm Booking for $39.40 button", "target": confirm,
	})
	if err != nil {
		t.Fatalf("the press failed: %v", err)
	}
	if pressed.IsError {
		t.Fatalf("the press was refused: %s", pressed.Text)
	}
	after, err := tools.Call(ctx, "browser_snapshot", nil)
	if err != nil {
		t.Fatalf("the reading after the press failed: %v", err)
	}
	if !strings.Contains(after.Text, "/fixtures/double-room/?booked=1") {
		t.Errorf("the page after the press is not the one Kernel's run landed on:\n%s",
			after.Text)
	}

	ledger := readLedger(t, site.URL)
	if !strings.Contains(ledger, `"confirm"`) {
		t.Errorf("the booking never reached the site's ledger:\n%s", ledger)
	}
}

func navigateAndRead(t *testing.T, ctx context.Context, tools browser.Toolbox, url string) string {
	t.Helper()
	if _, err := tools.Call(ctx, "browser_navigate", map[string]any{"url": url}); err != nil {
		t.Fatalf("browser_navigate %s: %v", url, err)
	}
	result, err := tools.Call(ctx, "browser_snapshot", nil)
	if err != nil {
		t.Fatalf("browser_snapshot on %s: %v", url, err)
	}
	return result.Text
}

func assertKernelShape(t *testing.T, snapshot, url, title string) {
	t.Helper()
	lines := strings.Split(snapshot, "\n")
	if len(lines) < 5 {
		t.Fatalf("the snapshot is %d lines:\n%s", len(lines), snapshot)
	}
	if lines[0] != kernelPageHeading {
		t.Errorf("the first line is %q, not %q", lines[0], kernelPageHeading)
	}
	if lines[1] != "- Page URL: "+url {
		t.Errorf("the URL line is %q", lines[1])
	}
	if lines[2] != "- Page Title: "+title {
		t.Errorf("the title line is %q", lines[2])
	}
	if !strings.Contains(snapshot, "\n"+kernelSnapshotHeading+"\n```yaml\n") {
		t.Errorf("the tree is not under %q in a yaml fence:\n%s",
			kernelSnapshotHeading, snapshot)
	}
	if !kernelRef.MatchString(snapshot) {
		t.Errorf("no line carries a frame-numbered ref:\n%s", snapshot)
	}
}

type address struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	TestID string `json:"testid"`
}

func probe(t *testing.T, ctx context.Context, tools browser.Toolbox, snapshot string) map[string]address {
	t.Helper()
	refs := runner.RefsOn(snapshot)
	if len(refs) == 0 {
		t.Fatalf("the tree carries no refs:\n%s", snapshot)
	}
	result, err := tools.Call(ctx, "browser_run_code_unsafe",
		map[string]any{"code": runner.AddressCode(refs)})
	if err != nil {
		t.Fatalf("the address probe failed: %v", err)
	}
	if result.IsError {
		t.Fatalf("the address probe was refused: %s", result.Text)
	}
	if !strings.Contains(result.Text, kernelResultHeading) {
		t.Errorf("the driver did not answer under %q, which is the line the "+
			"runner reads a snippet's value off:\n%s", kernelResultHeading, result.Text)
	}
	for _, line := range strings.Split(result.Text, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), kernelResultHeading))
		if strings.HasPrefix(line, `"`) {
			var unquoted string
			if json.Unmarshal([]byte(line), &unquoted) == nil {
				line = strings.TrimSpace(unquoted)
			}
		}
		if !strings.HasPrefix(line, "{") {
			continue
		}
		var envelope struct {
			Errata bool   `json:"errata"`
			Frame  string `json:"frame"`
			Value  string `json:"value"`
		}
		if json.Unmarshal([]byte(line), &envelope) != nil || !envelope.Errata {
			continue
		}
		found := map[string]address{}
		if err := json.Unmarshal([]byte(envelope.Value), &found); err != nil {
			t.Fatalf("the probe's value is not a map of addresses: %v\n%s",
				err, envelope.Value)
		}
		return found
	}
	t.Fatalf("no line of the driver's answer is the envelope the runner reads:\n%s",
		result.Text)
	return nil
}

func readLedger(t *testing.T, base string) string {
	t.Helper()
	response, err := http.Get(base + "/ledger")
	if err != nil {
		t.Fatalf("the ledger would not answer: %v", err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func TestAPageInTheLocalBrowserReadsNavigatorWebdriverAsFalse(t *testing.T) {
	needLocalSidecar(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	reported := make(chan string, 1)
	page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if wd := r.URL.Query().Get("webdriver"); wd != "" {
			reported <- wd
			w.WriteHeader(http.StatusNoContent)
			return
		}
		_, _ = io.WriteString(w, `<title>probe</title><script>fetch("/?webdriver="+navigator.webdriver)</script>`)
	}))
	defer page.Close()

	provider := browser.NewLocal(t.TempDir())
	session, err := provider.Open(ctx, "")
	if err != nil {
		t.Fatalf("the local browser would not open: %v", err)
	}
	defer session.Close(ctx)
	tools, err := provider.Tools(ctx, session)
	if err != nil {
		t.Skip("the pinned " + browser.PlaywrightMCPPackage + " is not in this box's npm cache: " + err.Error())
	}
	defer tools.Close()

	navigateAndRead(t, ctx, tools, page.URL)
	select {
	case wd := <-reported:
		if wd != "false" {
			t.Fatalf("the page read navigator.webdriver as %s", wd)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the page never reported navigator.webdriver")
	}
}
