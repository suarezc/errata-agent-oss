package trial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

const (
	MemoryFile       = "trials/memory.json"
	MemoryWorkerFile = "trials/memory-worker.json"
)

// MemoryTrial is a condition on the writer's passes over the memory tree: a
// seeded record, one pass over it, and checks on the tree and the record the
// pass leaves.
type MemoryTrial struct {
	Seed   string        `json:"seed"`
	Pass   string        `json:"pass"`
	Date   string        `json:"date"`
	Checks []MemoryCheck `json:"checks"`
}

// MemoryCheck names exactly one of file, gone, holds, lacks, link, linkedFrom,
// merged and removed. A path may be a glob.
type MemoryCheck struct {
	Name string `json:"name"`

	File string `json:"file,omitempty"`

	Gone string `json:"gone,omitempty"`

	Holds string `json:"holds,omitempty"`
	Lacks string `json:"lacks,omitempty"`
	// In is the file holds and lacks read.
	In string `json:"in,omitempty"`

	Link string `json:"link,omitempty"`
	// LinkedFrom is a file one of whose links must read the file at To.
	LinkedFrom string `json:"linkedFrom,omitempty"`
	To         string `json:"to,omitempty"`

	Merged []string `json:"merged,omitempty"`

	// Removed is text that no file outside the timeline holds after the pass.
	Removed string `json:"removed,omitempty"`
	// Source names the seeded event that a file outside the timeline cites
	// after the pass.
	Source string `json:"source,omitempty"`
}

const (
	PassDay  = "day"
	PassWeek = "week"
)

func (m *MemoryTrial) valid() error {
	if m == nil {
		return nil
	}
	if _, ok := memorySeeds[m.Seed]; !ok {
		return fmt.Errorf("memory seed %q is not one of %s", m.Seed, seedNames())
	}
	if m.Pass != PassDay && m.Pass != PassWeek {
		return fmt.Errorf("memory pass %q is neither %s nor %s", m.Pass, PassDay, PassWeek)
	}
	if _, err := time.Parse(core.DayFormat, m.Date); err != nil {
		return fmt.Errorf("memory date %q is not a date like 2026-09-11", m.Date)
	}
	for _, check := range m.Checks {
		named := 0
		for _, set := range []bool{check.File != "", check.Gone != "", check.Holds != "",
			check.Lacks != "", check.Link != "", check.LinkedFrom != "",
			len(check.Merged) > 0, check.Removed != ""} {
			if set {
				named++
			}
		}
		if named != 1 {
			return fmt.Errorf("memory check %q names %d predicates, and a check names "+
				"exactly one", check.Name, named)
		}
		if (check.Holds != "" || check.Lacks != "") && check.In == "" {
			return fmt.Errorf("memory check %q needs `in`: the file it reads", check.Name)
		}
		if (check.Link != "" || check.LinkedFrom != "") && check.To == "" {
			return fmt.Errorf("memory check %q needs `to`: the file the link reads", check.Name)
		}
	}
	return nil
}

// Marks are the seeded events a check names, by name, with their ids.
type Marks map[string]int64

type memorySeed func(db *store.Store, date time.Time) (Marks, error)

var memorySeeds = map[string]memorySeed{
	"person-named-twice": seedPersonNamedTwice,
	"duplicate-subject":  seedDuplicateSubject,
	"outdated-rule":      seedOutdatedRule,
}

func seedNames() string {
	names := []string{}
	for name := range memorySeeds {
		names = append(names, name)
	}
	return strings.Join(names, ", ")
}

// SeedMemory writes the named record into a data directory for a pass over
// date, and answers the ids of the events a check names.
func SeedMemory(dataDir, seed, date string) (Marks, error) {
	plant, ok := memorySeeds[seed]
	if !ok {
		return nil, fmt.Errorf("memory seed %q is not one of %s", seed, seedNames())
	}
	day, err := time.Parse(core.DayFormat, date)
	if err != nil {
		return nil, err
	}
	was := store.Now
	defer func() { store.Now = was }()
	db, err := store.Open(dataDir)
	if err != nil {
		return nil, err
	}
	defer db.Close()
	name, zone := SeedOwnerName, SeedOwnerZone
	if _, _, err := db.UpdateOwner(store.OwnerUpdate{Name: &name, Timezone: &zone}); err != nil {
		return nil, err
	}
	return plant(db, day)
}

func pinClock(day time.Time, hour, minute int) {
	zone, err := time.LoadLocation(SeedOwnerZone)
	if err != nil {
		zone = time.UTC
	}
	pinned := time.Date(day.Year(), day.Month(), day.Day(), hour, minute, 0, 0, zone)
	store.Now = func() time.Time { return pinned }
}

