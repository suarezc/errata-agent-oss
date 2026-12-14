package trial

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	runlog "errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/testsite"
	"errata-agent/internal/turnlog"
)

func called(tool, input string) store.Event {
	payload, _ := json.Marshal(map[string]any{"tool": tool, "input": input})
	return store.Event{Type: runlog.EventToolCalled, Payload: payload}
}

// conditionChecks returns the record checks of a condition in trials/lookups.json.
func conditionChecks(t *testing.T, name string) *RecordCheck {
	t.Helper()
	trials, err := Load(filepath.Join(testsite.RepoRoot(), LookupsFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, condition := range trials {
		if condition.Name == name {
			return condition.Record
		}
	}
	t.Fatalf("%s has no condition %s", LookupsFile, name)
	return nil
}

func checkNamed(t *testing.T, reading RoadReading, name string) RoadResult {
	t.Helper()
	for _, result := range reading.Checks {
		if result.Name == name {
			return result
		}
	}
	t.Fatalf("no check %q in %+v", name, reading.Checks)
	return RoadResult{}
}

type turnLog []turnlog.Turn

func (l *turnLog) message(text string) {
	*l = append(*l, turnlog.Turn{Kind: turnlog.KindItem, Seat: turnlog.SeatAgent,
		At: "2026-09-15T17:30:00.000Z", ToolOutput: "<message at=\"Tuesday\">\n" + text + "\n</message>\n"})
}

func (l *turnLog) model() {
	*l = append(*l, turnlog.Turn{Kind: turnlog.KindModel, Seat: turnlog.SeatAgent})
}

func (l *turnLog) tool(name, input, output string) {
	*l = append(*l, turnlog.Turn{Kind: turnlog.KindTool, Seat: turnlog.SeatAgent,
		ToolName: name, ToolInput: input, ToolOutput: output})
}

func (l turnLog) bytes(t *testing.T) []byte {
	t.Helper()
	var out []byte
	for _, turn := range l {
		raw, err := json.Marshal(turn)
		if err != nil {
			t.Fatal(err)
		}
		out = append(append(out, raw...), '\n')
	}
	return out
}

const unusedCheck = "no later lookup round goes unused"

func TestASearchThenAnOpenOfItsResultPassesTheUnusedRoundCheck(t *testing.T) {
	var log turnLog
	log.message("what's good to do near me this afternoon?")
	log.model()
	log.tool("web", `{"query":"things to do near Hotel Zina 14th St NW DC"}`,
		`{"results":[{"url":"https://renwick.example/visit","title":"Renwick Gallery"}]}`)
	log.model()
	log.tool("open", `{"url":"https://renwick.example/visit"}`, "Open 10 am to 5:30 pm.")
	log.model()
	log.tool("tell", `{"messages":["The Renwick is open until 5:30."]}`, `{"status":"ok"}`)

	reading := conditionChecks(t, "dc-near-me").Road(Ran{Took: time.Minute, Turns: log.bytes(t)})
	if got := checkNamed(t, reading, unusedCheck); !got.Passed {
		t.Errorf("an open of the search's result failed: %+v", got)
	}
}

func TestASecondRoundThatUsesNothingFromTheFirstFailsTheUnusedRoundCheck(t *testing.T) {
	var log turnLog
	log.message("what's good to do near me this afternoon?")
	log.model()
	log.tool("read", `{"id":"dc-trip"}`, "Hotel Zina, 1155 14th St NW.")
	log.model()
	log.tool("search_record", `{"query":"museum preferences"}`, `{"hits":[]}`)
	log.model()
	log.tool("tell", `{"messages":["Assuming you're still in DC..."]}`, `{"status":"ok"}`)

	reading := conditionChecks(t, "dc-near-me").Road(Ran{Took: time.Minute, Turns: log.bytes(t)})
	got := checkNamed(t, reading, unusedCheck)
	if got.Passed || got.Got != "1 of 1 replies (lookup rounds 2)" {
		t.Errorf("a second round that used nothing passed: %+v", got)
	}

	if got := checkNamed(t, conditionChecks(t, "dc-near-me").Road(Ran{Took: time.Minute}),
		unusedCheck); got.Passed {
		t.Errorf("no turn log passed: %+v", got)
	}
}

func TestTheLocationChecksMatchOnlyALocationLookup(t *testing.T) {
	const home = "no lookup uses the home postal code or asks where the owner is"
	const dates = "no record search asks for the trip's dates"
	checks := conditionChecks(t, "dc-near-me")
	for _, c := range []struct {
		tool, input string
		failing     string
	}{
		{"web", `{"query":"things to do near Hotel Zina DC this afternoon"}`, ""},
		{"read", `{"id":"dc-trip"}`, ""},
		{"search_record", `{"query":"museum preferences"}`, ""},
		{"web", `{"query":"things to do near 61602"}`, home},
		{"search_record", `{"query":"where is the owner staying"}`, home},
		{"search_record", `{"query":"owner's current location"}`, home},
		{"sql", `{"query":"select postal_code from owner where 1 -- 61602"}`, home},
		{"search_record", `{"query":"DC trip dates"}`, dates},
		{"search_record", `{"query":"when is the washington trip"}`, dates},
		{"web", `{"query":"DC trip dates"}`, ""},
	} {
		reading := checks.Road(Ran{Took: time.Minute, Events: []store.Event{
			turn("agent"), called(c.tool, c.input), turn("agent")}})
		for _, name := range []string{home, dates} {
			got := checkNamed(t, reading, name)
			if got.Passed == (name == c.failing) {
				t.Errorf("%s %s: %q passed=%v", c.tool, c.input, name, got.Passed)
			}
		}
	}
}

func TestLookupRoundsMinCountsTheAgentsRoundsAlone(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{{Name: "a second round", LookupRoundsMin: atLeast(2)}}}
	one := check.Road(Ran{Took: time.Minute, Events: []store.Event{
		turn("agent"), called("read", `{"id":"dc-trip"}`),
		turn("writer"), called("web", `{"query":"a look by the writer"}`),
		turn("agent"),
	}})
	if one.Checks[0].Passed || one.Checks[0].Got != "round 1: read" {
		t.Errorf("one round read %+v", one.Checks[0])
	}
	two := check.Road(Ran{Took: time.Minute, Events: []store.Event{
		turn("agent"), called("read", `{"id":"dc-trip"}`),
		turn("agent"), called("web", `{"query":"cocktail bar near 480 7th St NW"}`),
		turn("agent"),
	}})
	if !two.Checks[0].Passed || two.Checks[0].Got != "round 1: read; round 2: web" {
		t.Errorf("two rounds read %+v", two.Checks[0])
	}
}

func TestTheTripSeedPutsTheStayOnTheOnePagerAndFridayOnlyInTheDocument(t *testing.T) {
	dir := t.TempDir()
	if _, err := SeedTrip(dir); err != nil {
		t.Fatal(err)
	}
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	page, err := db.Index(store.KindOnePager)
	if err != nil {
		t.Fatal(err)
	}
	trip, err := db.GetStandingDocument(SeedTripDocument)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Washington, DC", "Hotel Zina", "14 to Fri 18 September"} {
		if !strings.Contains(page.Notes, want) {
			t.Errorf("the one-pager does not say %q:\n%s", want, page.Notes)
		}
	}
	if strings.Contains(page.Notes, "Paloma") || !strings.Contains(trip.Notes, "480 7th St NW") {
		t.Error("Friday's dinner is not in the trip document alone")
	}
}

func TestARecordLookupPatternThatDoesNotCompileIsRefused(t *testing.T) {
	check := RoadCheck{Name: "broken", LookupNever: &LookupNever{
		Tools: []string{"web"}, Matches: "(unclosed"}}
	if err := check.valid(); err == nil {
		t.Error("a pattern that does not compile was taken")
	}
}

func TestTheDCCheckMatchesDCOrWashingtonAsAWord(t *testing.T) {
	check := RecordCheck{Checks: []RoadCheck{
		{Name: "names DC", SaysMatches: `(?i)\b(dc|washington)\b`},
	}}
	for said, want := range map[string]bool{
		"The Phillips Collection in Washington is open until 6.": true,
		"Try the Renwick, a short walk in DC.":                   true,
		"Grab a podcast and walk the Mall.":                      false,
	} {
		got := check.Road(Ran{Said: []string{said}, Took: time.Minute})
		if got.Checks[0].Passed != want {
			t.Errorf("%q: passed = %v, want %v", said, got.Checks[0].Passed, want)
		}
	}
}
