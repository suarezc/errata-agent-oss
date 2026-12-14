package browser

import (
	"strings"
	"testing"
)

func TestTheSidecarIsToldWhereItMayWrite(t *testing.T) {
	args := PlaywrightArgs(PlaywrightMCPPackage, "ws://127.0.0.1:9222/devtools/browser/x",
		"/tmp/errata-agent-mcp-test")

	at := -1
	for i, arg := range args {
		if arg == "--output-dir" {
			at = i
		}
	}
	if at < 0 || at+1 >= len(args) {
		t.Fatalf("the sidecar is not told an output directory: %v", args)
	}
	if args[at+1] != "/tmp/errata-agent-mcp-test" {
		t.Errorf("output dir = %q", args[at+1])
	}
	if args[0] != "-y" || args[1] != PlaywrightMCPPackage {
		t.Errorf("the pinned package is not what is run: %v", args)
	}
	if !strings.Contains(strings.Join(args, " "), "--cdp-endpoint ws://") {
		t.Errorf("the browser to attach to is missing: %v", args)
	}
}
