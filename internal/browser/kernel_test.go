//go:build kernel

package browser

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

func TestKernelDrivesAPageThroughPlaywrightMCP(t *testing.T) {
	if os.Getenv("ERRATA_AGENT_KERNEL_TEST") != "1" {
		t.Skip("the Kernel tier is off: set ERRATA_AGENT_KERNEL_TEST=1 to spend money")
	}
	if strings.TrimSpace(os.Getenv(EnvKernelKey)) == "" {
		t.Skipf("no %s", EnvKernelKey)
	}
	provider, err := NewKernel()
	if err != nil {
		t.Fatal(err)
	}

	provider.Headless = false

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	opened := time.Now()
	session, err := provider.Open(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	kernelSession := session.(*KernelSession)
	t.Logf("session %s opened in %s", kernelSession.SessionID(), time.Since(opened).Round(time.Millisecond))
	defer func() {
		if err := session.Close(context.WithoutCancel(ctx)); err != nil {
			t.Errorf("the session would not close: %v", err)
		} else {
			t.Log("session closed")
		}
	}()

	if session.LiveViewURL() == "" {
		t.Error("a headful session came back with no live view")
	} else {
		t.Logf("live view: %s", session.LiveViewURL())
	}
	if session.CDPURL() == "" {
		t.Fatal("no CDP endpoint — there is nothing for the driver to attach to")
	}

	started := time.Now()
	tools, err := provider.Tools(ctx, session)
	if err != nil {
		t.Fatalf("the Playwright MCP sidecar would not start: %v", err)
	}
	defer tools.Close()
	t.Logf("%s up in %s", PlaywrightMCPPackage, time.Since(started).Round(time.Millisecond))

	offered, err := tools.Tools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, tool := range offered {
		names = append(names, tool.Name)
	}
	t.Logf("tools/list (%d): %s", len(names), strings.Join(names, ", "))
	for _, want := range []string{"browser_navigate", "browser_snapshot", "browser_click"} {
		found := false
		for _, name := range names {
			if name == want {
				found = true
			}
		}
		if !found {
			t.Errorf("the server does not offer %s, and the worker loop is built on it", want)
		}
	}

	if result, err := tools.Call(ctx, "browser_navigate",
		map[string]any{"url": "https://example.com"}); err != nil {
		t.Fatalf("navigate: %v", err)
	} else if result.IsError {
		t.Fatalf("navigate refused: %s", result.Text)
	}

	snapshot, err := tools.Call(ctx, "browser_snapshot", nil)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	t.Logf("snapshot (%d chars):\n%s", len(snapshot.Text), snapshot.Text)
	if !strings.Contains(snapshot.Text, "Example Domain") {
		t.Errorf("the snapshot does not carry the page's own heading — the navigation did not arrive")
	}

	ref := refFor(snapshot.Text, "- link ")
	if ref == "" {
		t.Fatalf("no ref for the link in the snapshot:\n%s", snapshot.Text)
	}
	clicked, err := tools.Call(ctx, "browser_click", map[string]any{
		"target": ref, "element": "the link out of example.com",
	})
	if err != nil {
		t.Fatalf("click: %v", err)
	}
	if clicked.IsError {
		t.Fatalf("the click refused: %s", clicked.Text)
	}
	t.Logf("clicked %s: %s", ref, oneLine(clicked.Text))

	png, err := session.Screenshot(ctx)
	if err != nil {
		t.Fatalf("screenshot: %v", err)
	}
	t.Logf("screenshot: %d bytes", len(png))
	if len(png) < 1000 {
		t.Errorf("the screenshot is %d bytes, which is not a page", len(png))
	}
	if !strings.HasPrefix(string(png), "\x89PNG\r\n\x1a\n") {
		t.Errorf("the screenshot does not start with the PNG signature: %q", png[:8])
	}
}

func refFor(snapshot, marker string) string {
	for _, line := range strings.Split(snapshot, "\n") {
		if !strings.Contains(line, marker) {
			continue
		}
		at := strings.Index(line, "[ref=")
		if at < 0 {
			continue
		}
		rest := line[at+len("[ref="):]
		if end := strings.IndexByte(rest, ']'); end > 0 {
			return rest[:end]
		}
	}
	return ""
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func TestAKernelSessionSurvivesLosingItsSidecar(t *testing.T) {
	if os.Getenv("ERRATA_AGENT_KERNEL_TEST") != "1" {
		t.Skip("the Kernel tier is off: set ERRATA_AGENT_KERNEL_TEST=1 to spend money")
	}
	if strings.TrimSpace(os.Getenv(EnvKernelKey)) == "" {
		t.Skipf("no %s", EnvKernelKey)
	}
	provider, err := NewKernel()
	if err != nil {
		t.Fatal(err)
	}
	provider.Headless = false

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	session, err := provider.Open(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	sessionID := session.(*KernelSession).SessionID()
	t.Logf("session %s, held for %s", sessionID, Window(KeepWindow()))
	closed := false
	defer func() {
		if closed {
			return
		}
		if err := session.Close(context.WithoutCancel(ctx)); err != nil {
			t.Errorf("the session would not close: %v", err)
		}
	}()

	tools, err := provider.Tools(ctx, session)
	if err != nil {
		t.Fatalf("the sidecar would not start: %v", err)
	}
	if result, err := tools.Call(ctx, "browser_navigate",
		map[string]any{"url": "https://example.com"}); err != nil {
		t.Fatalf("navigate: %v", err)
	} else if result.IsError {
		t.Fatalf("navigate refused: %s", result.Text)
	}

	if err := tools.Close(); err != nil {
		t.Errorf("the sidecar would not stop: %v", err)
	}
	t.Log("sidecar stopped; the browser is on its own now")
	time.Sleep(10 * time.Second)

	again, err := provider.Reattach(ctx, sessionID)
	if err != nil {
		t.Fatalf("the kept session could not be picked up again: %v", err)
	}
	if got := again.(*KernelSession).SessionID(); got != sessionID {
		t.Errorf("reattached to %s, having kept %s", got, sessionID)
	}
	if again.CDPURL() == "" {
		t.Fatal("the reattached session has no CDP endpoint to drive")
	}
	t.Logf("reattached: live view %s", again.LiveViewURL())

	back, err := provider.Tools(ctx, again)
	if err != nil {
		t.Fatalf("a second sidecar would not start on the same browser: %v", err)
	}
	defer back.Close()

	snapshot, err := back.Call(ctx, "browser_snapshot", nil)
	if err != nil {
		t.Fatalf("snapshot: %v", err)
	}
	t.Logf("the page, after the sidecar went away and came back (%d chars):\n%s",
		len(snapshot.Text), snapshot.Text)
	if !strings.Contains(snapshot.Text, "Example Domain") {
		t.Error("the browser did not keep the page it was left on")
	}

	if err := again.Close(context.WithoutCancel(ctx)); err != nil {
		t.Fatalf("the reattached session would not close: %v", err)
	}
	closed = true

	if _, err := provider.Reattach(ctx, sessionID); err == nil {
		t.Error("a closed session was handed back as though it were alive")
	} else {
		t.Logf("a closed session refuses to be reattached: %v", err)
	}
}
