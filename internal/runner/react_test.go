package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
)

type tapbacks struct {
	said

	on     string
	answer error

	kind      string
	emoji     string
	operation string
	asked     int
}

func (x *tapbacks) React(ctx context.Context, kind, emoji, operation string) (notify.Reacted, error) {
	x.asked++
	x.kind, x.emoji, x.operation = kind, emoji, operation
	if x.answer != nil {
		return notify.Reacted{}, x.answer
	}
	return notify.Reacted{On: x.on, MessageID: "message-1"}, nil
}

func (s *scripted) reacts(t *testing.T, arguments string) string {
	t.Helper()
	out, _, failure := s.teller(t).run(t.Context(), model.FunctionCall{
		Name: schema.ReactTool, Arguments: json.RawMessage(arguments),
	})
	if failure != nil {
		t.Fatalf("the react failed the step: %+v", failure)
	}
	return out.Output
}

func answered(t *testing.T, raw string) schema.ReactResult {
	t.Helper()
	var out schema.ReactResult
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("the answer was %q: %v", raw, err)
	}
	return out
}

func TestATapbackGoesOnTheOwnersLastMessage(t *testing.T) {
	s := scriptedStep(t, "book the 9:40")
	heard := &tapbacks{on: "Can you get this done today?"}
	s.reach(heard)

	out := answered(t, s.reacts(t, `{"tapback":"love","emoji":null,"operation":"add",`+
		`"unexpressed":null}`))
	if out.Status != schema.StatusOK || out.Tapback != "love" ||
		out.Operation != schema.ReactAdd {
		t.Fatalf("the react answered %+v", out)
	}
	if out.On != "Can you get this done today?" {
		t.Errorf("the answer says it landed on %q", out.On)
	}
	if heard.kind != "love" || heard.emoji != "" || heard.operation != schema.ReactAdd {
		t.Errorf("the channel was asked for %q %q %q", heard.kind, heard.emoji,
			heard.operation)
	}
}

func TestATapbackComesOffUnderTheNameItWentOnBy(t *testing.T) {
	s := scriptedStep(t, "book the 9:40")
	heard := &tapbacks{on: "Can you get this done today?"}
	s.reach(heard)

	out := answered(t, s.reacts(t, `{"tapback":"like","emoji":null,"operation":"remove",`+
		`"unexpressed":null}`))
	if out.Status != schema.StatusOK || out.Operation != schema.ReactRemove {
		t.Fatalf("the react answered %+v", out)
	}
	if heard.operation != schema.ReactRemove || heard.kind != "like" {
		t.Errorf("the channel was asked for %q %q", heard.kind, heard.operation)
	}
}

func TestAnyEmojiRidesOnTheTapback(t *testing.T) {
	s := scriptedStep(t, "book the 9:40")
	heard := &tapbacks{on: "Done?"}
	s.reach(heard)

	out := answered(t, s.reacts(t, `{"tapback":"emoji","emoji":"🎉","operation":"add",`+
		`"unexpressed":null}`))
	if out.Status != schema.StatusOK {
		t.Fatalf("the react answered %+v", out)
	}
	if heard.emoji != "🎉" || heard.kind != schema.TapbackEmoji {
		t.Errorf("the channel was asked for %q %q", heard.kind, heard.emoji)
	}
}

func TestAnEmojiTapbackWithNoEmojiSendsNothing(t *testing.T) {
	s := scriptedStep(t, "book the 9:40")
	heard := &tapbacks{on: "Done?"}
	s.reach(heard)

	out := answered(t, s.reacts(t, `{"tapback":"emoji","emoji":null,"operation":"add",`+
		`"unexpressed":null}`))
	if out.Status != schema.StatusRefused || out.Reason != schema.ReasonBadArguments {
		t.Fatalf("the react answered %+v", out)
	}
	if heard.asked != 0 {
		t.Errorf("the channel was asked %d times", heard.asked)
	}
}

func TestAChannelThatCarriesNoTapbacksSaysSo(t *testing.T) {
	s := scriptedStep(t, "book the 9:40")
	s.reach(&said{})

	out := answered(t, s.reacts(t, `{"tapback":"love","emoji":null,"operation":"add",`+
		`"unexpressed":null}`))
	if out.Status != schema.StatusRefused || out.Reason != schema.ReasonNoTapbacks {
		t.Fatalf("the react answered %+v", out)
	}
}

func TestNothingToReactToIsSaidApartFromARefusedSend(t *testing.T) {
	s := scriptedStep(t, "book the 9:40")
	s.reach(&tapbacks{answer: notify.ErrNothingToReactTo})

	out := answered(t, s.reacts(t, `{"tapback":"love","emoji":null,"operation":"add",`+
		`"unexpressed":null}`))
	if out.Status != schema.StatusRefused || out.Reason != schema.ReasonNothingToReactTo {
		t.Fatalf("the react answered %+v", out)
	}

	s.reach(&tapbacks{answer: errors.New("linq answered 404: no such message (2002)")})
	out = answered(t, s.reacts(t, `{"tapback":"love","emoji":null,"operation":"add",`+
		`"unexpressed":null}`))
	if out.Status != schema.StatusError || out.Reason != schema.ReasonSendFailed {
		t.Fatalf("the react answered %+v", out)
	}
	if !strings.Contains(out.Detail, "2002") {
		t.Errorf("the answer says %q of the refusal", out.Detail)
	}
}

func TestTheAgentIsOfferedReactAndAWorkerIsNot(t *testing.T) {
	if !schema.Seats(schema.Agent, schema.ReactTool) {
		t.Error("the agent does not hold react")
	}
	if schema.Seats(schema.Worker, schema.ReactTool) {
		t.Error("a worker holds react")
	}
}

func TestAChatThatTakesNoTapbacksIsSaidAsThat(t *testing.T) {
	s := scriptedStep(t, "book the 9:40")
	s.reach(&tapbacks{answer: fmt.Errorf("%w: that message is in a group chat",
		notify.ErrNoTapbacks)})

	out := answered(t, s.reacts(t, `{"tapback":"love","emoji":null,"operation":"add",`+
		`"unexpressed":null}`))
	if out.Status != schema.StatusRefused || out.Reason != schema.ReasonNoTapbacks {
		t.Fatalf("the react answered %+v", out)
	}
	if !strings.Contains(out.Detail, "group chat") {
		t.Errorf("the answer says %q of the refusal", out.Detail)
	}
}
