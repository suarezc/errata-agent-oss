package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

func loopClient(t *testing.T, rules ...model.MockRule) (*client, *texts) {
	t.Helper()

	c := newClient(t, append([]model.MockRule{
		model.DeskWrites(map[string]string{"$DOC": "A day."})}, rules...)...)
	return c, reachable(t, c, &whatsapp.Channel{
		AccountSID: twilioSID, AuthToken: twilioToken, PublicURL: publicURL,
	})
}

func (c *client) say(text string) map[string]any {
	c.t.Helper()
	var read map[string]any
	c.do(http.MethodPost, "/messages", map[string]any{"text": text}, http.StatusOK, &read)
	return read
}

func (c *client) outbound(t *testing.T) []string {
	t.Helper()
	out := []string{}
	for _, event := range c.channelEvents(t, notify.EventOutbound) {
		body, _ := event["text"].(string)
		out = append(out, body)
	}
	return out
}

func TestAMessageIsAnsweredByTheTurnThatDidTheWork(t *testing.T) {
	c, phone := loopClient(t,
		model.MockRule{
			When: "the closest minigolf", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.SearchRecord, `{"query":"minigolf","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
		},
		telling("the closest minigolf", "Putt Putt on Rata Ave, open until 10pm.")[0],
		telling("the closest minigolf", "Putt Putt on Rata Ave, open until 10pm.")[1])

	c.say("where is the closest minigolf")
	c.core.Wait()

	if said := phone.said(); len(said) != 1 ||
		said[0] != "Putt Putt on Rata Ave, open until 10pm." {
		t.Fatalf("the phone got %q", said)
	}

	if said := c.outbound(t); len(said) != 1 {
		t.Errorf("the record says %d messages went about one message: %q", len(said), said)
	}
}

func TestALongAnswerGoesOutWholeWithItsLinks(t *testing.T) {
	links := []string{
		"https://one.example/a", "https://two.example/b", "https://three.example/c",
		"https://four.example/d", "https://five.example/e", "https://six.example/f",
	}
	var b strings.Builder
	for i, link := range links {
		b.WriteString("Room " + string(rune('A'+i)) + " — $" + strings.Repeat("9", 3) +
			" a night. " + link + "\n\n")
		b.WriteString(strings.Repeat("what the page said about it. ", 14) + "\n\n")
	}
	answer := strings.TrimSpace(b.String())
	if len([]rune(answer)) < 2500 {
		t.Fatalf("the fixture answer is %d characters, which is not the case", len([]rune(answer)))
	}

	c, phone := loopClient(t,
		model.MockRule{
			When: "summarize your findings", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.SearchRecord, `{"query":"rooms","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
		},
		telling("summarize your findings", answer)[0],
		telling("summarize your findings", answer)[1])

	c.say("summarize your findings with pricing and links")
	c.core.Wait()

	if joined := strings.Join(phone.said(), "\n\n"); joined != answer {
		t.Errorf("the phone got %d characters of %d", len([]rune(joined)), len([]rune(answer)))
	}

	carried := map[string]bool{}
	for _, event := range c.channelEvents(t, notify.EventOutbound) {
		raw, _ := json.Marshal(event["links"])
		var these []string
		_ = json.Unmarshal(raw, &these)
		for _, link := range these {
			carried[link] = true
		}
	}
	for _, link := range links {
		if !carried[link] {
			t.Errorf("%s is on no outbound event", link)
		}
	}

	whole := false
	for _, a := range newest(t, c).Artifacts {
		if a.Kind == store.KindAnswer && a.Body == answer {
			whole = true
		}
	}
	if !whole {
		t.Errorf("the record does not hold the whole answer as what was said")
	}
}

func eventAt(t *testing.T, c *client, eventType string) int64 {
	t.Helper()
	all, err := c.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range all {
		if event.Type == eventType {
			return event.ID
		}
	}
	return 0
}

func TestASpanOpensOnTheFirstCallAndClosesOnTheText(t *testing.T) {
	c, _ := loopClient(t,
		model.MockRule{
			When: "what is on at the museum", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.SearchRecord, `{"query":"museum","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
		},
		telling("what is on at the museum", "Two shows this week.")[0],
		telling("what is on at the museum", "Two shows this week.")[1])

	c.say("what is on at the museum")
	c.core.Wait()

	var listing []store.Task
	c.do(http.MethodGet, "/tasks", nil, http.StatusOK, &listing)
	if len(listing) != 1 {
		t.Fatalf("the owner's page lists %d spans", len(listing))
	}
	span := listing[0]
	if span.Goal != "what is on at the museum" {
		t.Errorf("the span's goal is %q, not the message verbatim", span.Goal)
	}
	if span.Status != store.TaskClosed {
		t.Errorf("the span is %s after a turn wrote text with nothing on it", span.Status)
	}
	if opened := firstPayload(t, c, core.EventTaskCreated); opened["by"] != core.ClosedByLoop {
		t.Errorf("task.created is %v", opened)
	}
}

func firstPayload(t *testing.T, c *client, eventType string) map[string]any {
	t.Helper()
	found := c.channelEvents(t, eventType)
	if len(found) == 0 {
		t.Fatalf("nothing on the record is a %s", eventType)
	}
	return found[0]
}

func TestTheOnlyUserTurnsAreTheOwnersOwn(t *testing.T) {
	c, _ := loopClient(t,
		model.MockRule{When: "what is on the order page", Times: 3,
			Call: model.Calls(schema.SearchRecord,
				`{"query":"the order page","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`)},
		model.MockRule{When: "what is on the order page", Times: 1,
			Reply: "FW-220 at $12.48 a unit."},
		model.MockRule{When: "and the delivery", Reply: "Portland, Thursday."})

	c.say("what is on the order page")
	c.core.Wait()
	c.say("and the delivery")
	c.core.Wait()

	turns := readLoopTurns(t, c)
	if len(turns) < 5 {
		t.Fatalf("model turns = %d, want the three calls and the two endings", len(turns))
	}
	users := regexp.MustCompile(`(?s)<user[^>]*>(.*?)</user>`)
	for _, turn := range turns {
		if strings.Contains(turn.Prompt, "<meter") {
			t.Errorf("turn %d carries a meter:\n%s", turn.N, turn.Prompt)
		}
		for _, block := range users.FindAllStringSubmatch(turn.Prompt, -1) {
			said := strings.TrimSpace(block[1])
			if strings.Contains(said, "<message") || strings.Contains(said, "<happened") ||
				strings.Contains(said, "<notes") || strings.Contains(said, "<state") ||
				strings.Contains(said, "<now") {
				continue
			}
			t.Errorf("turn %d was handed a user turn nobody sent:\n%s", turn.N, said)
		}
	}
}

func TestARunThatEndsWithNothingAfterATellSaysNothingMore(t *testing.T) {
	const asking = "What is the 6-digit code the site just texted you?"
	c, phone := loopClient(t,
		model.MockRule{
			When: "sign me in", Unless: `"sent":[{"n":1`, Times: 1,
			Call: model.Calls(schema.TellTool, `{"messages":[{"text":"`+asking+
				`","attach":null}]}`),
		},

		model.MockRule{When: "sign me in", Times: 1, Reply: ""},
		telling("246810", "Signed in.")[0],
		telling("246810", "Signed in.")[1])

	c.say("sign me in")
	c.core.Wait()

	if said := c.outbound(t); len(said) != 1 || !strings.Contains(said[0], asking) {
		t.Fatalf("the owner heard %+v", said)
	}
	if len(phone.said()) != 1 {
		t.Errorf("the phone was given %+v", phone.said())
	}

	if said := c.channelEvents(t, core.EventLoopSaid); len(said) != 0 {
		t.Errorf("%s = %v off an ending that said nothing", core.EventLoopSaid, said)
	}
	thread := newest(t, c)
	for _, a := range thread.Artifacts {
		if a.Kind == store.KindAnswer && strings.TrimSpace(a.Body) == "" {
			t.Errorf("an empty answer was stored: %+v", a)
		}
	}

	if failed := c.channelEvents(t, runner.EventRequestFailed); len(failed) != 0 {
		t.Errorf("%s = %v", runner.EventRequestFailed, failed)
	}

	c.say("246810")
	c.core.Wait()
	if said := c.outbound(t); len(said) != 2 || said[1] != "Signed in." {
		t.Errorf("the owner heard %+v", said)
	}
}

func TestATellThatAsksIsOnTheRecordAndBindsNothing(t *testing.T) {
	const asking = "I need the size of the party before I book."
	c, _ := loopClient(t,
		model.MockRule{
			When: "book me a table", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.TellTool, `{"messages":[{"text":"`+asking+
				`","attach":null}]}`),
		},
		model.MockRule{When: "book me a table", Times: 1, Reply: "Waiting on that."},
		telling("four of us", "Booked for four at 7.")[0],
		telling("four of us", "Booked for four at 7.")[1])

	c.say("book me a table")
	c.core.Wait()

	said := c.outbound(t)
	if len(said) == 0 || said[0] != asking {
		t.Fatalf("what went to the phone = %v", said)
	}
	for _, gone := range []string{"question.asked", "question.answered", "worker.asked"} {
		if stamped := c.channelEvents(t, gone); len(stamped) != 0 {
			t.Errorf("%s = %v — the harness stamped an ask", gone, stamped)
		}
	}

	c.say("four of us")
	c.core.Wait()
	if last := c.outbound(t); len(last) == 0 || last[len(last)-1] != "Booked for four at 7." {
		t.Errorf("the second message was answered with %q", last)
	}
}

func offeredOn(t *testing.T, c *client, mark, unless string) map[string]bool {
	t.Helper()
	provider, err := c.server.Context().Models.Get(model.ProviderMock)
	if err != nil {
		t.Fatal(err)
	}
	mock, ok := provider.(*model.MockProvider)
	if !ok {
		t.Fatal("this server is not on the mock")
	}
	held := map[string]bool{}
	for _, asked := range mock.Asked() {
		prompt := model.MockPrompt(asked)
		if !strings.Contains(prompt, "You are errata-agent.") ||
			!strings.Contains(prompt, mark) ||
			(unless != "" && strings.Contains(prompt, unless)) {
			continue
		}
		held = map[string]bool{}
		for _, def := range asked.Tools {
			held[def.Name] = true
		}
	}
	return held
}

func askedOf(t *testing.T, c *client) []model.ModelInput {
	t.Helper()
	provider, err := c.server.Context().Models.Get(model.ProviderMock)
	if err != nil {
		t.Fatal(err)
	}
	mock, ok := provider.(*model.MockProvider)
	if !ok {
		t.Fatal("this server is not on the mock")
	}
	return mock.Asked()
}

func waitUntil(t *testing.T, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitPatience)
	for time.Now().Before(deadline) {
		if ok() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("timed out waiting for the loop")
}

func TestAMessageDuringAHandIsTheNextItem(t *testing.T) {
	holding := make(chan struct{})
	c, _ := loopClient(t,
		model.MockRule{
			When: "find me a hotel", Unless: "<call_output>", Times: 1,
			Hold: holding,
			Call: model.Calls(schema.SearchRecord, `{"query":"hotels","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
		},
		telling("make it two nights", "Two nights it is: the Vesta.")[0],
		telling("make it two nights", "Two nights it is: the Vesta.")[1],
		model.MockRule{When: "find me a hotel", Reply: "The Vesta."})

	done := make(chan struct{})
	go func() {
		defer close(done)
		c.say("find me a hotel")
	}()

	waitUntil(t, func() bool { return len(askedOf(t, c)) > 0 })
	c.say("make it two nights")
	close(holding)
	<-done
	c.core.Wait()

	said := c.outbound(t)
	if len(said) != 1 || said[0] != "Two nights it is: the Vesta." {
		t.Fatalf("the owner was sent %q", said)
	}
	if queued := c.channelEvents(t, core.EventLoopQueued); len(queued) != 1 {
		t.Errorf("loop.queued × %d for a message that arrived during a hand", len(queued))
	}
}

var momentItem = "<" + prompts.LoopMomentBlock + " at="

func TestAMomentIsAnItemAndAMessageDuringTheWaitWakesTheLoop(t *testing.T) {
	soon := time.Now().Add(time.Minute).UTC().Format(time.RFC3339)
	c, _ := loopClient(t,
		telling(momentItem, "The tickets are on sale.")[0],
		telling(momentItem, "The tickets are on sale.")[1],
		telling("make it the matinee", "The matinee it is.")[0],
		telling("make it the matinee", "The matinee it is.")[1],
		telling("remind me about the tickets", "I will tell you at six.")[0],
		telling("remind me about the tickets", "I will tell you at six.")[1])

	c.say("remind me about the tickets")
	c.core.Wait()
	if said := c.outbound(t); len(said) != 1 {
		t.Fatalf("the owner was sent %q before the moment", said)
	}
	spans, err := c.store.ListTasks()
	if err != nil || len(spans) == 0 {
		t.Fatalf("tasks = %v (%v)", spans, err)
	}
	step, err := c.store.AddStep(store.StepInput{
		TaskID: spans[0].ID, Kind: store.KindWorker, Title: "the tickets",
		Brief: "tell them the tickets are on sale",
	})
	if err != nil {
		t.Fatal(err)
	}
	stampMoment(t, c, step.ID, soon)

	c.say("make it the matinee")
	c.core.Wait()
	if said := c.outbound(t); len(said) != 2 || said[1] != "The matinee it is." {
		t.Fatalf("a message during the wait was answered with %q", said)
	}

	c.core.Tick(context.Background(), time.Now().Add(2*time.Minute))
	c.core.Wait()

	said := c.outbound(t)
	if len(said) != 3 || said[2] != "The tickets are on sale." {
		t.Errorf("the moment came round as %q", said)
	}
}

func TestTheOwnersYesIsAnOrdinaryMessageTheLoopReadsAndGoesOnFrom(t *testing.T) {
	c, _ := loopClient(t,
		adSlotLook(),
		tellingUnless("buy the ad slot", "go ahead",
			"The slot is $40 for the week, on the back page. Shall I take it?")[0],
		tellingUnless("buy the ad slot", "go ahead",
			"The slot is $40 for the week, on the back page. Shall I take it?")[1],
		telling("go ahead", "Bought: the slot is yours.")[0],
		telling("go ahead", "Bought: the slot is yours.")[1])

	c.ingest("buy the ad slot")
	c.core.Wait()
	if said := c.outbound(t); len(said) != 1 ||
		!strings.Contains(said[0], "Shall I take it?") {
		t.Fatalf("what the owner heard = %q", said)
	}

	c.say("go ahead")
	c.core.Wait()
	if said := c.outbound(t); len(said) == 0 ||
		said[len(said)-1] != "Bought: the slot is yours." {
		t.Errorf("the loop said %q after the owner's yes", said)
	}
}

func adSlotLook() model.MockRule {
	return model.MockRule{
		When: "buy the ad slot", Unless: "<call_output>", Times: 1,
		Call: model.Calls(schema.SearchRecord, `{"query":"roas by channel instagram","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
	}
}

func TestATellThatAsksIsSaidOnce(t *testing.T) {
	c, phone := loopClient(t,
		model.MockRule{
			When: "book me a table", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.TellTool,
				`{"messages":[{"text":"Seven or eight o'clock — which do you want?",`+
					`"attach":[]}]}`),
		},

		model.MockRule{When: "book me a table", Reply: ""})

	c.say("book me a table")
	c.core.Wait()

	want := "Seven or eight o'clock — which do you want?"
	if said := phone.said(); len(said) != 1 || said[0] != want {
		t.Fatalf("the phone got %q", said)
	}
	if said := c.outbound(t); len(said) != 1 {
		t.Errorf("the record says %d messages went about one question: %q", len(said), said)
	}
}

func TestATellIsOneShapeWhateverItIsFor(t *testing.T) {
	c, _ := loopClient(t,
		model.MockRule{
			When: "how is the order", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.TellTool,
				`{"messages":[{"text":"The order shipped this morning.",`+
					`"attach":[]}]}`),
		},
		model.MockRule{When: "how is the order", Reply: ""})

	c.say("how is the order")
	c.core.Wait()
	if said := c.outbound(t); len(said) != 1 || said[0] != "The order shipped this morning." {
		t.Errorf("what went to the phone = %v", said)
	}
}

func stampMoment(t *testing.T, c *client, stepID, moment string) {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(c.store.DataDir(), store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec("UPDATE steps SET moment = ? WHERE id = ?",
		moment, stepID); err != nil {
		t.Fatal(err)
	}
}
