package core

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const seededFile = "everyday"

const seededProse = "Written down in a test."

func writtenDown(t *testing.T, c *Core, paragraph string) {
	t.Helper()
	file := store.PreferenceFile{ID: seededFile, Text: seededProse}
	if files, err := c.Store.PreferenceFiles(); err == nil {
		for _, existing := range files {
			if existing.ID == seededFile {
				file = existing
			}
		}
	}
	file.Text += "\n\n" + paragraph
	if _, _, err := c.Store.WritePreferenceFile(file); err != nil {
		t.Fatal(err)
	}
}

func fileText(t *testing.T, c *Core, id string) string {
	t.Helper()
	files, err := c.Store.PreferenceFiles()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		if file.ID == id {
			return file.Text
		}
	}
	return ""
}

func spoke(t *testing.T, c *Core, text string) int64 {
	t.Helper()
	id, err := c.Store.AppendID(store.MessageEvents.Inbound, store.EventIDs{},
		map[string]any{"text": text, "channel": "whatsapp"})
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTheConversationWritesNoPreferenceFile(t *testing.T) {
	c := loop(t)
	if _, err := c.Inbound(context.Background(), "whatsapp",
		"make sure there is parking please"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	heard, err := c.Store.EventsOfType(store.MessageEvents.Inbound, 10)
	if err != nil || len(heard) != 1 {
		t.Fatalf("inbound events = %d (%v)", len(heard), err)
	}
	if files, err := c.Store.PreferenceFiles(); err != nil || len(files) != 0 {
		t.Fatalf("files = %+v (%v), want none: the conversation writes none", files, err)
	}
}

// writesFiles is a day pass that writes "A day." and each preference file whole.
func writesFiles(files ...store.PreferenceFile) model.MockRule {
	out := map[string]string{"$DOC": "A day."}
	for _, file := range files {
		out[store.PreferencesDir+"/"+store.PreferencePath(file.ID)] =
			store.RenderPreferenceFile(file)
	}
	return model.DeskWrites(out)
}

// deskRuns is a day pass that writes "A day." and then runs command.
func deskRuns(command string) model.MockRule {
	script, _ := json.Marshal(map[string]string{"command": "mkdir -p \"$(dirname \"$DOC\")\" && " +
		"printf 'A day.\\n' > \"$DOC\"\n" + command})
	return model.MockRule{
		When: model.DeskMarker, Unless: "<call_output",
		Call: model.Calls("bash", string(script)),
		Also: []*model.MockCall{model.Calls("done", "{}")},
	}
}

func dayPass(c *Core) error {
	_, err := c.ConsolidateDay(context.Background(), today(c))
	return err
}

func subject(id, text string) store.PreferenceFile {
	return store.PreferenceFile{ID: id, Text: text}
}

func TestTheDayWritesAFileWholeAndTheRecordKeepsWhatItSaid(t *testing.T) {
	needsDesk(t)
	c := loop(t)
	writtenDown(t, c, "The owner is a US citizen.")
	writtenDown(t, c, "The owner holds US citizenship.")
	writtenDown(t, c, "Prefer parking if possible.")
	spoke(t, c, "Make sure there is parking please")
	rewritten := "Stated explicitly by [[user]] on 2026-09-20:\n\n" +
		"**Book somewhere with parking.** They asked for it by message.\n\n" +
		"The owner is a US citizen."
	c.Models.MockRules = append([]model.MockRule{writesFiles(subject(seededFile, rewritten))},
		c.Models.MockRules...)

	if err := dayPass(c); err != nil {
		t.Fatal(err)
	}

	if got := fileText(t, c, seededFile); got != rewritten {
		t.Errorf("the file reads %q, want what the day wrote, whole", got)
	}
	tended, err := c.Store.EventsOfType(EventPreferencesTended, 10)
	if err != nil || len(tended) != 1 {
		t.Fatalf("tended events = %d (%v)", len(tended), err)
	}
	for _, want := range []string{`"before":1`, `"after":1`, `"files":1`} {
		if !strings.Contains(string(tended[0].Payload), want) {
			t.Errorf("the pass event does not carry %s: %s", want, tended[0].Payload)
		}
	}
	filed, err := c.Store.EventsOfType(EventPreferenceFiled, 10)
	if err != nil || len(filed) != 1 {
		t.Fatalf("filed events = %d (%v)", len(filed), err)
	}
	for _, want := range []string{`"id":"` + seededFile + `"`,
		`"path":"knowledge/preferences/everyday.md"`, "Book somewhere with parking.",
		`"was":"---\nid: everyday`, "The owner holds US citizenship."} {
		if !strings.Contains(string(filed[0].Payload), want) {
			t.Errorf("the filed event does not carry %s: %s", want, filed[0].Payload)
		}
	}
	for _, gone := range []string{EventMemoryForgotten, EventMemoryAdded} {
		if n := len(events(t, c, gone)); n != 0 {
			t.Errorf("%s events = %d, want none: a file is prose", gone, n)
		}
	}
}

func TestAFileTheWriterDeletesIsRemovedAndTheRecordKeepsIt(t *testing.T) {
	needsDesk(t)
	c := loop(t)
	writtenDown(t, c, "The owner is a US citizen.")
	spoke(t, c, "Forget all of it")
	c.Models.MockRules = append([]model.MockRule{
		deskRuns("git rm -q " + store.PreferencesDir + "/" + store.PreferencePath(seededFile)),
	}, c.Models.MockRules...)

	if err := dayPass(c); err != nil {
		t.Fatal(err)
	}
	if files, err := c.Store.PreferenceFiles(); err != nil || len(files) != 0 {
		t.Errorf("files = %+v (%v), want the file removed", files, err)
	}
	removed := events(t, c, EventPreferenceRemoved)
	if len(removed) != 1 || removed[0]["id"] != seededFile ||
		!strings.Contains(fmt.Sprint(removed[0]["text"]), "The owner is a US citizen.") {
		t.Errorf("the removal is not on the record with the file's text: %+v", removed)
	}
}

func TestTheDaySplitsAFileIntoTwo(t *testing.T) {
	needsDesk(t)
	c := loop(t)
	writtenDown(t, c, "Black coffee, no sugar.")
	writtenDown(t, c, "Say I don't know when you do not know.")
	spoke(t, c, "i mean you just said you don't know")
	style := "Stated explicitly by [[user]], after this agent bluffed:\n\n" +
		"**Say I don't know when you do not know.** See [[errata-research-and-receipts]]."
	c.Models.MockRules = append([]model.MockRule{writesFiles(
		subject(seededFile, "Inferred from how [[user]] orders.\n\nBlack coffee, no sugar."),
		subject("errata-communication-style", style),
	)}, c.Models.MockRules...)

	if err := dayPass(c); err != nil {
		t.Fatal(err)
	}
	files, err := c.Store.PreferenceFiles()
	if err != nil || len(files) != 2 {
		t.Fatalf("files = %+v (%v)", files, err)
	}
	if files[0].ID != "errata-communication-style" ||
		files[0].Path != "errata/communication-style.md" || files[0].Text != style {
		t.Errorf("the split-off file = %+v", files[0])
	}
	if strings.Contains(files[1].Text, "Say I don't know") {
		t.Errorf("the rule stayed behind in %s: %q", files[1].ID, files[1].Text)
	}
	tended, err := c.Store.EventsOfType(EventPreferencesTended, 1)
	if err != nil || len(tended) != 1 ||
		!strings.Contains(string(tended[0].Payload), `"files":2`) ||
		!strings.Contains(string(tended[0].Payload), `"after":2`) {
		t.Errorf("tended = %+v (%v)", tended, err)
	}
}

func TestTheFirstFileIsBornFromWhatTheOwnerSaid(t *testing.T) {
	needsDesk(t)
	c := loop(t)
	spoke(t, c, "Not huge on alcohol")
	born := "Stated explicitly by [[user]] on 2026-09-20: **offer a nonalcoholic option.**"
	c.Models.MockRules = append([]model.MockRule{writesFiles(subject("food-and-drink", born))},
		c.Models.MockRules...)

	if err := dayPass(c); err != nil {
		t.Fatal(err)
	}
	if got := fileText(t, c, "food-and-drink"); got != born {
		t.Errorf("the new file reads %q, want the owner's word as a rule", got)
	}
}

func TestAFileThatCannotBeReadIsNamedAndTheRestAreServed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	c := loop(t)
	writtenDown(t, c, "Prefer parking if possible.")
	if _, _, err := c.Store.WritePreferenceFile(store.PreferenceFile{ID: "food-and-drink",
		Text: "Inferred.\n\nOrder coffee black."}); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(c.Store.PreferenceRoot(), "food-and-drink.md")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o600) })
	spoke(t, c, "thanks")

	head := LoopState(mustState(t, c))
	if !strings.Contains(head, "\n- "+seededFile+"\n") {
		t.Errorf("one unreadable file blacked out the preferences:\n%s", head)
	}
	LoopState(mustState(t, c))
	unreadable := events(t, c, store.EventPreferenceUnreadable)
	if len(unreadable) != 1 || unreadable[0]["path"] != "knowledge/preferences/food-and-drink.md" {
		t.Errorf("the unreadable file is not named once: %+v", unreadable)
	}
}

