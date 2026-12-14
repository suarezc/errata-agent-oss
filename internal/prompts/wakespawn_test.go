package prompts

import (
	"strings"
	"testing"

	promptfiles "errata-agent/prompts"
)

func TestAnUnreadableFireIsNamedAsTheItemShowsItAndStartsAWorker(t *testing.T) {
	item := LoopWatchUnreadable(WatchFire{ID: "wake-1", Kind: "cadence", At: "now",
		Prompt: "Check the refund."}, "The refund posted", "No signed-in view.", "")
	for _, want := range []string{`<` + LoopWakeBlock + ` `, `unreadable="yes"`, "<why>"} {
		if !strings.Contains(item, want) {
			t.Errorf("an unreadable fire no longer carries %q:\n%s", want, item)
		}
	}
	agent := unwrap(promptfiles.Agent)
	for _, want := range []string{
		"the fire arrives as a `<wake>` marked `unreadable=\"yes\"`.",
		"Its `<why>` says what the check could not read.",
		"call `spawn` in that turn. This holds for a plain wake and for a fire " +
			"marked `unreadable=\"yes\"`.",
		"At a wake, tell the owner the work is blocked only when a worker reported " +
			"the block, or a page showed it, after the wake came.",
	} {
		if !strings.Contains(agent, want) {
			t.Errorf("agent.md no longer says %q", want)
		}
	}
}