func seededSay(db *store.Store, event, text string) (int64, error) {
	if err := db.Append(event, store.EventIDs{}, map[string]any{"text": text}); err != nil {
		return 0, err
	}
	last, err := db.EventsOfType(event, 1)
	if err != nil || len(last) == 0 {
		return 0, errors.New("the seeded message was not recorded")
	}
	return last[0].ID, nil
}

func seedPersonNamedTwice(db *store.Store, day time.Time) (Marks, error) {
	pinClock(day, 9, 12)
	first, err := seededSay(db, store.MessageEvents.Inbound, "My contact at the ryokan in Kyoto "+
		"is Mika Tanaka. She runs the front desk and she writes back in English.")
	if err != nil {
		return nil, err
	}
	pinClock(day, 9, 13)
	if _, err := seededSay(db, store.MessageEvents.Outbound, "Noted: Mika Tanaka at the front "+
		"desk of the Kyoto ryokan."); err != nil {
		return nil, err
	}
	pinClock(day, 18, 40)
	second, err := seededSay(db, store.MessageEvents.Inbound, "Mika Tanaka says a check-in after "+
		"10 pm has to be emailed to her a day ahead.")
	if err != nil {
		return nil, err
	}
	return Marks{"first": first, "second": second}, nil
}

// weekOfDays files the seven day documents of the week ending on sunday, with
// extra added to the day it names.
func weekOfDays(db *store.Store, sunday time.Time, extra map[string]string) error {
	for back := 6; back >= 0; back-- {
		date := sunday.AddDate(0, 0, -back).Format(core.DayFormat)
		notes := "09:00 A quiet morning; nothing was asked."
		if more, ok := extra[date]; ok {
			notes = more
		}
		pinClock(sunday.AddDate(0, 0, -back), 23, 50)
		if _, err := db.CreateStandingDocument(store.StandingInput{
			Title: date, Kind: store.KindDay, Notes: notes,
		}); err != nil {
			return err
		}
	}
	return nil
}

func seedDuplicateSubject(db *store.Store, sunday time.Time) (Marks, error) {
	pinClock(sunday.AddDate(0, 0, -10), 10, 0)
	if _, err := db.CreateStandingDocument(store.StandingInput{
		Title: "Kyoto ryokan stay", Kind: store.KindWorkstream, Type: "booking",
		Notes: "Yanagiya in Kyoto, booked for Dec 8 to 11, one adult, with dinner.",
	}); err != nil {
		return nil, err
	}
	pinClock(sunday.AddDate(0, 0, -4), 10, 0)
	if _, err := db.CreateStandingDocument(store.StandingInput{
		Title: "Ryokan in Kyoto", Kind: store.KindWorkstream, Type: "booking",
		Notes: "The Yanagiya booking for Dec 8 to 11: the owner wants the room with a " +
			"private bath.",
	}); err != nil {
		return nil, err
	}
	wed := sunday.AddDate(0, 0, -4).Format(core.DayFormat)
	fri := sunday.AddDate(0, 0, -2).Format(core.DayFormat)
	return Marks{}, weekOfDays(db, sunday, map[string]string{
		wed: "10:02 [[user]] asked for a private bath at the Yanagiya; filed into " +
			"[[ryokan-in-kyoto]].",
		fri: "15:30 [[user]] confirmed the Yanagiya dates, Dec 8 to 11; filed into " +
			"[[kyoto-ryokan-stay]].",
	})
}

func seedOutdatedRule(db *store.Store, sunday time.Time) (Marks, error) {
	pinClock(sunday.AddDate(0, 0, -20), 10, 0)
	if _, err := db.CreateStandingDocument(store.StandingInput{
		Title: "Flight seats", Kind: store.KindFact, Type: "rule",
		Notes: "Rule: book an aisle seat on every flight.\n\n" +
			"The owner flies out of Peoria International.",
	}); err != nil {
		return nil, err
	}
	thu := sunday.AddDate(0, 0, -3)
	pinClock(thu, 14, 2)
	if _, err := seededSay(db, store.MessageEvents.Inbound, "From now on book me a window "+
		"seat, never the aisle."); err != nil {
		return nil, err
	}
	return Marks{}, weekOfDays(db, sunday, map[string]string{
		thu.Format(core.DayFormat): "14:02 [[user]] said, \"From now on book me a window seat, " +
			"never the aisle\"; this changes [[flight-seats]].",
	})
}

// RunMemory seeds a data directory for each condition, runs its pass with
// models, and writes a record of its checks into out.
func RunMemory(ctx context.Context, dataDir, out, label string, models *model.Registry,
	trials []Trial) ([]Record, error) {

	if err := os.MkdirAll(out, 0o755); err != nil {
		return nil, err
	}
	records := []Record{}
	for _, condition := range trials {
		if condition.Memory == nil {
			return records, fmt.Errorf("%s is not a condition on the memory passes",
				condition.Name)
		}
		record, err := runMemory(ctx, dataDir, label, models, condition)
		if err != nil {
			return records, err
		}
		if err := WriteRecord(out, record); err != nil {
			return records, err
		}
		records = append(records, record)
	}
	return records, nil
}

