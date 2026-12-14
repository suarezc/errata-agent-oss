package prompts

import (
	"strings"
	"testing"
)

func ownerFacing(t *testing.T) map[string]string {
	t.Helper()
	worker := AgentSystem()
	return map[string]string{"worker": worker}
}

func TestTheWorkerPromptSaysWhatASummaryTheOwnerReadsHasToDo(t *testing.T) {
	worker := unwrap(AgentSystem())
	for _, want := range []string{
		"Done is the thing they asked for existing: in your report, in a file " +
			"you wrote, or on a page. A partial report is not an ending.",
		"Send what they can use the moment you hold it, with one line on what's next.",
		"Write numbers, names, times and prices exactly as the source has " +
			"them.",
		"What you weren't told, you don't know. Say what's missing. Don't fill it in.",
	} {
		if !strings.Contains(worker, want) {
			t.Errorf("the worker prompt does not say %q in:\n%s", want, worker)
		}
	}
}

func TestTheShapeTheLengthAndTheMessagesAreTheModelsOwn(t *testing.T) {
	worker := unwrap(AgentSystem())
	for _, want := range []string{

		"Answer at the size of the decision it serves.",

		"The phone: each entry of a `tell` call is one message, in the " +
			"order given.",

		"Markdown shows as raw marks. A message that is only a link draws a card.",
		"Send a link the owner is to tap as a message of its own.",
	} {
		if !strings.Contains(worker, want) {
			t.Errorf("the worker prompt does not say %q in:\n%s", want, worker)
		}
	}

	for _, gone := range []string{
		"The first line is the answer",
		"Keep the answer short",
		"Do not repeat yourself",
		"no Markdown",
		"Put the links last",
	} {
		if strings.Contains(worker, gone) {
			t.Errorf("the worker prompt still dictates the shape: %q", gone)
		}
	}
}

func TestTheReplyOffersTheNextThingRatherThanDoingIt(t *testing.T) {
	for name, want := range map[string]string{
		"worker": "Do what was asked. Offer the next thing they'll want. Don't do it unasked.",
	} {
		t.Run(name, func(t *testing.T) {
			if prompt := unwrap(ownerFacing(t)[name]); !strings.Contains(prompt, want) {
				t.Errorf("this prompt never offers the next thing:\n%s", prompt)
			}
		})
	}
}

func TestNothingTheOwnerReadsIsFramedAsAReport(t *testing.T) {
	for _, name := range []string{"worker"} {
		t.Run(name, func(t *testing.T) {
			prompt := unwrap(ownerFacing(t)[name])
			for _, want := range []string{
				"Don't name a task, a step or a document by its id in a message.",
				"No summary closers. The last real point is the ending.",
			} {
				if !strings.Contains(prompt, want) {
					t.Errorf("this prompt does not say %q:\n%s", want, prompt)
				}
			}
		})
	}
}

func TestWhatTheOwnerReadsIsInTheirOwnTerms(t *testing.T) {
	for _, name := range []string{"worker"} {
		t.Run(name, func(t *testing.T) {
			prompt := unwrap(ownerFacing(t)[name])
			if !strings.Contains(prompt, "Never restate the question back.") {
				t.Errorf("this prompt does not ask for the owner's own terms:\n%s", prompt)
			}
		})
	}
}
