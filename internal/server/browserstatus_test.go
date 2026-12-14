package server

import (
	"testing"

	"errata-agent/internal/runner"
)

func TestStatusSaysWhichBrowserTheServerHas(t *testing.T) {
	c := newClient(t)
	block, ok := statusOf(t, c.server)["browser"].(map[string]any)
	if !ok {
		t.Fatal("/status says nothing about the browser")
	}
	if block["kind"] != "fake" {
		t.Errorf("/status says the browser is %v, want fake", block["kind"])
	}
}

func TestStatusSaysNoneWhenNoBrowserIsConfigured(t *testing.T) {
	c := newClient(t)
	runner.ReportNoBrowser(true)
	t.Cleanup(func() { runner.ReportNoBrowser(false) })
	block, _ := statusOf(t, c.server)["browser"].(map[string]any)
	if block["kind"] != "none" {
		t.Errorf("/status says the browser is %v, want none", block["kind"])
	}
}