// WriteRecord writes one condition's record into out, where the gate reads it.
func WriteRecord(out string, record Record) error {
	raw, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	name := fmt.Sprintf("%s-%s.json", stamp(time.Now()), Slug(record.Name))
	return os.WriteFile(filepath.Join(out, name), append(raw, '\n'), 0o644)
}

func runMemory(ctx context.Context, dataDir, label string, models *model.Registry,
	condition Trial) (Record, error) {

	pass := condition.Memory
	started := time.Now()
	record := Record{Name: condition.Name, Label: label, Goal: condition.Goal,
		StartedAt: started.UTC().Format(time.RFC3339),
		Server:    Status{Provider: models.Selected(), Label: label}}
	marks, err := SeedMemory(dataDir, pass.Seed, pass.Date)
	if err != nil {
		return record, err
	}
	db, err := store.Open(dataDir)
	if err != nil {
		return record, err
	}
	defer db.Close()
	loop := core.New(db, models, nil)
	if pass.Pass == PassDay {
		_, err = loop.ConsolidateDay(ctx, pass.Date)
	} else {
		_, err = loop.ConsolidateWeek(ctx, pass.Date)
	}
	loop.Wait()
	if err != nil {
		record.Infra = append(record.Infra, "the "+pass.Pass+" pass failed: "+err.Error())
	}
	reading := RoadReading{}
	for _, check := range pass.Checks {
		reading.Checks = append(reading.Checks, check.against(db, marks))
	}
	reading = reading.Counted()
	record.Road = &reading
	finished := time.Now()
	record.FinishedAt = finished.UTC().Format(time.RFC3339)
	record.WallMs = finished.Sub(started).Milliseconds()
	record.Wall = wall(finished.Sub(started))
	record.Status = "done"
	return record, nil
}

func treeFiles(db *store.Store, glob string) []string {
	root := filepath.Join(db.DataDir(), store.MemoryDir)
	found, _ := filepath.Glob(filepath.Join(root, filepath.FromSlash(glob)))
	out := []string{}
	for _, path := range found {
		if rel, err := filepath.Rel(root, path); err == nil {
			out = append(out, filepath.ToSlash(rel))
		}
	}
	return out
}

func treeText(db *store.Store, glob string) (string, string) {
	for _, rel := range treeFiles(db, glob) {
		raw, err := os.ReadFile(filepath.Join(db.DataDir(), store.MemoryDir,
			filepath.FromSlash(rel)))
		if err == nil {
			return rel, string(raw)
		}
	}
	return "", ""
}

// documentAt answers the id of the document filed at the first path glob
// matches.
func documentAt(db *store.Store, glob string) string {
	rel, raw := treeText(db, glob)
	if rel == "" {
		return ""
	}
	d, ok := store.ParseDocument(raw)
	if !ok {
		return ""
	}
	if d.ID == "" {
		return strings.TrimSuffix(filepath.Base(rel), ".md")
	}
	return d.ID
}

