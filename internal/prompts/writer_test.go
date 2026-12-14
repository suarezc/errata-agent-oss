package prompts

import (
	"fmt"
	"strings"
	"testing"
)

const theOnePager = `Accounts and what is shared
- The owner's Google calendar is shared with the agent's account, read and write (t73, a412, 2026-09-05)
- The agent has its own Google account, agent@errata.example (t61)

Standing
- Japan in October, rail passes not yet on sale (d3, t79)`

func TestTheOnePagerIsWrittenWholeOrNotAtAll(t *testing.T) {
	var b strings.Builder
	WriteHead(&b, Page{OnePager: theOnePager})
	prompt := b.String()
	for _, want := range []string{
		"<" + OnePagerBlock + ">", HeadPassage(HeadKnown),
		"The owner's Google calendar is shared with the agent's account",
		"Japan in October, rail passes not yet on sale",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the prompt is not shown %q:\n%s", want, prompt)
		}
	}

	var empty strings.Builder
	WriteHead(&empty, Page{})
	if strings.Contains(empty.String(), "<"+OnePagerBlock) {
		t.Errorf("an empty one-pager wrote a <%s> block anyway:\n%s", OnePagerBlock, empty.String())
	}
}

// The writer is told the one-pager's target and never the cap the head checks.
func TestTheWriterIsToldTheOnePagersTarget(t *testing.T) {
	target := fmt.Sprintf("about %d,%03d words", OnePagerTarget/1000, OnePagerTarget%1000)
	if target != "about 1,200 words" {
		t.Errorf("the target reads %q", target)
	}
	writer := WriterDeskSystem()
	if !strings.Contains(writer, target) {
		t.Errorf("writer-desk.md does not name the target %q", target)
	}
	capped := fmt.Sprintf("%d,%03d", OnePagerCap/1000, OnePagerCap%1000)
	for _, gone := range []string{capped, fmt.Sprint(OnePagerCap)} {
		if strings.Contains(writer, gone) {
			t.Errorf("writer-desk.md names the cap %s", gone)
		}
	}
}

func TestTheOnePagerIsMeasuredInWords(t *testing.T) {
	if n := OnePagerWords(theOnePager); n != 45 {
		t.Errorf("one-pager words = %d, want 45", n)
	}
}

func TestTheWriterIsToldTheFourSectionsAndWhatEachIsReadFrom(t *testing.T) {
	writer := strings.Join(strings.Fields(WriterDeskSystem()), " ")
	for _, want := range []string{
		"under four `## ` headings, in this order: The owner, Where things stand, " +
			"Autonomy and access, How to work with them.",
		"gets one sentence of about 30 words: what it is, when, what is booked and what " +
			"is not, and the next step.",
		"a turn that needs them opens that document from the section's `Read from` line.",
		"A rule for one kind of ask, such as a dish, a venue or a kind of booking, stays " +
			"in its preference file",
		"Each section ends with one line naming what it was read from",
	} {
		if !strings.Contains(writer, want) {
			t.Errorf("writer-desk.md does not say %q", want)
		}
	}
}