func mustState(t *testing.T, c *Core) State {
	t.Helper()
	state, err := c.State()
	if err != nil {
		t.Fatal(err)
	}
	return state
}

func itoa(id int64) string { return strconv.FormatInt(id, 10) }

func TestTheNightlyDayPassWritesThePreferenceFiles(t *testing.T) {
	c := consolidating(t, "A day.", "Open")
	writtenDown(t, c, "Prefer parking if possible.")
	spoke(t, c, "Make sure there is parking please")
	rewritten := "Stated by [[user]]: **book somewhere with parking.**"
	c.Models.MockRules = append([]model.MockRule{writesFiles(subject(seededFile, rewritten))},
		c.Models.MockRules...)
	spokenOn := today(c)

	c.Tick(context.Background(), time.Now().AddDate(0, 0, 1))
	c.Wait()

	if got := fileText(t, c, seededFile); got != rewritten {
		t.Errorf("the file reads %q, want what the day wrote", got)
	}
	if got := rolledFor(t, c, store.KindDay); len(got) != 1 || got[0] != spokenOn {
		t.Errorf("the day pass ran for %v, want %s", got, spokenOn)
	}
}

const coffeeFile = "Stated explicitly by [[user]]:\n\n> \"black coffee, no sugar, always\"\n\n" +
	"**Order coffee black, no sugar.** They said it on 2026-09-20 while ordering."

