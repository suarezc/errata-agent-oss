package core

import (
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

func notesUnder(t *testing.T, c *Core, spanID string) []store.Artifact {
	t.Helper()
	artifacts, err := c.Store.ListArtifacts(spanID)
	if err != nil {
		t.Fatal(err)
	}
	notes := []store.Artifact{}
	for _, artifact := range artifacts {
		if artifact.Kind == store.KindDigest {
			notes = append(notes, artifact)
		}
	}
	return notes
}

func theSpan(t *testing.T, c *Core) store.Task {
	t.Helper()
	spans, err := c.Store.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	if len(spans) != 1 {
		t.Fatalf("%d work orders, want the one", len(spans))
	}
	return spans[0]
}

func TestARunThatTellsAndThenEndsOnWordsSendsTheTellAndNothingElse(t *testing.T) {
	const note = "Answered the menu question; nothing else is open."
	c := loop(t, tellsAndEnds(menuAsk, menuSaid, note)...)
	channel := carries(c, false)

	c.Read(menuAsk)
	c.Wait()

	if said := channel.bodies(); len(said) != 1 || said[0] != menuSaid {
		t.Fatalf("the owner heard %q, want the one `tell` and nothing behind it", said)
	}
	span := theSpan(t, c)

	notes := notesUnder(t, c, span.ID)
	kept := false
	for _, artifact := range notes {
		if strings.TrimSpace(artifact.Body) == note {
			kept = true
		}
	}
	if !kept {
		t.Errorf("the words the run ended on are not on the record: %+v", notes)
	}

	wrote := events(t, c, EventLoopSaid)
	if len(wrote) != 1 || wrote[0]["sent"] != false {
		t.Errorf("%s = %+v, want the one note and nothing sent", EventLoopSaid, wrote)
	}
	if told := events(t, c, runner.EventStepTold); len(told) != 1 {
		t.Errorf("%s = %+v, want the one message", runner.EventStepTold, told)
	}

	answer, err := Answer(c.Store, span.ID)
	if err != nil || answer != menuSaid {
		t.Errorf("the answer = %q (%v), want what went to the phone", answer, err)
	}
}

func TestARunThatTellsNothingSendsNothingAndKeepsItsWords(t *testing.T) {
	const note = "Their site is down, so there is nothing to read out yet."
	c := loop(t, model.MockRule{
		When: menuAsk, Unless: writerMarker, Times: 1, Reply: note,
	})
	channel := carries(c, false)

	c.Read(menuAsk)
	c.Wait()

	if said := channel.bodies(); len(said) != 0 {
		t.Fatalf("the owner heard %q off a run that called no `tell`", said)
	}
	span := theSpan(t, c)
	notes := notesUnder(t, c, span.ID)
	kept := false
	for _, artifact := range notes {
		if strings.TrimSpace(artifact.Body) == note {
			kept = true
		}
	}
	if !kept {
		t.Errorf("the words the run ended on are not on the record: %+v", notes)
	}
	if wrote := events(t, c, EventLoopSaid); len(wrote) != 1 || wrote[0]["sent"] != false {
		t.Errorf("%s = %+v, want the one note and nothing sent", EventLoopSaid, wrote)
	}
	if told := events(t, c, runner.EventStepTold); len(told) != 0 {
		t.Errorf("%s = %+v off a run that made no tell", runner.EventStepTold, told)
	}

	if answer, _ := Answer(c.Store, span.ID); answer != "" {
		t.Errorf("the answer = %q off a run the owner never heard from", answer)
	}
}

func TestAWorkersClosingWordsAreItsDigestAndReachNoPhone(t *testing.T) {
	const ask = "read me the supplier price list"
	const title = "The supplier price list"
	const report = "FW-220 is $12.48 a unit and the page is dated today."
	const toldOwner = "The price list has FW-220 at $12.48 a unit, dated today."
	c := loop(t,
		model.MockRule{
			When: ask, Unless: `name="spawn"`, Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"`+title+`","brief":"read the price list"}`),
		},

		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: ""},

		model.MockRule{When: "<brief>\n" + title, Times: 1, Reply: report},

		telling2(report, toldOwner)[0],
		telling2(report, toldOwner)[1],
	)
	channel := carries(c, false)

	c.Read(ask)
	c.Wait()

	if said := channel.bodies(); len(said) != 1 || said[0] != toldOwner {
		t.Fatalf("the owner heard %q, want the loop's one message", said)
	}
	span := theSpan(t, c)
	steps, err := c.Store.ListSteps(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	hired := store.Step{}
	for _, step := range steps {
		if root, _ := step.Meta[MetaRoot].(bool); !root {
			hired = step
		}
	}
	if hired.ID == "" {
		t.Fatalf("no worker was hired: %+v", steps)
	}
	if hired.Summary != report {
		t.Errorf("the worker's summary = %q, want the words it ended on", hired.Summary)
	}

	digest := false
	for _, artifact := range notesUnder(t, c, span.ID) {
		if artifact.StepID != nil && *artifact.StepID == hired.ID &&
			strings.TrimSpace(artifact.Body) == report {
			digest = true
		}
	}
	if !digest {
		t.Errorf("the worker's words are not on the record as its digest")
	}
}
