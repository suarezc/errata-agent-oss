package core

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

func TestADayFilesAPersonAndLinksItByName(t *testing.T) {
	c := consolidating(t, "", "")
	mockOf(t, c).Rules = append([]model.MockRule{model.DeskWrites(map[string]string{
		"$DOC": "[[user]] asked [[mika-tanaka]] about the late check-in.",
		"entities/people/mika-tanaka.md": "---\ntitle: Mika Tanaka\nstatus: active\n" +
			"aliases: [mika]\n---\n\nQuotes\n\n[[user]] said, \"Mika at the ryokan speaks " +
			"English\" (said 2026-09-12, event 7).\n\nNow\n\nMika runs the front desk at " +
			"the Kyoto ryokan.",
	})}, mockOf(t, c).Rules...)

	day, err := c.ConsolidateDay(context.Background(), today(c))
	if err != nil {
		t.Fatal(err)
	}
	id := c.Store.ResolveLink("[[mika-tanaka]]")
	mika, err := c.Store.GetStandingDocument(id)
	if err != nil {
		t.Fatalf("the day's link [[mika-tanaka]] resolves to %q: %v", id, err)
	}
	if mika.Kind != store.KindPerson || !strings.Contains(mika.Notes, "event 7") {
		t.Errorf("person = %+v", mika)
	}
	if path := c.Store.StandingPath(mika.ID); path != "entities/people/mika-tanaka.md" {
		t.Errorf("the person is filed at %q", path)
	}
	if c.Store.ResolveLink("mika") != mika.ID {
		t.Errorf("the alias mika does not resolve")
	}
	if !strings.Contains(day.Notes, "[[mika-tanaka]]") {
		t.Errorf("day = %q", day.Notes)
	}
}