func TestTheAgentReadsAPreferenceFileUnderItsSubject(t *testing.T) {
	const asked = "what did I tell you about coffee?"
	c := loop(t,
		model.MockRule{When: asked, Unless: `name="read"`,
			Call: model.Calls(schema.Read, `{"id":"food-and-drink"}`)},
		model.MockRule{When: asked, Reply: "Black, no sugar: your words."})
	spoke(t, c, "black coffee, no sugar, always")
	if _, _, err := c.Store.WritePreferenceFile(store.PreferenceFile{
		ID: "food-and-drink", Aliases: []string{"coffee"}, Text: coffeeFile,
	}); err != nil {
		t.Fatal(err)
	}

	if _, err := c.Inbound(context.Background(), "whatsapp", asked); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	shown := shownOf(t, c)
	if len(shown) == 0 || !strings.Contains(shown[0], "\n- food-and-drink: coffee\n") {
		t.Fatalf("the agent was not shown the subject:\n%v", shown)
	}
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.ChannelPath(c.loopChannel()))
	if err != nil {
		t.Fatal(err)
	}
	read := ""
	for _, turn := range turns {
		if turn.ToolName == schema.Read {
			read = turn.ToolOutput
		}
	}
	for _, want := range []string{`"status":"ok"`, `"kind":"preference"`,
		`> \"black coffee, no sugar, always\"`, "**Order coffee black, no sugar.**"} {
		if !strings.Contains(read, want) {
			t.Errorf("read answered without %q:\n%s", want, read)
		}
	}
}

func TestAWorkerReadsAPreferenceFileUnderItsSubject(t *testing.T) {
	c := loop(t,
		model.MockRule{When: "<worker id=", Times: 1, Reply: "Black, no sugar."},
		model.MockRule{When: "order me a coffee", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Order a coffee","brief":"order the owner's usual coffee"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Ordering."},
		model.MockRule{When: "<brief>\nOrder a coffee", Unless: `"kind":"preference"`, Times: 1,
			Call: model.Calls(schema.Read, `{"id":"food-and-drink"}`)},
		model.MockRule{When: `"kind":"preference"`, Times: 1,
			Reply: "Ordered it black, no sugar."},
	)
	spoke(t, c, "black coffee, no sugar, always")
	if _, _, err := c.Store.WritePreferenceFile(store.PreferenceFile{
		ID: "food-and-drink", Aliases: []string{"coffee"}, Text: coffeeFile,
	}); err != nil {
		t.Fatal(err)
	}
	span, err := c.Store.CreateTask("order me a coffee", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	c.Wait()

	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.StepPath(span.ID, worker.ID))
	if err != nil {
		t.Fatal(err)
	}
	prompt, read := "", ""
	for _, turn := range turns {
		if turn.Kind == turnlog.KindModel && prompt == "" {
			prompt = turn.System + "\n" + turn.Prompt
		}
		if turn.ToolName == schema.Read {
			read = turn.ToolOutput
		}
	}
	for _, want := range []string{prompts.HeadPassage(prompts.HeadSubjects), "\n- food-and-drink: coffee\n"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the worker was not shown %q:\n%s", want, prompt)
		}
	}
	for _, want := range []string{`"status":"ok"`, `"kind":"preference"`,
		`> \"black coffee, no sugar, always\"`, "**Order coffee black, no sugar.**"} {
		if !strings.Contains(read, want) {
			t.Errorf("standing_read answered the worker without %q:\n%s", want, read)
		}
	}
	step, err := c.Store.GetStep(worker.ID)
	if err != nil || !strings.Contains(step.Summary, "black, no sugar") {
		t.Errorf("the worker landed on %+v (%v)", step.Summary, err)
	}
}
