package server

import (
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

func eventsInOrder(t *testing.T, c *client) []store.Event {
	t.Helper()
	all, err := c.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	return all
}

func TestAMessageOnTheLoopIsOnTheRecordAsInbound(t *testing.T) {
	c, _ := loopClient(t,
		model.MockRule{
			When: "what is on tonight", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.SearchRecord, `{"query":"tonight","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`),
		},
		model.MockRule{When: "what is on tonight", Reply: "Two things are on."},
	)
	c.say("what is on tonight")
	c.core.Wait()

	inbound := c.channelEvents(t, notify.EventInbound)
	if len(inbound) != 1 {
		t.Fatalf("%s = %+v", notify.EventInbound, inbound)
	}
	said := inbound[0]
	if text, _ := said["text"].(string); !strings.Contains(text, "what is on tonight") {
		t.Errorf("the message on the record is %q", text)
	}
	if kind, _ := said["kind"].(string); kind == "" {
		t.Errorf("the message was written down with no kind: %+v", said)
	}
	if channel, _ := said["channel"].(string); channel == "" {
		t.Errorf("the message was written down with no door: %+v", said)
	}

	message, called := int64(0), int64(0)
	for _, event := range eventsInOrder(t, c) {
		switch event.Type {
		case notify.EventInbound:
			if message == 0 {
				message = event.ID
			}
		case runner.EventToolCalled:
			if message != 0 && called == 0 {
				called = event.ID
			}
		}
	}
	if message == 0 || called <= message {
		t.Errorf("the message is %d on the log and the tool after it %d", message, called)
	}
}

func TestTheAnswerToAnAskIsReadByTheNextTurn(t *testing.T) {
	const code = "246810"
	c, _ := loopClient(t,
		model.MockRule{
			When: "sign me in", Unless: code, Times: 1,
			Call: model.Calls(schema.TellTool,
				`{"messages":[{"text":"What is the 6-digit code sent to the phone `+
					`ending 41?","attach":null}]}`),
		},
		model.MockRule{When: "sign me in", Unless: code, Reply: "Waiting on the code."},
		telling(code, "Signed in with "+code+".")[0],
		telling(code, "Signed in with "+code+".")[1],
	)
	c.say("sign me in")
	c.core.Wait()

	out := c.channelEvents(t, notify.EventOutbound)
	if len(out) == 0 {
		t.Fatalf("%s = %+v", notify.EventOutbound, out)
	}
	if text, _ := out[0]["text"].(string); !strings.Contains(text, "6-digit code") {
		t.Errorf("what went to the phone first = %q", text)
	}

	c.say(code)
	c.core.Wait()

	turns := readLoopTurns(t, c)
	last := ""
	for _, turn := range turns {
		if turn.Prompt != "" {
			last = turn.Prompt
		}
	}
	if !strings.Contains(last, code) {
		t.Errorf("the turn after the answer was not shown it:\n%s", last)
	}
	if said := c.outbound(t); len(said) == 0 ||
		!strings.Contains(said[len(said)-1], code) {
		t.Errorf("what went to the phone was %q", said)
	}
}
