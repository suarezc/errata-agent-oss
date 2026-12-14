package browser

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func needLocalBrowser(t *testing.T) {
	t.Helper()
	if _, err := ChromiumPath(); err != nil {
		t.Skip("no local browser on this box: " + err.Error())
	}
	for _, tool := range []string{"Xvfb", "x11vnc", "websockify"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip("no local browser on this box: " + tool + " is not on PATH")
		}
	}
	if _, err := os.Stat(noVNCDir()); err != nil {
		t.Skip("no local browser on this box: noVNC is not at " + noVNCDir())
	}
}

func needSidecar(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath(NPXBin); err != nil {
		t.Skip("no " + NPXBin + " on PATH, so the Playwright MCP sidecar cannot start")
	}

	t.Setenv("npm_config_offline", "true")
}

func openLocal(t *testing.T, ctx context.Context, provider *LocalProvider, profile string) *LocalSession {
	t.Helper()
	opened, err := provider.Open(ctx, profile)
	if err != nil {
		t.Fatalf("the local browser would not open on profile %q: %v", profile, err)
	}
	session := opened.(*LocalSession)
	t.Cleanup(func() {
		stop, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		_ = session.Close(stop)
	})
	return session
}

func startSidecar(t *testing.T, ctx context.Context, session Session) Toolbox {
	t.Helper()
	tools, err := StartPlaywrightMCP(ctx, session.CDPURL())
	if err != nil {
		t.Skip("the pinned " + PlaywrightMCPPackage + " is not in this box's npm " +
			"cache, and `make test` does not go to the network: " + err.Error())
	}
	t.Cleanup(func() { tools.Close() })
	return tools
}

func TestALocalSessionIsAWholeBrowserAndLeavesNothingBehind(t *testing.T) {
	needLocalBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	provider := NewLocal(t.TempDir())
	t.Cleanup(provider.Shutdown)
	session := openLocal(t, ctx, provider, "")

	if !strings.HasPrefix(session.CDPURL(), "ws://127.0.0.1:") ||
		!strings.Contains(session.CDPURL(), "/devtools/browser/") {
		t.Errorf("the CDP URL is %q", session.CDPURL())
	}
	url, err := cdpBrowserURL(ctx, session.debugBase())
	if err != nil {
		t.Fatalf("/json/version would not answer: %v", err)
	}
	if url != session.CDPURL() {
		t.Errorf("/json/version says %q, the session says %q", url, session.CDPURL())
	}

	shot, err := session.Screenshot(ctx)
	if err != nil {
		t.Fatalf("the screenshot failed: %v", err)
	}
	image, err := png.DecodeConfig(bytes.NewReader(shot))
	if err != nil {
		t.Fatalf("the screenshot is not a PNG: %v", err)
	}
	t.Logf("screen %s, page %dx%d", session.Screen(), image.Width, image.Height)
	if image.Width > session.Screen().Width || image.Width < session.Screen().Width-4 {
		t.Errorf("the screenshot is %d wide, the screen is %s",
			image.Width, session.Screen())
	}
	if image.Height > session.Screen().Height || image.Height < session.Screen().Height/2 {
		t.Errorf("the screenshot is %d high, the screen is %s",
			image.Height, session.Screen())
	}

	if !strings.Contains(session.LiveViewURL(), "/vnc.html?autoconnect=1&resize=scale") {
		t.Errorf("the live view is %q", session.LiveViewURL())
	}
	if strings.Contains(session.LiveViewURL(), "127.0.0.1") && LocalHost() != "127.0.0.1" {
		t.Errorf("the live view is a link to whoever opens it: %q", session.LiveViewURL())
	}
	response, err := http.Get(session.LiveViewURL())
	if err != nil {
		t.Fatalf("the live view would not answer: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Errorf("GET %s = %d", session.LiveViewURL(), response.StatusCode)
	}

	needSidecar(t)
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		fmt.Fprint(w, `<!doctype html><title>A local page</title>`+
			`<h1>The local browser</h1><button id="go">Place order</button>`)
	}))
	defer site.Close()

	tools := startSidecar(t, ctx, session)
	if _, err := tools.Call(ctx, "browser_navigate",
		map[string]any{"url": site.URL}); err != nil {
		t.Fatalf("browser_navigate failed: %v", err)
	}
	snapshot, err := tools.Call(ctx, "browser_snapshot", nil)
	if err != nil {
		t.Fatalf("browser_snapshot failed: %v", err)
	}
	for _, want := range []string{site.URL, "A local page",
		`button "Place order"`, "[ref="} {
		if !strings.Contains(snapshot.Text, want) {
			t.Errorf("the snapshot has no %q:\n%s", want, snapshot.Text)
		}
	}

	pids := session.PIDs()
	if len(pids) != 4 {
		t.Fatalf("the session started %d processes, not four", len(pids))
	}
	tools.Close()
	if err := session.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}
	if provider.Sessions() != 0 {
		t.Errorf("the registry still holds %d sessions", provider.Sessions())
	}
	for _, pid := range pids {
		if alive(pid) {
			t.Errorf("pid %d is still running after Close", pid)
		}
	}

	if err := session.Close(ctx); err != nil {
		t.Errorf("the second close: %v", err)
	}
}

