package core

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/turnlog"
)

func TestTheDayPassWritesANotePerSiteItWorkedOn(t *testing.T) {
	needsDesk(t)
	c := loop(t, model.DeskWrites(map[string]string{
		"$DOC": "Three hostels were priced.",
		"../" + SitesDir + "/hostelworld.com.md": "**search, worked.** Search and the date " +
			"picker work; the property pages are a shell, so the published rates come off " +
			"the search results.",
		"../" + SitesDir + "/ticketmaster.com.md": "**search, walled.** Walled at search " +
			"behind a bot check.",
	}))
	aTaskThatFound(t, c, "three hostels in Kyoto",
		"Three, priced off hostelworld.com's search results.")

	if _, err := c.ConsolidateDay(context.Background(), today(c)); err != nil {
		t.Fatal(err)
	}

	notes, err := c.Store.NotesFor("hostelworld.com", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(notes) != 1 {
		t.Fatalf("notes = %+v, want the one about this site", notes)
	}
	if notes[0].By != store.NoteByWriter {
		t.Errorf("the note was written by %q, want the record", notes[0].By)
	}
	if notes[0].TaskType != "search" || notes[0].Outcome != store.NoteWorked {
		t.Errorf("the note = %+v", notes[0])
	}
	if !strings.Contains(notes[0].Body, "date picker") {
		t.Errorf("the note = %q", notes[0].Body)
	}
	if other, _ := c.Store.NotesFor("ticketmaster.com", 0); len(other) != 1 {
		t.Errorf("the second site's note = %+v", other)
	}

	if noted := len(events(t, c, tools.EventSiteNoted)); noted != 2 {
		t.Errorf("site.noted events = %d, want one per site", noted)
	}
}

func TestANoteReachesTheRunWhoseAskNamesItsSite(t *testing.T) {
	const ask = "find three hostels on hostelworld.com for two nights"
	c := loop(t, model.MockRule{
		When:  "You are errata-agent",
		Reply: "Three, priced.",
	})
	if _, err := c.Store.WriteNote(store.NoteInput{
		Host: "hostelworld.com", TaskType: "read", Outcome: store.NoteShell,
		Body: "The property pages come back as a script shell with no prices in them.",
	}); err != nil {
		t.Fatal(err)
	}
	inbound, err := c.Inbound(context.Background(), "whatsapp", ask)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	taskID := inbound.TaskID()

	shown := ""
	for _, turn := range turnsOfStep(t, c, taskID) {
		if strings.Contains(turn, "<notes>") {
			shown = turn
		}
	}
	if shown == "" {
		t.Fatal("the step was not given what this agent knows about the site")
	}
	if !strings.Contains(shown, "hostelworld.com · read · shell") {
		t.Errorf("the block does not carry the note:\n%s", shown)
	}

	if len(events(t, c, runner.EventSiteNotesHanded)) != 1 {
		t.Error("nothing on the record says the notes were handed over")
	}
}

func TestAStepOnAnotherSiteIsHandedNothing(t *testing.T) {
	const ask = "read the RFC and tell me what MUST means"
	c := loop(t, model.MockRule{
		When:  "You are errata-agent",
		Reply: "An absolute requirement.",
	})
	if _, err := c.Store.WriteNote(store.NoteInput{
		Host: "hostelworld.com", TaskType: "read", Outcome: store.NoteShell,
		Body: "The property pages come back as a script shell.",
	}); err != nil {
		t.Fatal(err)
	}
	inbound, err := c.Inbound(context.Background(), "whatsapp", ask)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	for _, turn := range turnsOfStep(t, c, inbound.TaskID()) {
		if strings.Contains(turn, "hostelworld.com") {
			t.Errorf("a step on another site was handed its notes:\n%s", turn)
		}
	}
}

func turnsOfStep(t *testing.T, c *Core, _ string) []string {
	t.Helper()
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.ChannelPath(c.loopChannel()))
	if err != nil {
		t.Fatal(err)
	}
	out := []string{}
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel {
			out = append(out, turn.System+turn.Prompt)
		}
	}
	return out
}

func TestOpeningANewSiteMidStepBringsItsNotesWithThePage(t *testing.T) {
	const ask = "find me a ticket for the show"
	c := loop(t,
		model.MockRule{
			When: "You are errata-agent", Unless: `name="open"`, Times: 1,
			Call: model.Calls("open", `{"url":"https://www.ticketmaster.com/search?q=show"}`),
		},
		model.MockRule{
			When:  `name="open"`,
			Reply: "Walled, and I did not grind on it.",
		},
	)
	if _, err := c.Store.WriteNote(store.NoteInput{
		Host: "ticketmaster.com", TaskType: "search", Outcome: store.NoteWalled,
		Body: "Walled at search behind a bot check. The browser does not get past it.",
	}); err != nil {
		t.Fatal(err)
	}
	inbound, err := c.Inbound(context.Background(), "whatsapp", ask)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	taskID := inbound.TaskID()

	turns := turnsOfStep(t, c, taskID)
	if len(turns) == 0 {
		t.Fatal("the step took no turn")
	}
	if strings.Contains(turns[0], "ticketmaster.com · search · walled") {
		t.Error("a step whose ask names no site began with a site's notes")
	}
	handed := false
	for _, turn := range turns[1:] {
		if strings.Contains(turn, "ticketmaster.com · search · walled") {
			handed = true
		}
	}
	if !handed {
		t.Errorf("opening the site did not bring its notes with the page:\n%s",
			strings.Join(turns, "\n----\n"))
	}
	if len(taskEvents(t, c, taskID, runner.EventSiteNotesHanded)) == 0 {
		t.Error("nothing on the record says they were handed over")
	}
}
