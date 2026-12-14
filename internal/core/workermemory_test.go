package core

import (
	"strings"
	"testing"

	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func TestAWorkerStartsWithTheMemoryFileThatBestMatchesItsStep(t *testing.T) {
	c := loop(t)
	kyoto, err := c.Store.CreateStandingDocument(store.StandingInput{
		Title: "Kyoto ryokan stay", Brief: "Dec 8–14, one adult.",
		Notes: "Yanagiya quoted ¥98,000 a night with dinner; the owner wants a private bath.",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Store.CreateStandingDocument(store.StandingInput{
		Title: "Denver lap lanes", Notes: "Waterworks Aquatics opens at 8 AM.",
	}); err != nil {
		t.Fatal(err)
	}
	span, err := c.CreateTask("compare ryokan prices in Kyoto", store.Constraints{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.spawnWorker(span, "Quote a Kyoto ryokan", "find one with a private bath")
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()

	turns, err := turnlog.Read(c.Store.DataDir(), step.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	first := ""
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel {
			first = turn.Prompt
			break
		}
	}
	if !strings.Contains(first, `<file id="`+kyoto.ID+`" title="Kyoto ryokan stay"`) {
		t.Fatalf("the worker did not start with the Kyoto file:\n%s", first)
	}
	if !strings.Contains(first, "the owner wants a private bath") {
		t.Errorf("the file did not come whole:\n%s", first)
	}
	if strings.Contains(first, "Waterworks Aquatics") {
		t.Errorf("a second file came whole:\n%s", first)
	}
	events, err := c.Store.EventsOfType(EventWorkerMemory, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 {
		t.Errorf("%d %s events, want 1", len(events), EventWorkerMemory)
	}
}

func firstWorkerPrompt(t *testing.T, c *Core, step store.Step) string {
	t.Helper()
	turns, err := turnlog.Read(c.Store.DataDir(), step.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel {
			return turn.Prompt
		}
	}
	return ""
}

func TestAWorkerWhoseBriefNamesASubjectStartsWithItsFile(t *testing.T) {
	c := loop(t)
	mika, err := c.Store.CreateStandingDocument(store.StandingInput{
		Title: "Mika Tanaka", Kind: store.KindPerson,
		Notes: "Mika runs the front desk at Yanagiya and answers email in English.",
	})
	if err != nil {
		t.Fatal(err)
	}
	span, err := c.CreateTask("sort out the late check-in", store.Constraints{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.spawnWorker(span, "Write the email", "ask Mika Tanaka to hold the room")
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	first := firstWorkerPrompt(t, c, step)
	if !strings.Contains(first, `<file id="`+mika.ID+`" title="Mika Tanaka"`) ||
		!strings.Contains(first, "answers email in English") {
		t.Errorf("the worker did not start with the file its brief names:\n%s", first)
	}
}

func TestAWorkerWhoseStepNamesNoSubjectStartsWithNoMemory(t *testing.T) {
	c := loop(t)
	if _, err := c.Store.CreateStandingDocument(store.StandingInput{
		Title: "Mika Tanaka", Kind: store.KindPerson, Notes: "Mika runs the front desk.",
	}); err != nil {
		t.Fatal(err)
	}
	span, err := c.CreateTask("check the weather", store.Constraints{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	step, err := c.spawnWorker(span, "Look it up", "")
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	if first := firstWorkerPrompt(t, c, step); strings.Contains(first, "<memory>") {
		t.Errorf("the worker was handed memory no word of its step names:\n%s", first)
	}
	if events, _ := c.Store.EventsOfType(EventWorkerMemory, 0); len(events) != 0 {
		t.Errorf("%d %s events, want none", len(events), EventWorkerMemory)
	}
}
