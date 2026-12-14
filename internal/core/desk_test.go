package core

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"errata-agent/internal/desk"
	"errata-agent/internal/store"
)

var desks atomic.Int64

func atDesk(t *testing.T, c *Core) *desk.Desk {
	t.Helper()
	needsDesk(t)
	c.commitMemory("Before the desk")
	d, err := desk.Open(filepath.Join(c.Store.DataDir(), store.MemoryDir),
		filepath.Join(c.Store.DataDir(), DeskDir), fmt.Sprintf("test-%d", desks.Add(1)))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func ran(t *testing.T, d *desk.Desk, command string) string {
	t.Helper()
	out, err := d.Run(context.Background(), command, 0)
	if err != nil || out.Exit != 0 {
		t.Fatalf("%s: exit %d, %v: %s", command, out.Exit, err, out.Stderr)
	}
	return out.Stdout
}

func TestTheDeskWritesWhatTheWriterChangedInTheClone(t *testing.T) {
	c := consolidating(t, "A day.", "Open")
	writtenDown(t, c, "**Book somewhere with parking.** Said 2026-09-30.")
	date := today(c)
	d := atDesk(t, c)

	ran(t, d, `cat > knowledge/preferences/everyday.md <<'EOF'
---
id: everyday
type: preference
aliases: [everyday, parking]
---

Stated by [[user]]: **book somewhere with parking.**
EOF
mkdir -p knowledge/preferences
cat > knowledge/preferences/breakfast.md <<'EOF'
---
id: breakfast
type: preference
aliases: [breakfast, bagels]
---

Inferred from one order: **offer pastry and bialy places, not only bagels.**
EOF
mkdir -p workstreams timeline/daily
cat > workstreams/lisbon-trip.md <<'EOF'
---
kind: workstream
type: trip
status: active
title: Lisbon trip
aliases: [lisbon-trip]
---

Nothing is booked.
EOF
cat > timeline/daily/`+date+`.md <<'EOF'
09:00 the owner asked about parking; filed into [[everyday]].
EOF
git add -A && git commit -qm 'The day, a breakfast file and the Lisbon trip'`)

	landed := c.landDesk(d, occasion{kind: store.KindDay, title: date, date: date}, nil)

	if len(landed.Skipped) != 0 {
		t.Errorf("skipped %v, want nothing skipped", landed.Skipped)
	}
	if got := fileText(t, c, seededFile); !strings.Contains(got, "book somewhere with parking") ||
		strings.Contains(got, seededProse) {
		t.Errorf("the edited file reads %q, want the writer's text", got)
	}
	if got := fileText(t, c, "breakfast"); !strings.Contains(got, "bialy") {
		t.Errorf("the new file reads %q, want the writer's text", got)
	}
	if len(landed.Created) != 1 {
		t.Fatalf("created %v, want the Lisbon trip", landed.Created)
	}
	id, _, _ := strings.Cut(landed.Created[0], " ")
	trip, err := c.Store.GetStandingDocument(id)
	if err != nil {
		t.Fatal(err)
	}
	if trip.Title != "Lisbon trip" || trip.Type != "trip" || trip.Notes != "Nothing is booked." {
		t.Errorf("the trip is %q %q %q, want what the file said", trip.Title, trip.Type, trip.Notes)
	}
	if !strings.Contains(landed.rollup.Notes, "asked about parking") {
		t.Errorf("the day reads %q, want the writer's file", landed.rollup.Notes)
	}
}

func TestTheDeskRemovesAFileTheWriterDeletedAndMovesOneItRenamed(t *testing.T) {
	c := consolidating(t, "A day.", "Open")
	writtenDown(t, c, "**Book somewhere with parking.**")
	date := today(c)
	d := atDesk(t, c)

	ran(t, d, `git mv knowledge/preferences/everyday.md knowledge/preferences/parking.md &&
sed -i 's/^id: everyday$/id: parking/' knowledge/preferences/parking.md &&
git commit -qam 'Name the file for its subject'`)

	landed := c.landDesk(d, occasion{kind: store.KindDay, title: date, date: date}, nil)

	if got := fileText(t, c, "parking"); !strings.Contains(got, "parking") {
		t.Errorf("the moved file reads %q", got)
	}
	if got := fileText(t, c, seededFile); got != "" {
		t.Errorf("the old file still reads %q", got)
	}
	if len(landed.Removed) != 1 || landed.Removed[0] != seededFile {
		t.Errorf("removed %v, want %s", landed.Removed, seededFile)
	}
}

func TestTheDeskShellReachesNothingButTheDesk(t *testing.T) {
	c := consolidating(t, "A day.", "Open")
	d := atDesk(t, c)
	outside := filepath.Join(c.Store.DataDir(), "outside")

	_, _ = d.Run(context.Background(), "mkdir -p "+filepath.Dir(outside)+" && touch "+outside, 0)
	if _, err := os.Stat(outside); err == nil {
		t.Errorf("the shell wrote %s outside the desk", outside)
	}
	reached, err := d.Run(context.Background(), "exec 3<>/dev/tcp/1.1.1.1/53", 0)
	if err != nil {
		t.Fatal(err)
	}
	if reached.Exit == 0 {
		t.Error("the shell opened a connection to the network")
	}
	if got := ran(t, d, "pwd"); strings.TrimSpace(got) != desk.Mount+"/"+desk.TreeDir {
		t.Errorf("the shell starts in %q", got)
	}
}

func TestAFileTheDeskShellWritesToTmpIsThereOnTheNextCall(t *testing.T) {
	c := consolidating(t, "A day.", "Open")
	d := atDesk(t, c)

	ran(t, d, "echo kept > /tmp/script.py")

	if got := strings.TrimSpace(ran(t, d, "cat /tmp/script.py")); got != "kept" {
		t.Errorf("/tmp/script.py reads %q on the next call", got)
	}
}

func TestTheDeskMergesTwoDocumentsTheWriterFoldedIntoOne(t *testing.T) {
	c := consolidating(t, "A day.", "Open")
	stays, err := c.Store.CreateStandingDocument(store.StandingInput{Title: "Kyoto ryokan stay",
		Notes: "Booked for Dec 8."})
	if err != nil {
		t.Fatal(err)
	}
	goes, err := c.Store.CreateStandingDocument(store.StandingInput{Title: "Ryokan in Kyoto",
		Notes: "It has a private bath."})
	if err != nil {
		t.Fatal(err)
	}
	date := today(c)
	d := atDesk(t, c)

	ran(t, d, `sed -i 's/^aliases: \[kyoto-ryokan-stay\]$/aliases: [kyoto-ryokan-stay, ryokan-in-kyoto]/; s/Booked for Dec 8./Booked for Dec 8. It has a private bath./' workstreams/kyoto-ryokan-stay.md &&
git rm -q workstreams/ryokan-in-kyoto.md && git commit -qam 'Merge the two ryokan documents'`)

	landed := c.landDesk(d, occasion{kind: store.KindDay, title: date, date: date}, nil)

	if len(landed.Deleted) != 1 || landed.Deleted[0] != goes.ID {
		t.Errorf("deleted %v, want %s; skipped %v", landed.Deleted, goes.ID, landed.Skipped)
	}
	if got := c.Store.ResolveLink("[[ryokan-in-kyoto]]"); got != stays.ID {
		t.Errorf("[[ryokan-in-kyoto]] reads %q, want the document that stays", got)
	}
}