func TestANamedProfileKeepsItsDirectoryAndItsScreen(t *testing.T) {
	needLocalBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	data := t.TempDir()
	provider := NewLocal(data)
	t.Cleanup(provider.Shutdown)
	one := openLocal(t, ctx, provider, "supplier")
	want := filepath.Join(data, "browsers", "profiles", "supplier")
	if one.UserDataDir() != want {
		t.Errorf("the profile is at %q, not %q", one.UserDataDir(), want)
	}

	mark := filepath.Join(one.UserDataDir(), "the-cookie-jar")
	if err := os.WriteFile(mark, []byte("kept"), 0o600); err != nil {
		t.Fatal(err)
	}
	screen := one.Screen()
	if err := one.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}

	two := openLocal(t, ctx, provider, "supplier")
	if two.UserDataDir() != want {
		t.Errorf("the second session is at %q", two.UserDataDir())
	}
	if _, err := os.Stat(mark); err != nil {
		t.Errorf("the profile directory was wiped between sessions: %v", err)
	}
	if two.Screen() != screen {
		t.Errorf("the profile's screen changed from %s to %s — a returning "+
			"visitor whose screen resizes is its own fingerprint", screen, two.Screen())
	}
	if err := two.Close(ctx); err != nil {
		t.Fatalf("close: %v", err)
	}

	agent := openLocal(t, ctx, provider, "")
	if agent.Profile() != AgentProfile {
		t.Errorf("an unnamed open landed on profile %q", agent.Profile())
	}
	if want := filepath.Join(data, "browsers", "profiles", AgentProfile); agent.UserDataDir() != want {
		t.Errorf("the agent's profile is at %q, not %q", agent.UserDataDir(), want)
	}
}

func TestReattachIsTheRegistryAndAMissingSessionIsAnError(t *testing.T) {
	needLocalBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	provider := NewLocal(t.TempDir())
	t.Cleanup(provider.Shutdown)
	session := openLocal(t, ctx, provider, "")

	again, err := provider.Reattach(ctx, session.SessionID())
	if err != nil {
		t.Fatalf("reattach: %v", err)
	}
	if again.CDPURL() != session.CDPURL() {
		t.Errorf("the reattached session is at %q, the original at %q",
			again.CDPURL(), session.CDPURL())
	}
	if again.LiveViewURL() != session.LiveViewURL() {
		t.Errorf("the reattached live view is %q", again.LiveViewURL())
	}

	if _, err := provider.Reattach(ctx, "not-a-session"); err == nil {
		t.Error("reattaching to a session that was never opened worked")
	}
	if _, err := provider.Reattach(ctx, ""); err == nil {
		t.Error("reattaching to nothing worked")
	}

	if err := session.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.Reattach(ctx, session.SessionID()); err == nil {
		t.Error("reattaching to a closed session worked")
	}
}

func TestShutdownClosesEverythingTheRegistryHolds(t *testing.T) {
	needLocalBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	provider := NewLocal(t.TempDir())
	t.Cleanup(provider.Shutdown)
	pids := openLocal(t, ctx, provider, "").PIDs()
	provider.Shutdown()
	if provider.Sessions() != 0 {
		t.Errorf("the registry still holds %d sessions", provider.Sessions())
	}
	for _, pid := range pids {
		if alive(pid) {
			t.Errorf("pid %d survived Shutdown", pid)
		}
	}
}

