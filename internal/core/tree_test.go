package core

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"

	"errata-agent/internal/store"
)

func memoryGit(t *testing.T, c *Core, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C",
		filepath.Join(c.Store.DataDir(), store.MemoryDir)}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func needsGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on this machine")
	}
}

func TestAHandEditSurvivesTheNextPass(t *testing.T) {
	needsGit(t)
	const written = "The day went quietly."
	c := consolidating(t, written, "Open\n- nothing (2026-09-11)")
	subject, err := c.CreateStanding("Japan trip")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(c.Store.DataDir(), store.MemoryDir, filepath.FromSlash(
		c.Store.StandingPath(subject.ID)))
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	const edit = "The owner booked the ryokan in Kyoto for the 9th."
	if err := os.WriteFile(path, []byte(string(raw)+"\n"+edit+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	date := today(c)
	if _, err := c.ConsolidateDay(context.Background(), date); err != nil {
		t.Fatal(err)
	}
	row, err := c.Store.GetStandingDocument(subject.ID)
	if err != nil || row.Notes != edit {
		t.Fatalf("row notes = %q (%v)", row.Notes, err)
	}
	after, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(after), "\n"+edit+"\n") {
		t.Fatalf("the pass wrote over the edit:\n%s (%v)", after, err)
	}
	clones, err := filepath.Glob(filepath.Join(c.Store.DataDir(), DeskDir, "day-*", "memory",
		filepath.FromSlash(c.Store.StandingPath(subject.ID))))
	if err != nil || len(clones) != 1 {
		t.Fatalf("the desk's copies of the document = %v (%v)", clones, err)
	}
	if cloned, err := os.ReadFile(clones[0]); err != nil || !strings.Contains(string(cloned), edit) {
		t.Errorf("the desk was not handed the edited document:\n%s (%v)", cloned, err)
	}
	events, err := c.Store.EventsOfType(store.EventStandingHandEdited, 10)
	if err != nil || len(events) != 1 || !strings.Contains(string(events[0].Payload), edit) {
		t.Errorf("hand edits = %v (%v)", events, err)
	}
	log := strings.Split(strings.TrimSpace(memoryGit(t, c, "log", "--format=%s")), "\n")
	joined := strings.Join(log, "|")
	if log[0] != "Day "+date ||
		!strings.Contains(joined, "Owner: Japan trip edited by hand|Owner: Japan trip created") {
		t.Errorf("git log = %v, want the day last and the hand edit under the owner's name", log)
	}
}

func TestOwnerEditsDuringAPassAreCommittedUnderTheirOwnNames(t *testing.T) {
	needsGit(t)
	c := loop(t)
	const owners = 6
	subjects := []store.StandingDocument{}
	for i := 0; i < owners; i++ {
		d, err := c.CreateStanding(fmt.Sprintf("Subject %d", i))
		if err != nil {
			t.Fatal(err)
		}
		subjects = append(subjects, d)
	}
	days := []store.StandingDocument{}
	for i := 0; i < owners; i++ {
		d, err := c.Store.CreateStandingDocument(store.StandingInput{
			Title: fmt.Sprintf("2026-09-%02d", 10+i), Kind: store.KindDay, Notes: "first"})
		if err != nil {
			t.Fatal(err)
		}
		days = append(days, d)
	}
	c.commitMemory("Seed")

	var wait sync.WaitGroup
	for i, subject := range subjects {
		wait.Add(1)
		go func(i int, id string) {
			defer wait.Done()
			for round := 0; round < 3; round++ {
				notes := fmt.Sprintf("owner %d round %d", i, round)
				if _, err := c.UpdateStanding(id, store.StandingUpdate{Notes: &notes}); err != nil {
					t.Error(err)
				}
			}
		}(i, subject.ID)
	}
	for round := 0; round < 3; round++ {
		for _, day := range days {
			notes := fmt.Sprintf("pass round %d", round)
			if _, _, err := c.Store.UpdateStandingDocument(day.ID,
				store.StandingUpdate{Notes: &notes}); err != nil {
				t.Fatal(err)
			}
		}
		c.commitMemory(fmt.Sprintf("Day pass %d", round))
	}
	wait.Wait()

	if failed, _ := c.Store.EventsOfType(EventMemoryCommitFailed, 10); len(failed) != 0 {
		t.Fatalf("commits failed: %v", failed)
	}
	subjectPaths := map[string]string{}
	for _, subject := range subjects {
		subjectPaths[c.Store.StandingPath(subject.ID)] = subject.Title
	}
	dayPaths := map[string]bool{}
	for _, day := range days {
		dayPaths[c.Store.StandingPath(day.ID)] = true
	}
	log := memoryGit(t, c, "log", "--name-only", "--format=@%s")
	owned, passes := 0, 0
	for _, entry := range strings.Split(log, "@")[1:] {
		lines := strings.Fields(strings.ReplaceAll(entry, " ", "_"))
		message := strings.ReplaceAll(lines[0], "_", " ")
		files := []string{}
		for _, name := range lines[1:] {
			if name != store.ReadmeFile {
				files = append(files, name)
			}
		}
		sort.Strings(files)
		switch {
		case strings.HasPrefix(message, "Owner: ") && strings.HasSuffix(message, " edited"):
			owned++
			title := strings.TrimSuffix(strings.TrimPrefix(message, "Owner: "), " edited")
			if len(files) != 1 || subjectPaths[files[0]] != title {
				t.Errorf("%q carried %v", message, files)
			}
		case strings.HasPrefix(message, "Day pass"):
			passes++
			for _, name := range files {
				if !dayPaths[name] {
					t.Errorf("%q carried %s, which the pass did not write", message, name)
				}
			}
		}
	}
	if owned != owners*3 || passes != 3 {
		t.Errorf("owner commits = %d, pass commits = %d", owned, passes)
	}
	status := memoryGit(t, c, "status", "--porcelain")
	if strings.TrimSpace(status) != "" {
		t.Errorf("left uncommitted: %s", status)
	}
}

func TestTheOnePagerEventCarriesTheWholePage(t *testing.T) {
	c := loop(t)
	const page = "Where the owner is\n- New York (2026-09-10)"
	c.storeOnePager(store.EventIDs{}, ByRollup, page)
	events, err := c.Store.EventsOfType(EventWriterUpdated, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("events = %v (%v)", events, err)
	}
	if !strings.Contains(string(events[0].Payload), quoted(page)) {
		t.Errorf("the event does not carry the whole page: %s", events[0].Payload)
	}
}
