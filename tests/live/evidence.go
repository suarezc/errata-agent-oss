//go:build live

package live

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

func evidenceDir(t *testing.T) string {
	t.Helper()
	root := strings.TrimSpace(os.Getenv("ERRATA_AGENT_LIVE_RUNS"))
	if root == "" {
		wd, err := os.Getwd()
		if err != nil {
			t.Fatal(err)
		}

		root = filepath.Join(wd, "..", "..", "data", "live-runs")
	}
	name := time.Now().UTC().Format("20060102-150405") + "-" + safeName(t.Name())
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	absolute, err := filepath.Abs(dir)
	if err != nil {
		absolute = dir
	}
	t.Logf("the record of this run is kept at %s", absolute)
	t.Cleanup(func() { t.Logf("the record of this run is at %s", absolute) })
	return dir
}

func safeName(name string) string {
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_':
			b.WriteRune(r)
		default:
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 80 {
		out = out[:80]
	}
	if out == "" {
		return "run"
	}
	return out
}

func needNativeTools(t *testing.T, models *model.Registry) {
	t.Helper()
	if selected := models.Selected(); selected != model.ProviderCodexOAuth {
		t.Skipf("the live tier runs on the owner's ChatGPT plan and this box is on %s — "+
			"run `errata-agent login` first", selected)
	}
}

func logUsage(t *testing.T, usage core.Usage) {
	t.Helper()
	t.Log("---- what it cost, per step ----")
	for _, row := range usage.Steps {
		t.Logf("%-4s %-12s %-10s %2d model, %2d tool, %2d actions, "+
			"%6d in (%d cached), %5d out, %s",
			row.StepID, row.Kind, row.Status, row.ModelCalls,
			row.ToolCalls, row.Actions,
			row.InputTokens, row.CacheReadTokens, row.OutputTokens,
			(time.Duration(row.WallMs) * time.Millisecond).Round(time.Millisecond))
	}
	total := usage.Total
	t.Logf("TOTAL %d model, %d tool, %d actions, %d in (%d cached), %d out, %s",
		total.ModelCalls, total.ToolCalls, total.Actions, total.InputTokens,
		total.CacheReadTokens, total.OutputTokens,
		(time.Duration(total.WallMs) * time.Millisecond).Round(time.Second))
}

func signIn(t *testing.T, run *store.Store) model.Vault {
	t.Helper()
	dir := strings.TrimSpace(os.Getenv("ERRATA_AGENT_DATA"))
	if dir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return vault{run}
		}
		dir = filepath.Join(wd, "..", "..", "data")
	}
	owner, err := store.Open(dir)
	if err != nil {
		t.Logf("no owner data directory at %s (%v) — this run has no sign-in", dir, err)
		return vault{run}
	}
	defer owner.Close()
	secret, found, err := owner.ProviderKeySecret(model.ProviderCodexOAuth)
	if err != nil || !found {
		return vault{run}
	}
	return borrowed{secret: secret, own: vault{run}}
}

type borrowed struct {
	secret string
	own    vault
}

func (b borrowed) Load(integration string) (string, bool) {
	if integration == model.ProviderCodexOAuth {
		return b.secret, true
	}
	return b.own.Load(integration)
}

func (b borrowed) Store(integration, label, secret string) error {
	return b.own.Store(integration, label, secret)
}
