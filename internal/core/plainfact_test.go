package core

import (
	"context"
	"regexp"
	"strings"
	"testing"

	"errata-agent/internal/store"
	"errata-agent/internal/vault"
)

func TestAnEmptyVaultFormIsAFactWithNoInstruction(t *testing.T) {
	note := FilledNote(&vault.Request{}, nil)
	if !strings.Contains(note, "submitted the form with nothing in it") {
		t.Errorf("the note does not say what happened: %q", note)
	}
	for _, gone := range []string{"Do not ask", "finish, or go on without it", "again"} {
		if strings.Contains(note, gone) {
			t.Errorf("the note still instructs (%q): %q", gone, note)
		}
	}
}

// A tool result says what happened and never what to do next.
func instructs(text string) string {
	for _, word := range []string{"vault_fill", "request_from_owner", "Type ", "give it",
		"write it", "wait for", "try", "should", "must", "please", "instead"} {
		// A word counts where it starts one, so "try" does not match "entry".
		if regexp.MustCompile(`(^|[^A-Za-z])` + regexp.QuoteMeta(word)).MatchString(text) {
			return word
		}
	}
	return ""
}

func TestAFilledVaultFormIsAFactWithNoInstruction(t *testing.T) {
	note := FilledNote(&vault.Request{Kind: vault.KindCard, Name: "0042"},
		[]string{"cvv"})
	if !strings.Contains(note, "The owner provided the security code") ||
		!strings.Contains(note, "on file under card 0042") {
		t.Errorf("the note does not say what happened: %q", note)
	}
	if word := instructs(note); word != "" {
		t.Errorf("the note tells the model what to do (%q): %q", word, note)
	}
}

func TestAFilledVaultFormQuotesTheNameOfAnAddress(t *testing.T) {
	note := FilledNote(&vault.Request{Kind: vault.KindAddress, Name: "1 Main St"},
		[]string{"line1", "city"})
	if !strings.Contains(note, `on file under address "1 Main St"`) {
		t.Errorf("the note does not name the address it filed: %q", note)
	}
}

func TestTheWorkerCeilingSaysHowManyRunAndNothingMore(t *testing.T) {
	c := loop(t)
	span, err := c.Store.CreateTask("book the four stays", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	c.workers.Add(LiveWorkers)
	defer c.workers.Add(-LiveWorkers)
	_, err = c.Spawn(context.Background(), span.ID, "", "Aviemore", "find the room")
	if err == nil {
		t.Fatal("a worker was spawned past the ceiling")
	}
	if word := instructs(err.Error()); word != "" {
		t.Errorf("the refusal tells the model what to do (%q): %v", word, err)
	}
}

func TestTheReopenBriefIsTheirWordsAndTheSteps(t *testing.T) {
	brief := reopenBrief("the Whitney tickets are for the wrong day", []store.Step{
		{Title: "Book the Whitney", Status: store.StepDone, Summary: "Booked for the 3rd."},
	})
	for _, want := range []string{"the Whitney tickets are for the wrong day",
		"Book the Whitney", "Booked for the 3rd."} {
		if !strings.Contains(brief, want) {
			t.Errorf("the brief does not carry %q:\n%s", want, brief)
		}
	}
	for _, gone := range []string{"Put it right", "beats the record", "ask them rather than"} {
		if strings.Contains(brief, gone) {
			t.Errorf("the harness still instructs (%q):\n%s", gone, brief)
		}
	}
}
