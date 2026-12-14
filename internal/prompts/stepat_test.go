package prompts

import (
	"strings"
	"testing"
)

func TestTheWorkerIsToldWhichShapeAMomentTakes(t *testing.T) {
	prompt := unwrap(AgentSystem())
	for _, want := range []string{
		"`wake` puts a moment on your own clock, with what that moment is for " +
			"in your own words.",
		"When it comes you wake, read those words, and decide then what to do.",
		"One moment is one wake.",
		"Work you can do now needs no wake. Do it in this turn.",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the worker prompt does not say %q", want)
		}
	}
}

func TestTheWorkerSaysWhenAServiceIsToHoldTheTime(t *testing.T) {
	worker := unwrap(AgentSystem())
	const want = "Where a service is to hold the time (a scheduled send, a timer on " +
		"a site), say so, so the owner can say the time is to be ours instead."
	if !strings.Contains(worker, want) {
		t.Errorf("the worker prompt does not say %q", want)
	}
}

func TestTheWorkerPromptSaysWhichTimesAreScheduledAndWhichAreAsked(t *testing.T) {
	prompt := unwrap(AgentSystem())
	for _, want := range []string{
		"Three messages at three times are three wakes.",
		"An hour with no date is the next such hour.",
		`"6am" said in the afternoon is tomorrow. Set the wake. Don't ask.`,

		"An hour that has gone rolls forward.",
		`"At 4pm" at half past five is 4pm tomorrow.`,
		"A moment that names its own day doesn't roll.",
		`Where that day has gone, ask what they meant: "Yesterday at 3".`,
		"Where the ask doesn't pin a time (a morning with no hour, a " +
			"recurrence with no end), ask the owner, and name the hour you are " +
			"otherwise about to assume.",
		"An hour nobody said is a moment nobody asked for.",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the worker prompt does not say %q", want)
		}
	}
}
