package server

import (
	"strings"
	"testing"

	"errata-agent/internal/embed"
	"errata-agent/internal/model"
)

func TestAMistypedIndexSettingLeavesTheServerUpWithTheIndexOff(t *testing.T) {
	t.Setenv(model.EnvProvider, model.ProviderMock)
	t.Setenv(embed.EnvModel, "gemma-typo")
	t.Setenv(embed.EnvThreads, "two")
	ctx, err := NewContext(Config{DataDir: t.TempDir(), Token: testToken})
	if err != nil {
		t.Fatalf("a mistyped index setting stopped the server: %v", err)
	}
	t.Cleanup(func() { ctx.Close() })
	block, ok := statusOf(t, New(ctx))["vectors"].(map[string]any)
	if !ok {
		t.Fatal("/status says nothing about the semantic index")
	}
	line, _ := block["line"].(string)
	if block["on"] != false || !strings.Contains(line, "gemma-typo") {
		t.Errorf("the vectors block reads %v", block)
	}
}
