package core

import (
	"fmt"
	"strings"
	"testing"

	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
)

func going() State {
	return State{
		Owner: store.Owner{Name: "Alex Rivera", Timezone: "America/New_York"},
		Ledger: []store.Entry{{
			ID: "b1", Title: "Tell the owner the moment export controls exist",
			Description: "Promised 2026-09-12 22:09 (m41). He declined filing " +
				"feedback twice — do not re-offer.",
			Status: store.EntryInProgress, Carrier: "the loop", Anchor: "m41",
			CreatedAt: "2026-09-02T02:09:00.000Z",
		}, {
			ID: "b2", Title: "Get us a table on the Thursday",
			Status: store.EntryInProgress, Carrier: "s7", TaskID: "t26",
			CreatedAt: "2026-09-03T22:18:00.000Z",
		}},
		Tasks: []TaskState{
			{
				ID: "t15", Goal: "buy two tickets for the Friday showing",
				Status: "open", CreatedAt: "2026-08-30T17:58:00.000Z",
				Steps: []StepState{
					{ID: "s1", Kind: "worker", Title: "Find the showings",
						Status: "done", Summary: "Two showings on the Friday: 7:15 and 9:40."},
					{ID: "s2", Kind: "browser", Title: "Buy the tickets", Status: "pending"},
				},
			},
			{
				ID: "t26", Goal: "find us a table on the Thursday", Status: "open",
				CreatedAt: "2026-09-03T22:18:00.000Z",
				Steps: []StepState{
					{ID: "s7", Kind: "browser", Title: "Look for a table",
						Status: "claimed", Summary: "running"},
				},
			},
		},
		Recent: []ClosedTask{{
			ID: "t12", Goal: "find three apartments under $3,000 in Greenpoint",
			ClosedAt: "2026-09-02T14:02:00.000Z",
			Answer:   "Three that fit: 14 Maple St, 88 Linden Ave and 210 Franklin St.",
			Acts:     7,
		}},
		Standing: []store.StandingDocument{{
			ID: "d1", Title: "New York, October",
			Brief:     "NYC, Oct 10–14, two of us, mid budget, no seafood",
			Notes:     "Dinner at Lucia is booked for the 11th (m41).",
			UpdatedAt: "2026-09-03T12:00:00.000Z",
		}},
		Messages: []ChannelMessage{
			{From: FromAgent, Kind: "closed", TaskID: "t26", Text: "How many of you?",
				At: "2026-09-03T22:20:01.000Z"},
			{From: FromOwner, TaskID: "t26", Text: "two of us",
				At: "2026-09-03T22:22:00.000Z"},
			{From: FromAgent, TaskID: "t26",
				Text: "Book two seats at the Comedy Attic for Thursday 7:30 PM, $86.00 on your Visa ending 4242?",
				At:   "2026-09-03T22:31:02.000Z"},
		},
	}
}

func TestTheHeadIsOnePageOfTheOwnerTheSubjectsAndWhatIsKnown(t *testing.T) {
	state := going()
	state.Preferences = []store.PreferenceFile{{ID: "travel", Text: "**Aisle seats.**"}}
	state.OnePager = "Open\n- the lease is unanswered (t1, 2026-09-11)"
	rendered := LoopState(state)
	order := []string{"<" + prompts.HeadBlock + ">", "## " + prompts.HeadOwner,
		"## " + prompts.HeadSubjects, "- travel\n", "## " + prompts.HeadKnown,
		"- the lease is unanswered", "</" + prompts.HeadBlock + ">"}
	at := -1
	for _, want := range order {
		found := strings.Index(rendered, want)
		if found <= at {
			t.Fatalf("the head does not carry %q after what comes before it:\n%s",
				want, rendered)
		}
		at = found
	}
}

func TestTheHeadCarriesNothingThatChangesUnderIt(t *testing.T) {
	rendered := LoopState(going())
	for _, gone := range []string{
		"<state>", "<item id=", "<wakes>", "<wake id=", "<standing>", "<document id=",
		"<ledger>", "<waiting>", "<tasks>", "<task id=", "<step id=", "<recent>",
		"<thread>", "<message from=", "do not re-offer", "Two showings on the Friday",
		"14 Maple St",

		`id="t15"`, "buy two tickets for the Friday showing",
		"Tell the owner the moment export controls exist",
		"New York, October",
	} {
		if strings.Contains(rendered, gone) {
			t.Errorf("the head carries %q:\n%s", gone, rendered)
		}
	}

	if strings.Contains(rendered, "<memory>") {
		t.Errorf("the head still carries <memory>:\n%s", rendered)
	}

	if !strings.Contains(rendered, "## "+prompts.HeadOwner) {
		t.Errorf("the head does not carry the owner:\n%s", rendered)
	}
}

func TestAnEmptyRecordWritesNoHead(t *testing.T) {
	if rendered := LoopState(State{}); rendered != "" {
		t.Errorf("a record with nothing in it wrote a head:\n%s", rendered)
	}
}

func TestTheCardIsTheProfileAndThePreferenceIndexAndNothingStanding(t *testing.T) {
	state := going()
	state.Preferences = []store.PreferenceFile{
		{ID: "travel", Aliases: []string{"trips", "flights"}},
		{ID: "food-and-drink", Aliases: []string{"food"}},
	}
	var b strings.Builder
	measure := prompts.WriteHead(&b, headOf(state))
	card := b.String()
	for _, want := range []string{"## " + prompts.HeadOwner, "Alex Rivera",
		"## " + prompts.HeadSubjects, "- travel: trips, flights\n", "- food-and-drink: food\n"} {
		if !strings.Contains(card, want) {
			t.Errorf("the card does not carry %q:\n%s", want, card)
		}
	}
	for _, gone := range []string{"New York, October", `"d1"`, "- d1", "Lucia",
		"## " + prompts.HeadKnown} {
		if strings.Contains(card, gone) {
			t.Errorf("the card carries %q:\n%s", gone, card)
		}
	}
	if measure.Page != 0 || measure.Card != measure.Chars {
		t.Errorf("a head with no page measured %+v", measure)
	}
}

func TestAFatIndexLeavesTheCapAloneAndAnOverCapPageIsServedWhole(t *testing.T) {
	c := loop(t)
	for i := 0; i < 200; i++ {
		if _, _, err := c.Store.WritePreferenceFile(store.PreferenceFile{
			ID:      fmt.Sprintf("subject-%d", i),
			Aliases: []string{"one word", "another word", "a third word"},
			Text:    "Inferred.",
		}); err != nil {
			t.Fatal(err)
		}
	}
	lines := []string{}
	for size := 0; size < 9660; {
		line := fmt.Sprintf("- fact %d about the world (t%d)", len(lines), len(lines))
		lines, size = append(lines, line), size+len(line)+1
	}
	page := strings.Join(lines, "\n")
	if _, _, err := c.Store.WriteIndex(store.KindOnePager, page); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	measure := prompts.WriteHead(&b, headOf(mustState(t, c)))
	if !strings.Contains(b.String(), "\n\n"+page+"\n</") || !measure.Over ||
		measure.Page != len([]rune(page)) || !strings.Contains(b.String(), "- subject-199:") {
		t.Errorf("a stored page of %d characters was not served whole: %+v",
			len([]rune(page)), measure)
	}
}
