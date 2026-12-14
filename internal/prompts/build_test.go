package prompts

import (
	"strings"
	"testing"
)

func TestTheWorkerIsToldTheContractAndEveryInstrument(t *testing.T) {
	system := AgentSystem()
	for _, want := range []string{
		"## When you're done", "`open`", "`look`", "`spawn`", "`steer`",
		"`wake`", "`tell`", "`ask`",
		"### When to open the browser", "the page's tree",
	} {
		if !strings.Contains(system, want) {
			t.Errorf("the worker prompt does not carry %q", want)
		}
	}

	for _, gone := range []string{"`remember`", "`forget`", "`note`"} {
		if strings.Contains(system, gone) {
			t.Errorf("the prompt still names %q", gone)
		}
	}

	for _, unwanted := range []string{"<tool name=", "<result status=", "<note>"} {
		if strings.Contains(system, unwanted) {
			t.Errorf("the worker prompt still teaches %q", unwanted)
		}
	}
}