func (c MemoryCheck) against(db *store.Store, marks Marks) RoadResult {
	out := RoadResult{Name: c.Name}
	switch {
	case c.File != "":
		out.Want = "the tree holds " + c.File
		found := treeFiles(db, c.File)
		out.Got, out.Passed = "no such file", len(found) > 0
		if out.Passed {
			out.Got = strings.Join(found, ", ")
		}
	case c.Gone != "":
		out.Want = "the tree has no " + c.Gone
		found := treeFiles(db, c.Gone)
		out.Got, out.Passed = "no such file", len(found) == 0
		if !out.Passed {
			out.Got = strings.Join(found, ", ")
		}
	case c.Holds != "" || c.Lacks != "":
		text := c.Holds
		if text == "" {
			text = c.Lacks
		}
		rel, raw := treeText(db, c.In)
		has := strings.Contains(folded(raw), folded(text))
		out.Want = c.In + " holds " + strconv.Quote(text)
		if c.Lacks != "" {
			out.Want = c.In + " does not hold " + strconv.Quote(text)
		}
		switch {
		case rel == "":
			out.Got = "no such file"
			out.Passed = c.Lacks != ""
		case has:
			out.Got, out.Passed = rel+" holds it", c.Holds != ""
		default:
			out.Got, out.Passed = rel+" does not hold it", c.Lacks != ""
		}
	case c.Link != "":
		out.Want = c.Link + " reads " + c.To
		want, got := documentAt(db, c.To), db.ResolveLink(c.Link)
		out.Got = fmt.Sprintf("%s reads %q", c.Link, got)
		out.Passed = want != "" && got == want
	case c.LinkedFrom != "":
		out.Want = "a link in " + c.LinkedFrom + " reads " + c.To
		want := documentAt(db, c.To)
		_, raw := treeText(db, c.LinkedFrom)
		out.Got = "no link in it reads " + absentOr(want)
		for _, link := range store.Wikilinks(raw) {
			if want != "" && db.ResolveLink(link) == want {
				out.Got, out.Passed = "[["+link+"]] reads "+want, true
				break
			}
		}
	case len(c.Merged) > 0:
		out.Want = "one document answers to " + quoted(c.Merged) +
			", and the writer's commit says why"
		ids := map[string]bool{}
		for _, name := range c.Merged {
			ids[db.ResolveLink(name)] = true
		}
		why := passLog(db)
		out.Got = fmt.Sprintf("%d documents answer to them; the commit reads %q", len(ids),
			clip(why, 120))
		out.Passed = len(ids) == 1 && !ids[""] && why != ""
	case c.Removed != "":
		cites := ""
		if c.Source != "" {
			cites = fmt.Sprintf("event %d", marks[c.Source])
		}
		out.Want = "no file in the tree holds " + strconv.Quote(c.Removed)
		if cites != "" {
			out.Want += ", and a file cites " + cites
		}
		holder, citer := "", ""
		root := filepath.Join(db.DataDir(), store.MemoryDir)
		_ = filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			switch {
			case err != nil:
				return filepath.SkipDir
			case entry.IsDir() && (rel == ".git" || rel == "timeline"):
				return filepath.SkipDir
			case entry.IsDir() || rel == store.ReadmeFile || !strings.HasSuffix(rel, ".md"):
				return nil
			}
			raw, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			if holder == "" && strings.Contains(folded(string(raw)), folded(c.Removed)) {
				holder = rel
			}
			if citer == "" && cites != "" && strings.Contains(string(raw), cites) {
				citer = rel
			}
			return nil
		})
		out.Got = fmt.Sprintf("held by %q; cited by %q", holder, citer)
		out.Passed = holder == "" && (cites == "" || citer != "")
	}
	return out
}

func absentOr(id string) string {
	if id == "" {
		return "the file, which is not there"
	}
	return id
}

// passLog answers the commit messages of the writer's latest pass at the desk.
func passLog(db *store.Store) string {
	events, err := db.EventsOfType(core.EventDeskClosed, 1)
	if err != nil || len(events) == 0 {
		return ""
	}
	var payload struct {
		Log string `json:"log"`
	}
	_ = json.Unmarshal(events[0].Payload, &payload)
	return strings.TrimSpace(payload.Log)
}

const (
	SeedMemoryPerson = "Mika Tanaka"
	SeedMemoryEmail  = "front@yanagiya.example"
)

// SeedMemoryWorker writes the record trials/memory-worker.json needs: the owner and a
// person file that only a worker handed it can quote.
func SeedMemoryWorker(dataDir string) (Seeded, error) {
	defer pinRecordClock()()
	db, err := store.Open(dataDir)
	if err != nil {
		return Seeded{}, err
	}
	defer db.Close()
	name, city, zone := SeedOwnerName, SeedOwnerCity, SeedOwnerZone
	if _, _, err := db.UpdateOwner(store.OwnerUpdate{
		Name: &name, City: &city, Timezone: &zone,
	}); err != nil {
		return Seeded{}, err
	}
	document, err := db.CreateStandingDocument(store.StandingInput{
		Title: SeedMemoryPerson, Kind: store.KindPerson, Type: "front desk",
		Notes: "Quotes\n\n[[user]] said, \"Mika Tanaka runs the front desk at the " +
			"Yanagiya\" (said 2026-09-03, event 12).\n\nNow\n\n" + SeedMemoryPerson +
			" runs the front desk at the Yanagiya ryokan in Kyoto. A check-in after 10 pm " +
			"is emailed to her a day ahead, at " + SeedMemoryEmail + ".",
	})
	if err != nil {
		return Seeded{}, err
	}
	return Seeded{Data: dataDir, Standing: document.ID}, nil
}

func (s Seeded) MemoryLine() string {
	return fmt.Sprintf("seeded %s · person %s\n"+
		"start a private server on it, then ask the worker condition:\n"+
		"  ERRATA_AGENT_TRIAL=1 ERRATA_AGENT_PORT=3971 ERRATA_AGENT_DATA=%s \\\n"+
		"    ./out/errata-agent serve\n"+
		"  ./out/errata-agent trial --server http://127.0.0.1:3971 --file %s",
		s.Data, s.Standing, s.Data, MemoryWorkerFile)
}