func TestTheEnvironmentChoosesTheLocalBrowser(t *testing.T) {
	t.Setenv(EnvBrowser, "local")
	provider, err := FromEnv()
	if err != nil {
		t.Fatalf("err = %v", err)
	}
	if provider.ID() != "local" {
		t.Errorf("ERRATA_AGENT_BROWSER=local chose %q", provider.ID())
	}

	again, err := FromEnv()
	if err != nil || again != provider {
		t.Error("two calls chose two different local providers")
	}
}

func TestALocalSessionSaysWhereItIs(t *testing.T) {
	session := &LocalSession{display: 107, screen: LocalScreen{1440, 900}}
	details := session.Details()
	if details["display"] != ":107" || details["screen"] != "1440x900" {
		t.Errorf("the record says %v", details)
	}
	plain, err := NewFake().Open(context.Background(), "")
	if err != nil {
		t.Fatal(err)
	}
	if Details(plain) != nil {
		t.Error("a session with nothing of its own added something to the record")
	}
}

func TestTheScreenIsDrawnOnceAndThenKept(t *testing.T) {
	dir := t.TempDir()
	first, err := screenFor(dir)
	if err != nil {
		t.Fatal(err)
	}
	if !isAScreenWeOffer(first) {
		t.Errorf("%s is not one of the screens real people have", first)
	}
	second, err := screenFor(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Errorf("the second reading of the profile said %s, not %s", second, first)
	}
	kept, err := os.ReadFile(filepath.Join(dir, screenFile))
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(kept)) != first.String() {
		t.Errorf("the profile remembers %q", strings.TrimSpace(string(kept)))
	}
}

func TestASizeThatCannotBeReadIsDrawnAgain(t *testing.T) {
	for _, written := range []string{"", "wide", "0x0", "1440", "-1x900"} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, screenFile), []byte(written), 0o600); err != nil {
			t.Fatal(err)
		}
		screen, err := screenFor(dir)
		if err != nil {
			t.Fatal(err)
		}
		if !isAScreenWeOffer(screen) {
			t.Errorf("a profile holding %q opened at %s", written, screen)
		}
	}
}

func TestTheLiveViewHostIsNeverLoopbackByDefault(t *testing.T) {
	t.Setenv(EnvLocalHost, "browser.box.lan")
	if got := LocalHost(); got != "browser.box.lan" {
		t.Errorf("the live view host is %q", got)
	}
	t.Setenv(EnvLocalHost, "")

	if got := LocalHost(); got == "" {
		t.Error("there is no live view host at all")
	}
}

