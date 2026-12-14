package browser

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/testsite"
)

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func aProfile(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "profile")
	writeFile(t, filepath.Join(dir, "Local State"), `{"profile":{}}`)
	writeFile(t, filepath.Join(dir, "Default", "Cookies"), "the owner's cookies")
	writeFile(t, filepath.Join(dir, "Default", "Login Data"), "the owner's logins")
	writeFile(t, filepath.Join(dir, "Default", "Preferences"), `{"profile":{}}`)
	writeFile(t, filepath.Join(dir, "Default", "LocalStorage"), "local storage")
	writeFile(t, filepath.Join(dir, "Default", "IndexedDB",
		"https_example.com_0.indexeddb.leveldb", "000003.log"), "indexed")
	writeFile(t, filepath.Join(dir, "Default", "Cache", "Cache_Data", "data_0"), "cached")
	writeFile(t, filepath.Join(dir, "Default", "Code Cache", "js", "index"), "code")
	writeFile(t, filepath.Join(dir, "Default", "History"), "history")
	if err := os.Symlink("box-4242", filepath.Join(dir, "SingletonLock")); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "Default", "IndexedDB",
		"https_example.com_0.indexeddb.leveldb", "SingletonCookie"), "never")
	return dir
}

func TestACopyTakesTheSignInsAndSiteStateAndLeavesCachesAndLocks(t *testing.T) {
	profile := aProfile(t)
	copied := filepath.Join(t.TempDir(), "copy")
	size, files, err := copyState(profile, copied)
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"Local State", "Default/Cookies", "Default/Login Data",
		"Default/Preferences", "Default/LocalStorage",
		"Default/IndexedDB/https_example.com_0.indexeddb.leveldb/000003.log"} {
		if _, err := os.Stat(filepath.Join(copied, rel)); err != nil {
			t.Errorf("the copy has no %s: %v", rel, err)
		}
	}
	for _, rel := range []string{"Default/Cache", "Default/Code Cache", "Default/History",
		"SingletonLock",
		"Default/IndexedDB/https_example.com_0.indexeddb.leveldb/SingletonCookie"} {
		if _, err := os.Lstat(filepath.Join(copied, rel)); err == nil {
			t.Errorf("the copy holds %s", rel)
		}
	}
	if files != 6 || size == 0 {
		t.Errorf("copyState = %d bytes in %d files, want 6 files", size, files)
	}
}

func TestNothingACopyChangesReachesTheProfile(t *testing.T) {
	profile := aProfile(t)
	copied := filepath.Join(t.TempDir(), "copy")
	if _, _, err := copyState(profile, copied); err != nil {
		t.Fatal(err)
	}
	cookies := filepath.Join(copied, "Default", "Cookies")
	writeFile(t, cookies, "a sign-in made in the copy")
	writeFile(t, filepath.Join(copied, "Default", "IndexedDB",
		"https_example.com_0.indexeddb.leveldb", "000003.log"), "written in the copy")
	writeFile(t, filepath.Join(copied, "Default", "Login Data"), "a password saved in the copy")

	for rel, want := range map[string]string{
		"Default/Cookies":    "the owner's cookies",
		"Default/Login Data": "the owner's logins",
		"Default/IndexedDB/https_example.com_0.indexeddb.leveldb/000003.log": "indexed",
	} {
		got, err := os.ReadFile(filepath.Join(profile, rel))
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != want {
			t.Errorf("the profile's %s is %q after the copy wrote to its own", rel, got)
		}
	}
}

func TestLeftoverCopiesAreRemovedAtStart(t *testing.T) {
	data := t.TempDir()
	for _, id := range []string{"a1", "b2"} {
		writeFile(t, filepath.Join(copiesDir(data), id, "Default", "Cookies"), "left")
	}
	writeFile(t, filepath.Join(data, "browsers", "profiles", AgentProfile, "Default", "Cookies"),
		"the owner's")

	NewLocal(data)

	entries, err := os.ReadDir(copiesDir(data))
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("%d copies were left after the provider started", len(entries))
	}
	if _, err := os.Stat(filepath.Join(data, "browsers", "profiles", AgentProfile,
		"Default", "Cookies")); err != nil {
		t.Errorf("the sweep took the profile too: %v", err)
	}
	if SweepCopies(data) != 0 {
		t.Error("a second sweep found copies")
	}
}

