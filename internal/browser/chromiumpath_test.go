package browser

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestChromiumIsWhereTheEnvSaysItIs(t *testing.T) {
	dir := t.TempDir()
	chrome := filepath.Join(dir, "chrome")
	if err := os.WriteFile(chrome, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvPlaywrightBrowsers, "")
	t.Setenv(EnvLocalChromium, chrome)
	got, err := ChromiumPath()
	if err != nil {
		t.Fatal(err)
	}
	if got != chrome {
		t.Errorf("ChromiumPath = %q, want what %s names", got, EnvLocalChromium)
	}

	t.Setenv(EnvLocalChromium, filepath.Join(dir, "nothing"))
	if _, err := ChromiumPath(); err == nil {
		t.Error("a Chromium that is not there was accepted")
	} else if !strings.Contains(err.Error(), EnvLocalChromium) {
		t.Errorf("the error does not name the variable: %v", err)
	}
}

func TestChromiumIsFoundWherePlaywrightPutsIt(t *testing.T) {
	root := t.TempDir()
	build := filepath.Join(root, "chromium-1200", "chrome-linux64")
	if err := os.MkdirAll(build, 0o755); err != nil {
		t.Fatal(err)
	}
	chrome := filepath.Join(build, "chrome")
	if err := os.WriteFile(chrome, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv(EnvLocalChromium, "")
	t.Setenv(EnvPlaywrightBrowsers, root)
	noGoogleChrome(t)
	got, err := ChromiumPath()
	if err != nil {
		t.Fatal(err)
	}
	if got != chrome {
		t.Errorf("ChromiumPath = %q, want the one Playwright installed", got)
	}
}

func noGoogleChrome(t *testing.T) {
	kept := GoogleChrome
	GoogleChrome = nil
	t.Cleanup(func() { GoogleChrome = kept })
}

func TestGoogleChromeIsTakenBeforePlaywrights(t *testing.T) {
	dir := t.TempDir()
	google := filepath.Join(dir, "opt", "google", "chrome", "chrome")
	if err := os.MkdirAll(filepath.Dir(google), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(google, nil, 0o755); err != nil {
		t.Fatal(err)
	}
	playwright := filepath.Join(dir, "pw", "chromium-1234", "chrome-linux64")
	if err := os.MkdirAll(playwright, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(playwright, "chrome"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	kept := GoogleChrome
	GoogleChrome = []string{filepath.Join(dir, "absent"), google}
	t.Cleanup(func() { GoogleChrome = kept })
	t.Setenv(EnvLocalChromium, "")
	t.Setenv(EnvPlaywrightBrowsers, filepath.Join(dir, "pw"))
	if got, err := ChromiumPath(); err != nil || got != google {
		t.Fatalf("ChromiumPath = %q, %v; want Google Chrome", got, err)
	}
}