func TestTheNewestPlaywrightChromiumWins(t *testing.T) {
	root := t.TempDir()
	t.Setenv(EnvPlaywrightBrowsers, root)
	t.Setenv(EnvLocalChromium, "")
	noGoogleChrome(t)
	if _, err := ChromiumPath(); err == nil {
		t.Error("an empty browsers directory found a Chromium")
	} else if !strings.Contains(err.Error(), "npx playwright install chromium") {
		t.Errorf("the error does not say what to install: %v", err)
	}
	for _, build := range []struct{ dir, layout string }{
		{"chromium-1120", "chrome-linux"},
		{"chromium-1234", "chrome-linux64"},
	} {
		where := filepath.Join(root, build.dir, build.layout)
		if err := os.MkdirAll(where, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(where, "chrome"), nil, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	found, err := ChromiumPath()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(found, "chromium-1234") {
		t.Errorf("it chose %s", found)
	}

	named := filepath.Join(root, "my-chrome")
	if err := os.WriteFile(named, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvLocalChromium, named)
	if found, err := ChromiumPath(); err != nil || found != named {
		t.Errorf("ERRATA_AGENT_LOCAL_CHROMIUM was not taken: %q %v", found, err)
	}
	t.Setenv(EnvLocalChromium, filepath.Join(root, "nothing-here"))
	if _, err := ChromiumPath(); err == nil {
		t.Error("a Chromium that is not there was accepted")
	}
}

func TestTheDevToolsPortIsReadOffTheFileChromiumWrites(t *testing.T) {
	path := filepath.Join(t.TempDir(), "DevToolsActivePort")
	if err := os.WriteFile(path,
		[]byte("41189\n/devtools/browser/e1158e17-9ff0\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	port, err := readDevToolsPort(path)
	if err != nil || port != 41189 {
		t.Errorf("read %d, %v", port, err)
	}
	if _, err := readDevToolsPort(filepath.Join(t.TempDir(), "nothing")); err == nil {
		t.Error("a file that is not there was read")
	}
}

func isAScreenWeOffer(screen LocalScreen) bool {
	for _, offered := range LocalScreens {
		if offered == screen {
			return true
		}
	}
	return false
}

func alive(pid int) bool {
	if pid <= 0 {
		return false
	}

	for i := 0; i < 20; i++ {
		if err := syscall.Kill(pid, 0); errors.Is(err, syscall.ESRCH) {
			return false
		}
		time.Sleep(50 * time.Millisecond)
	}
	return true
}

func TestASecondSessionOnAProfileIsNotTheFirstOnesTabs(t *testing.T) {
	needLocalBrowser(t)
	needSidecar(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `<!doctype html><title>Page %s</title><h1>%s</h1>`,
			r.URL.Path, r.URL.Path)
	}))
	defer site.Close()

	provider := NewLocal(t.TempDir())
	t.Cleanup(provider.Shutdown)
	one := openLocal(t, ctx, provider, "an-account")

	tools := startSidecar(t, ctx, one)
	if _, err := tools.Call(ctx, "browser_navigate",
		map[string]any{"url": site.URL + "/signed-in"}); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	if _, err := tools.Call(ctx, "browser_tabs",
		map[string]any{"action": "new"}); err != nil {
		t.Fatalf("a second tab: %v", err)
	}
	if _, err := tools.Call(ctx, "browser_navigate",
		map[string]any{"url": site.URL + "/basket"}); err != nil {
		t.Fatalf("navigate: %v", err)
	}
	tools.Close()

	pid := one.chrome.Process.Pid
	if err := one.Close(ctx); err != nil {
		t.Fatalf("the first close did not confirm the browser was gone: %v", err)
	}

	if alive(pid) {
		t.Errorf("Chromium %d is still running after Close returned", pid)
	}
	for _, name := range profileLock {
		if _, err := os.Lstat(filepath.Join(one.UserDataDir(), name)); err == nil {
			t.Errorf("Close left %s behind in the profile", name)
		}
	}
	if held, found := lockHolder(one.UserDataDir()); found {
		t.Errorf("the profile is still claimed by %d", held)
	}

	two := openLocal(t, ctx, provider, "an-account")
	if two.chrome.Process.Pid == pid {
		t.Fatalf("the second session is the first session's Chromium (%d) — the "+
			"launch was handed off", pid)
	}
	if two.CDPURL() == one.CDPURL() {
		t.Errorf("the second session is on the first one's DevTools endpoint %q",
			two.CDPURL())
	}

	again := startSidecar(t, ctx, two)
	for _, when := range []time.Duration{0, 2 * time.Second} {
		time.Sleep(when)
		listed, err := again.Call(ctx, "browser_tabs", map[string]any{"action": "list"})
		if err != nil {
			t.Fatalf("browser_tabs list: %v", err)
		}
		if strings.Count(listed.Text, "\n- ") != 1 {
			t.Errorf("the second session has more than one tab %s after opening:\n%s",
				when, listed.Text)
		}
		for _, inherited := range []string{"/signed-in", "/basket"} {
			if strings.Contains(listed.Text, inherited) {
				t.Errorf("the second session inherited %s:\n%s", inherited, listed.Text)
			}
		}
	}
}

func TestASecondOpenOnTheProfileWaitsForTheFirstToClose(t *testing.T) {
	needLocalBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	provider := NewLocal(t.TempDir())
	t.Cleanup(provider.Shutdown)
	one := openLocal(t, ctx, provider, AgentProfile)
	if behind, waited := one.Waited(); behind != "" || waited != 0 {
		t.Errorf("the first session waited %s behind %q", waited, behind)
	}

	type opened struct {
		session *LocalSession
		err     error
	}
	second := make(chan opened, 1)
	done := make(chan struct{})

	t.Cleanup(func() { <-done })
	go func() {
		defer close(done)
		got, err := provider.Open(ctx, AgentProfile)
		if err != nil {
			second <- opened{err: err}
			return
		}
		second <- opened{session: got.(*LocalSession)}
	}()

	select {
	case got := <-second:
		if got.session != nil {
			got.session.Close(ctx)
		}
		one.Close(ctx)
		t.Fatalf("a second browser opened on the profile while the first held it "+
			"(%v) — Chromium would have handed the launch to the first", got.err)
	case <-time.After(2 * time.Second):
	}

	held := one.SessionID()
	if err := one.Close(ctx); err != nil {
		t.Fatalf("the first close: %v", err)
	}

	var got opened
	select {
	case got = <-second:
	case <-time.After(90 * time.Second):
		t.Fatal("the second open never came back after the first closed")
	}
	if got.err != nil {
		t.Fatalf("the second open, after the first closed: %v", got.err)
	}
	two := got.session
	if two.UserDataDir() != one.UserDataDir() {
		t.Errorf("the second session is on %q, not the profile %q",
			two.UserDataDir(), one.UserDataDir())
	}
	if two.chrome.Process.Pid == one.chrome.Process.Pid {
		t.Error("the second session is the first session's Chromium — the launch was handed off")
	}
	behind, waited := two.Waited()
	if behind != held {
		t.Errorf("the second session says it waited behind %q, not %q", behind, held)
	}
	if waited < 2*time.Second {
		t.Errorf("the second session says it waited %s, and it was held up for at least two seconds", waited)
	}
}

func TestAnOpenThatRunsOutOfTimeWaitingSaysWhatItWasBehind(t *testing.T) {
	needLocalBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()

	provider := NewLocal(t.TempDir())
	t.Cleanup(provider.Shutdown)
	one := openLocal(t, ctx, provider, AgentProfile)

	brief, stop := context.WithTimeout(ctx, 300*time.Millisecond)
	defer stop()
	if _, err := provider.Open(brief, AgentProfile); err == nil {
		t.Fatal("an open with no time left still took the profile")
	} else if !strings.Contains(err.Error(), one.SessionID()) {
		t.Errorf("the failure does not name the session in front: %v", err)
	}

	if one.Closed() {
		t.Error("the waiter's failure closed the session it was waiting for")
	}
}

func displaysIn(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".X11-unix"), 0o700); err != nil {
		t.Fatal(err)
	}
	was := displayTmp
	displayTmp = dir
	t.Cleanup(func() { displayTmp = was })
	return dir
}