func TestACopyCapIsASettingWithADefaultOfThree(t *testing.T) {
	t.Setenv(EnvCopies, "")
	if Copies() != DefaultCopies || DefaultCopies != 3 {
		t.Errorf("Copies() = %d, want 3", Copies())
	}
	t.Setenv(EnvCopies, "1")
	if Copies() != 1 {
		t.Errorf("Copies() = %d with %s=1", Copies(), EnvCopies)
	}
	t.Setenv(EnvCopies, "0")
	if Copies() != 0 {
		t.Errorf("Copies() = %d with %s=0", Copies(), EnvCopies)
	}
}

func navigate(t *testing.T, ctx context.Context, s *LocalSession, address string) {
	t.Helper()
	page, err := cdpFirstPage(ctx, s.debugBase())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := cdpCall(ctx, page.WebSocketDebuggerURL, "Page.navigate",
		map[string]any{"url": address}); err != nil {
		t.Fatal(err)
	}
}

func cookieNamed(t *testing.T, ctx context.Context, s *LocalSession, name string) (cdpCookie, bool) {
	t.Helper()
	cookies, err := cdpCookies(ctx, s.cdpURL)
	if err != nil {
		t.Fatal(err)
	}
	for _, cookie := range cookies {
		if cookie.Name == name {
			return cookie, true
		}
	}
	return cdpCookie{}, false
}

func siteSessions(t *testing.T, site *httptest.Server) []string {
	t.Helper()
	resp, err := http.Get(site.URL + "/ledger")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var ledger testsite.Ledger
	if err := json.NewDecoder(resp.Body).Decode(&ledger); err != nil {
		t.Fatal(err)
	}
	return ledger.Sessions
}

