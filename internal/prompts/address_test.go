package prompts

import (
	"strings"
	"testing"
)

func TestTheWorkerIsToldTheAddressCarriesTheAsk(t *testing.T) {
	worker := unwrap(AgentSystem())
	for _, want := range []string{
		"Put the ask in the address. Where a site's links show the shape (a " +
			"search, a date range, a room), go to the address with the values in it.",
		"Use the controls only for what the address can't say.",
	} {
		if !strings.Contains(worker, want) {
			t.Errorf("the worker prompt does not say %q", want)
		}
	}
}

func TestTheWorkerIsToldAHandIsALook(t *testing.T) {
	worker := unwrap(AgentSystem())
	want := "Every hand returns the page, so a hand is also a look. Call `look` after a hand only for what the page didn't show."
	if !strings.Contains(worker, want) {
		t.Errorf("the worker prompt does not say %q", want)
	}
}

func TestTheWorkerIsToldALeadNamesACandidate(t *testing.T) {
	worker := unwrap(AgentSystem())
	for _, want := range []string{
		"A lead names a candidate. A page verifies the figure.",
		"Open a page for a figure you will state as current. Don't open one " +
			"to verify a name the excerpts already agree on.",
	} {
		if !strings.Contains(worker, want) {
			t.Errorf("the worker prompt does not say %q", want)
		}
	}
}

func TestTheWorkerIsToldVerifiedOnceIsVerified(t *testing.T) {
	worker := unwrap(AgentSystem())
	for _, want := range []string{
		"One verification is enough. The figure on the page that sells the " +
			"thing is the answer. A third site is never verification.",
		"A listicle, an aggregator, a roundup is a lead, not a source. " +
			"Where pages disagree, the page that owns the fact wins.",
		`For "the best" or "the nicest", the vendor's own ranking is the answer.`,
	} {
		if !strings.Contains(worker, want) {
			t.Errorf("the worker prompt does not say %q", want)
		}
	}
}