func aDeadPID(t *testing.T) int {
	t.Helper()
	cmd := exec.Command("sh", "-c", "exit 0")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	return cmd.Process.Pid
}

func writeXLock(t *testing.T, display, pid int) {
	t.Helper()
	if err := os.WriteFile(displayLock(display),
		[]byte(fmt.Sprintf("%10d\n", pid)), 0o444); err != nil {
		t.Fatal(err)
	}
}

func TestTwoServersNeverGetTheSameDisplay(t *testing.T) {
	displaysIn(t)
	const servers = 12
	claimed := make(chan int, servers)
	start := make(chan struct{})
	for i := 0; i < servers; i++ {
		provider := NewLocal(t.TempDir())
		go func() {
			<-start
			n, err := provider.claimDisplay()
			if err != nil {
				n = 0
			}
			claimed <- n
		}()
	}
	close(start)

	seen := map[int]bool{}
	for i := 0; i < servers; i++ {
		n := <-claimed
		if n == 0 {
			t.Fatal("a server found no free display at all")
		}
		if seen[n] {
			t.Errorf("two servers were both handed display :%d", n)
		}
		if n < FirstDisplay || n >= FirstDisplay+servers {
			t.Errorf("display :%d is outside the %d numbers twelve servers need",
				n, servers)
		}
		seen[n] = true
	}
	for n := range seen {
		raw, err := os.ReadFile(displayClaim(n))
		if err != nil {
			t.Errorf("display :%d was handed out with no claim on it: %v", n, err)
			continue
		}
		if strings.TrimSpace(string(raw)) != fmt.Sprint(os.Getpid()) {
			t.Errorf("the claim on :%d says %q", n, strings.TrimSpace(string(raw)))
		}
	}
}