func TestACopyMadeWhileTheWritableBrowserRunsStartsSignedInOnItsOwnScreen(t *testing.T) {
	needLocalBrowser(t)
	root := filepath.Join(testsite.RepoRoot(), testsite.DefaultFixtures)
	if _, err := os.Stat(root); err != nil {
		t.Skip("the test site's fixtures are not at " + root)
	}
	at := time.Date(2026, 9, 30, 4, 0, 0, 0, time.UTC)
	site := httptest.NewServer(testsite.New(root, func() time.Time { return at }))
	t.Cleanup(site.Close)
	ctx, cancel := context.WithTimeout(context.Background(), 120*time.Second)
	defer cancel()

	data := t.TempDir()
	provider := NewLocal(data)
	t.Cleanup(provider.Shutdown)
	writable := openLocal(t, ctx, provider, AgentProfile)

	navigate(t, ctx, writable, site.URL+"/fixtures/rideshare/")
	deadline := time.Now().Add(20 * time.Second)
	signedIn := cdpCookie{}
	for {
		if cookie, ok := cookieNamed(t, ctx, writable, testsite.SessionCookie); ok {
			signedIn = cookie
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the writable browser never took the test site's session cookie")
		}
		time.Sleep(100 * time.Millisecond)
	}
	remember := cdpCookie{Name: "remember", Value: "tester@errata.example", Domain: "127.0.0.1",
		Path: "/", Expires: float64(time.Now().Add(time.Hour).Unix())}
	if _, err := cdpCall(ctx, writable.cdpURL, "Storage.setCookies",
		map[string]any{"cookies": []any{remember.param()}}); err != nil {
		t.Fatal(err)
	}

	opened, err := provider.OpenCopy(ctx, AgentProfile, 3)
	if err != nil {
		t.Fatalf("the copy would not open while the writable browser ran: %v", err)
	}
	copied := opened.(*LocalSession)
	t.Cleanup(func() { _ = copied.Close(context.Background()) })
	info, _ := copied.Copy()
	t.Logf("copy: from %s, %d bytes in %d files, %d cookies, copied in %dms, open in %dms; "+
		"writable %s %s; copy %s %s",
		info.From, info.Bytes, info.Files, info.Cookies, info.CopyMs, info.Ms, writable.Display(),
		writable.LiveViewURL(), copied.Display(), copied.LiveViewURL())
	if info.From != "state" || info.Cookies < 2 {
		t.Errorf("copy info = %+v, want it made from the kept state with the cookies read over CDP", info)
	}
	if !strings.HasPrefix(copied.UserDataDir(), copiesDir(data)) {
		t.Errorf("the copy is at %s", copied.UserDataDir())
	}
	if copied.Display() == writable.Display() || copied.LiveViewURL() == writable.LiveViewURL() {
		t.Errorf("the copy shares the writable browser's screen: %s %s", copied.Display(),
			copied.LiveViewURL())
	}
	if copied.chrome.Process.Pid == writable.chrome.Process.Pid {
		t.Fatal("the copy is the writable browser's Chromium")
	}

	if cookie, ok := cookieNamed(t, ctx, copied, testsite.SessionCookie); !ok ||
		cookie.Value != signedIn.Value {
		t.Errorf("the copy's session cookie is %+v, want the writable browser's %q",
			cookie, signedIn.Value)
	}
	navigate(t, ctx, copied, site.URL+"/fixtures/rideshare/")
	time.Sleep(time.Second)
	if sessions := siteSessions(t, site); len(sessions) != 1 {
		t.Errorf("the site saw sessions %v: the copy was not signed in as the writable browser", sessions)
	}

	own := cdpCookie{Name: "copy_only", Value: "yes", Domain: "127.0.0.1", Path: "/",
		Expires: float64(time.Now().Add(time.Hour).Unix())}
	if _, err := cdpCall(ctx, copied.cdpURL, "Storage.setCookies",
		map[string]any{"cookies": []any{own.param()}}); err != nil {
		t.Fatal(err)
	}
	dir := copied.UserDataDir()
	if err := copied.Close(ctx); err != nil {
		t.Fatalf("the copy's close: %v", err)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Errorf("the copy's directory %s is still there after it closed", dir)
	}
	if _, ok := cookieNamed(t, ctx, writable, "copy_only"); ok {
		t.Error("a cookie set in the copy reached the writable browser")
	}

	profile := writable.UserDataDir()
	if err := writable.Close(ctx); err != nil {
		t.Fatal(err)
	}
	kept, err := os.ReadFile(filepath.Join(profile, "Default", "Cookies"))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(kept, []byte("copy_only")) {
		t.Error("a cookie set in the copy is in the profile's cookie store")
	}
	if !bytes.Contains(kept, []byte("remember")) {
		t.Error("the writable browser's own cookie is not in the profile's cookie store")
	}
}

func TestACopyMadeWhileNoBrowserRunsIsCopiedOffTheProfile(t *testing.T) {
	needLocalBrowser(t)
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	data := t.TempDir()
	provider := NewLocal(data)
	t.Cleanup(provider.Shutdown)

	opened, err := provider.OpenCopy(ctx, AgentProfile, 1)
	if err != nil {
		t.Fatal(err)
	}
	copied := opened.(*LocalSession)
	t.Cleanup(func() { _ = copied.Close(context.Background()) })
	if info, _ := copied.Copy(); info.From != "profile" {
		t.Errorf("copy info = %+v, want it copied off the profile", info)
	}
	if _, err := provider.OpenCopy(ctx, AgentProfile, 1); err != ErrCopiesFull {
		t.Errorf("a second copy past a cap of one: %v, want ErrCopiesFull", err)
	}
	if err := copied.Close(ctx); err != nil {
		t.Fatal(err)
	}
	again, err := provider.OpenCopy(ctx, AgentProfile, 1)
	if err != nil {
		t.Fatalf("a copy after the first closed: %v", err)
	}
	_ = again.Close(ctx)
}
