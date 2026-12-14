package browser

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"errata-agent/internal/mcp"
)

func TestTheFakeRecordsWhatItWasAskedAndClosesOnce(t *testing.T) {
	fake := NewFake()
	fake.Snapshots = []string{"- button \"Place order\" [ref=e4]", "- heading \"Thanks\" [ref=e9]"}
	ctx := context.Background()
	session, err := fake.Open(ctx, "Supplier Portal")
	if err != nil {
		t.Fatal(err)
	}
	tools, err := fake.Tools(ctx, session)
	if err != nil {
		t.Fatal(err)
	}

	offered, err := tools.Tools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(offered) != len(DefaultFakeTools) || offered[0].Name != "browser_navigate" {
		t.Fatalf("tools = %+v", offered)
	}

	args := offered[0].Arguments()
	if len(args) != 1 || args[0].Name != "url" || !args[0].Required {
		t.Errorf("browser_navigate arguments = %+v", args)
	}

	first, err := tools.Call(ctx, "browser_snapshot", nil)
	if err != nil || !strings.Contains(first.Text, "Place order") {
		t.Fatalf("first snapshot = %+v, %v", first, err)
	}
	if _, err := tools.Call(ctx, "browser_navigate",
		map[string]any{"url": "https://example.com"}); err != nil {
		t.Fatal(err)
	}
	second, err := tools.Call(ctx, "browser_snapshot", nil)
	if err != nil || !strings.Contains(second.Text, "Thanks") {
		t.Fatalf("second snapshot = %+v, %v", second, err)
	}

	third, _ := tools.Call(ctx, "browser_snapshot", nil)
	if third.Text != second.Text {
		t.Errorf("the page changed when the script ran out: %q", third.Text)
	}

	png, err := session.Screenshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(png), "\x89PNG") {
		t.Error("the fake's screenshot is not a PNG")
	}
	if err := tools.Close(); err != nil {
		t.Fatal(err)
	}
	if err := session.Close(ctx); err != nil {
		t.Fatal(err)
	}

	recorded := fake.Last()
	if recorded.Profile() != "Supplier Portal" {
		t.Errorf("profile = %q", recorded.Profile())
	}
	want := `browser_navigate {"url":"https://example.com"}`
	if got := recorded.Actions(); len(got) != 1 || got[0] != want {
		t.Errorf("actions = %v, want [%s]", got, want)
	}
	if len(recorded.Calls()) != 4 {
		t.Errorf("calls = %v — the snapshots are recorded too", recorded.Calls())
	}
	if recorded.Shots() != 1 || recorded.Closed() != 1 || recorded.ToolboxesClosed() != 1 {
		t.Errorf("shots = %d, closes = %d, drivers closed = %d",
			recorded.Shots(), recorded.Closed(), recorded.ToolboxesClosed())
	}
}

func TestTheFakeAnswersWhatATestScripts(t *testing.T) {
	fake := NewFake()
	fake.Answer = func(name string, args map[string]any) (mcp.CallResult, error) {
		if name == "browser_click" && args["target"] == "e4" {
			return mcp.CallResult{Text: "there is nothing at e4", IsError: true}, nil
		}
		return mcp.CallResult{Text: "ok"}, nil
	}
	ctx := context.Background()
	session, _ := fake.Open(ctx, "")
	tools, _ := fake.Tools(ctx, session)
	refused, err := tools.Call(ctx, "browser_click", map[string]any{"target": "e4"})
	if err != nil || !refused.IsError || refused.Text != "there is nothing at e4" {
		t.Errorf("result = %+v, %v", refused, err)
	}

	fake.ToolsErr = errors.New("no npx on this box")
	if _, err := fake.Tools(ctx, session); err == nil {
		t.Error("a broken driver started")
	}
}

func TestFromEnvGivesWhatWasAskedForOrRefuses(t *testing.T) {
	for _, c := range []struct {
		name    string
		browser string
		key     string
		want    string
		says    string
	}{
		{name: "unset is the fake", browser: "", want: "fake"},
		{name: "fake is the fake", browser: "fake", want: "fake"},
		{name: "kernel with a key is Kernel", browser: "kernel",
			key: "not-a-real-key", want: "kernel"},
		{name: "KERNEL is the same thing", browser: "  KERNEL  ",
			key: "not-a-real-key", want: "kernel"},
		{name: "kernel with no key refuses", browser: "kernel",
			says: "browser: ERRATA_AGENT_BROWSER=kernel but KERNEL_API_KEY " +
				"is empty — source .env (scripts/serve.sh does) or set " +
				"ERRATA_AGENT_BROWSER=fake"},
		{name: "an unknown browser refuses", browser: "chrome",
			says: `browser: ERRATA_AGENT_BROWSER="chrome" is not local, kernel or fake`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv(EnvBrowser, c.browser)
			t.Setenv(EnvKernelKey, c.key)
			provider, err := FromEnv()
			if c.want == "" {
				if err == nil {
					t.Fatalf("chose %q rather than refusing", provider.ID())
				}
				if err.Error() != c.says {
					t.Errorf("err = %q\n want %q", err.Error(), c.says)
				}
				if provider != nil {
					t.Error("a refusal handed back a browser as well")
				}
				return
			}
			if err != nil {
				t.Fatalf("err = %v", err)
			}
			if provider.ID() != c.want {
				t.Errorf("browser = %q, want %q", provider.ID(), c.want)
			}
		})
	}
}

func TestTheSuiteRunsOnTheFake(t *testing.T) {
	if _, set := os.LookupEnv(EnvBrowser); set {
		t.Fatalf("%s is set in the test environment", EnvBrowser)
	}
	provider, err := FromEnv()
	if err != nil || provider.ID() != "fake" {
		t.Errorf("FromEnv() = %v, %v with the variable unset", provider, err)
	}
}

func TestTheDriverRefusesWithoutACDPEndpointOrNPX(t *testing.T) {
	if _, err := StartPlaywrightMCP(context.Background(), ""); err == nil ||
		!strings.Contains(err.Error(), "CDP") {
		t.Errorf("err = %v with no CDP endpoint", err)
	}
	t.Setenv("PATH", t.TempDir())
	_, err := StartPlaywrightMCP(context.Background(), "ws://127.0.0.1:1/x")
	if err == nil || !strings.Contains(err.Error(), "npx") ||
		!strings.Contains(err.Error(), PlaywrightMCPPackage) {
		t.Errorf("err = %v — it has to name what to install", err)
	}
}

func TestProfileNamesAreMadeSafeForKernel(t *testing.T) {
	cases := map[string]string{
		"Supplier Portal": "supplier-portal",
		"Meta Ads/2026":   "meta-ads2026",
		"  ":              "clean",
		"!!!":             "clean",
	}
	for name, want := range cases {
		if got := sanitiseProfile(name, "clean"); got != want {
			t.Errorf("sanitiseProfile(%q) = %q, want %q", name, got, want)
		}
	}
}