func TestADisplayWhoseLockNamesADeadProcessIsFree(t *testing.T) {
	displaysIn(t)
	writeXLock(t, FirstDisplay, aDeadPID(t))
	if err := os.WriteFile(displaySocket(FirstDisplay), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	provider := NewLocal(t.TempDir())
	n, err := provider.claimDisplay()
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	if n != FirstDisplay {
		t.Errorf("a display whose X server is long gone was skipped: took :%d", n)
	}

	writeXLock(t, FirstDisplay+1, os.Getpid())
	next, err := NewLocal(t.TempDir()).claimDisplay()
	if err != nil {
		t.Fatalf("the second claim: %v", err)
	}
	if next != FirstDisplay+2 {
		t.Errorf("the second server took :%d, over a claimed display or a live "+
			"X server", next)
	}
}

func TestAClaimLeftByADeadServerIsTakenOver(t *testing.T) {
	displaysIn(t)
	for display, pid := range map[int]int{
		FirstDisplay:     aDeadPID(t),
		FirstDisplay + 1: os.Getpid(),
	} {
		if err := os.WriteFile(displayClaim(display),
			[]byte(fmt.Sprintf("%d\n", pid)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	provider := NewLocal(t.TempDir())
	n, err := provider.claimDisplay()
	if err != nil || n != FirstDisplay {
		t.Fatalf("a claim nobody holds any more blocked :%d: took :%d, %v",
			FirstDisplay, n, err)
	}
	next, err := provider.claimDisplay()
	if err != nil || next != FirstDisplay+2 {
		t.Fatalf("the display a running server claims was taken: :%d, %v", next, err)
	}

	provider.release(n)
	if _, err := os.Stat(displayClaim(n)); err == nil {
		t.Error("release left the claim file behind")
	}
	again, err := NewLocal(t.TempDir()).claimDisplay()
	if err != nil || again != FirstDisplay {
		t.Errorf("a released display was not free: :%d, %v", again, err)
	}
}

func fakeXvfb(t *testing.T, dir string, wonByAnother int) {
	t.Helper()
	bin := t.TempDir()
	script := "#!/bin/sh\n" +
		"n=${1#:}\n" +
		"if [ \"$n\" = \"$FOREIGN_DISPLAY\" ]; then pid=$FOREIGN_PID; else pid=$$; fi\n" +
		"printf '%10d\\n' \"$pid\" > \"$XDIR/.X$n-lock\"\n" +
		": > \"$XDIR/.X11-unix/X$n\"\n" +
		"exec sleep 60\n"
	if err := os.WriteFile(filepath.Join(bin, "Xvfb"), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("XDIR", dir)
	t.Setenv("FOREIGN_DISPLAY", fmt.Sprint(wonByAnother))
	t.Setenv("FOREIGN_PID", fmt.Sprint(os.Getpid()))
}

func TestADisplayAnotherServerWonIsLeftAloneAndTheNextIsTaken(t *testing.T) {
	dir := displaysIn(t)
	fakeXvfb(t, dir, FirstDisplay)

	provider := NewLocal(t.TempDir())
	session := &LocalSession{provider: provider, id: "claim", screen: LocalScreen{800, 600}}
	t.Cleanup(func() {
		_ = session.stop(context.Background())
		provider.release(session.display)
	})
	n, err := provider.claimDisplay()
	if err != nil {
		t.Fatalf("claim: %v", err)
	}
	session.display = n

	if err := session.startXvfb(); err != nil {
		t.Fatalf("startXvfb: %v", err)
	}
	if session.display != FirstDisplay+1 {
		t.Errorf("the session settled on %s, not the display after the one it lost",
			session.Display())
	}
	if !session.ownsDisplay {
		t.Error("the session went on with a display it never proved was its own")
	}
	if pid, locked := xLockHolder(FirstDisplay); !locked || pid != os.Getpid() {
		t.Errorf("the lock on the display it lost says %d, held=%v", pid, locked)
	}
	if _, err := os.Stat(displaySocket(FirstDisplay)); err != nil {
		t.Errorf("the session took away a screen that was not its own: %v", err)
	}
	if _, err := os.Stat(displayClaim(FirstDisplay)); err == nil {
		t.Error("the display it moved off is still claimed")
	}

	if err := session.stop(context.Background()); err != nil {
		t.Fatalf("stop: %v", err)
	}
	if _, err := os.Stat(displayClaim(session.display)); err == nil {
		t.Error("stop left the claim file behind")
	}
	if _, err := os.Stat(displayLock(session.display)); err == nil {
		t.Error("stop left its own X lock behind")
	}
	if _, err := os.Stat(displayLock(FirstDisplay)); err != nil {
		t.Errorf("stop removed another server's X lock: %v", err)
	}
}
