package core

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

func owned(t *testing.T, rules ...model.MockRule) *Core {
	t.Helper()
	c := loop(t, rules...)
	if _, _, err := c.Store.UpdateOwner(store.OwnerUpdate{
		Name: ptr("Alex Rivera"), Timezone: ptr("America/New_York"),
	}); err != nil {
		t.Fatal(err)
	}
	return c
}

// documentFile is document id's path in the tree and its file as edit leaves it.
func documentFile(t *testing.T, c *Core, id string,
	edit func(*store.StandingDocument)) (string, string) {
	t.Helper()
	row, err := c.Store.GetStandingDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	edit(&row)
	return c.Store.StandingPath(id), store.RenderDocument(row)
}

// editsDocument is a day pass that writes "A day." and document id's file as
// edit leaves it.
func editsDocument(t *testing.T, c *Core, id string,
	edit func(*store.StandingDocument)) model.MockRule {
	t.Helper()
	path, raw := documentFile(t, c, id, edit)
	return model.DeskWrites(map[string]string{"$DOC": "A day.", path: raw})
}

func TestTheDayPassWritesTheOwnerFile(t *testing.T) {
	needsGit(t)
	needsDesk(t)
	const said = "## What he said about himself\n" +
		"- \"I'm a backend engineer\" (said 2026-09-08, task-01M2TES6J0QK7X3N5R9T4V6W1Y)\n" +
		"## Not yet known\n- his partner's name is not yet observed"
	c := owned(t)
	if _, _, err := c.Store.UpdateStandingDocument(store.OwnerID, store.StandingUpdate{
		Notes: ptr("- \"call me Alex\" (said 2026-09-02, t1)"),
	}); err != nil {
		t.Fatal(err)
	}
	c.Models.MockRules = append([]model.MockRule{editsDocument(t, c, store.OwnerID,
		func(d *store.StandingDocument) { d.Notes = said })}, c.Models.MockRules...)

	if _, err := c.ConsolidateDay(context.Background(), today(c)); err != nil {
		t.Fatal(err)
	}
	row, err := c.Store.GetStandingDocument(store.OwnerID)
	if err != nil || row.Notes != said {
		t.Fatalf("the owner row = %q (%v)", row.Notes, err)
	}
	raw, err := os.ReadFile(filepath.Join(c.Store.DataDir(), store.MemoryDir,
		filepath.FromSlash(store.OwnerFile)))
	if err != nil || !strings.Contains(string(raw), said) {
		t.Errorf("%s does not carry what the pass wrote:\n%s (%v)", store.OwnerFile, raw, err)
	}
}

func TestAnEmptyOnePagerNeverBlanksTheStoredPage(t *testing.T) {
	needsDesk(t)
	const before = "Accounts\n- the calendar is shared (t1)"
	c := owned(t, model.DeskWrites(map[string]string{"$DOC": "A day.", OnePagerFile: ""}))
	if _, _, err := c.Store.WriteIndex(store.KindOnePager, before); err != nil {
		t.Fatal(err)
	}
	if _, err := c.ConsolidateDay(context.Background(), today(c)); err != nil {
		t.Fatal(err)
	}
	if c.OnePager() != before {
		t.Errorf("an empty one-pager changed the stored page to %q", c.OnePager())
	}
}

func TestTheDayPassLeavesTheOwnerAPerson(t *testing.T) {
	needsDesk(t)
	c := owned(t)
	c.Models.MockRules = append([]model.MockRule{editsDocument(t, c, store.OwnerID,
		func(d *store.StandingDocument) { d.Kind = store.KindOrganization })},
		c.Models.MockRules...)
	if _, err := c.ConsolidateDay(context.Background(), today(c)); err != nil {
		t.Fatal(err)
	}
	if row, _ := c.Store.GetStandingDocument(store.OwnerID); row.Kind != store.KindPerson {
		t.Errorf("the owner is now %q, want person", row.Kind)
	}
}
