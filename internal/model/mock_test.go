package model

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestTheMockAnswersFromItsScript(t *testing.T) {
	mock := NewMock(
		MockRule{When: "plan the work", Reply: "<plan/>"},
		MockRule{When: "do the step", Reply: "<result/>"},
	)
	for _, c := range []struct{ prompt, want string }{
		{"please plan the work now", "<plan/>"},
		{"now do the step", "<result/>"},
	} {
		got, err := mock.Reply(ModelInput{User: c.prompt})
		if err != nil {
			t.Fatal(err)
		}
		if got != c.want {
			t.Errorf("reply to %q = %q, want %q", c.prompt, got, c.want)
		}
	}
}

func TestARuleWithATurnLimitAnswersOnce(t *testing.T) {
	mock := NewMock(
		MockRule{When: "step", Unless: "<tool_result", Reply: "first"},
		MockRule{When: "step", Reply: "second"},
	)
	if got, _ := mock.Reply(ModelInput{User: "do the step"}); got != "first" {
		t.Errorf("first turn = %q", got)
	}
	if got, _ := mock.Reply(ModelInput{User: "do the step\n<tool_result/>"}); got != "second" {
		t.Errorf("second turn = %q", got)
	}
}

func TestAnUnscriptedPromptIsARefusalRatherThanAnInvention(t *testing.T) {
	mock := NewMock(MockRule{When: "plan", Reply: "<plan/>"})
	_, err := mock.Reply(ModelInput{User: "write me a poem"})
	var missing *ErrNoMockRule
	if err == nil {
		t.Fatal("the mock answered a prompt nobody scripted")
	}
	if !errors.As(err, &missing) || !strings.Contains(err.Error(), "write me a poem") {
		t.Errorf("err = %v", err)
	}
}

func TestTheInputsHoleIsFilledFromThePrompt(t *testing.T) {
	mock := NewMock(MockRule{When: "cite", Reply: "<evidence>{{inputs}}</evidence> first={{input1}}"})
	got, err := mock.Reply(ModelInput{
		User: `cite them: <input id="a10" kind="draft"> … <input id="a2" kind="evidence">`,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got != "<evidence>a2, a10</evidence> first=a2" {
		t.Errorf("reply = %q", got)
	}
}

func TestTheMockStreamsWhatItAnswers(t *testing.T) {
	mock := NewMock(MockRule{Reply: strings.Repeat("abc ", 100)})
	var seen strings.Builder
	out, err := mock.Complete(context.Background(), ModelInput{User: "anything"}, "mock",
		func(e StreamEvent) { seen.WriteString(e.Text) })
	if err != nil {
		t.Fatal(err)
	}
	if seen.String() != out.Text {
		t.Error("the stream and the reply disagree")
	}
}

func TestTheDefaultScriptCoversTheFirstTask(t *testing.T) {
	mock := NewMock()
	conv := []Item{UserItem("<step id=\"s1\">…</step>\n\n" + StepMarker)}
	first, err := mock.Answer(ModelInput{System: "worker", Items: conv})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Calls) != 1 || first.Calls[0].Name != "search" {
		t.Fatalf("the first turn is %+v, want the look before the writing", first)
	}
	conv = append(conv, CallItem(first.Calls[0]),
		OutputItem(first.Calls[0].ID, "<call_output>four passages</call_output>"))
	then, err := mock.Answer(ModelInput{System: "worker", Items: conv})
	if err != nil {
		t.Fatal(err)
	}
	if len(then.Calls) != 1 || then.Calls[0].Name != "write" {
		t.Fatalf("the turn after the look is %+v, want the memo written", then)
	}
	if !strings.Contains(string(then.Calls[0].Arguments), "Instagram Ads") {
		t.Errorf("what it wrote = %s", then.Calls[0].Arguments)
	}

	if _, err := mock.Reply(ModelInput{System: "Amend the plan, or answer", User: "plan it"}); err == nil {
		t.Error("the demo script still answers a plan turn")
	}
}

func TestTheMockScriptsACallSequence(t *testing.T) {
	mock := NewMock(
		MockRule{When: "do the step", Unless: "<call_output",
			Call: Calls("search", `{"query":"roas"}`)},
		MockRule{When: "four passages", Call: Calls("finish", `{"status":"done"}`)},
	)

	conv := []Item{UserItem("do the step")}
	first, err := mock.Answer(ModelInput{System: "worker", Items: conv})
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Calls) != 1 || first.Calls[0].Name != "search" {
		t.Fatalf("first turn = %+v", first)
	}
	if first.Calls[0].ID == "" {
		t.Error("a call with no id cannot be answered")
	}
	if first.StopReason != "tool_calls" {
		t.Errorf("stop reason = %q", first.StopReason)
	}

	conv = append(conv, CallItem(first.Calls[0]), OutputItem(first.Calls[0].ID, "four passages"))
	second, err := mock.Answer(ModelInput{System: "worker", Items: conv})
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Calls) != 1 || second.Calls[0].Name != "finish" {
		t.Fatalf("second turn = %+v", second)
	}
	if second.Calls[0].ID == first.Calls[0].ID {
		t.Error("two calls with one id")
	}
}

func TestTheInputsHoleReadsTheWholeConversation(t *testing.T) {
	mock := NewMock(MockRule{When: "cite", Call: Calls("finish", `{"evidence":["{{inputs}}"]}`)})
	out, err := mock.Answer(ModelInput{Items: []Item{
		UserItem(`cite them: <input id="a1" kind="source">`),
		OutputItem("call_1", "ok\n\n[screenshot a4] — a picture of the page"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out.Calls[0].Arguments); got != `{"evidence":["a1, a4"]}` {
		t.Errorf("arguments = %s", got)
	}
}

func TestATextOnlyPromptRendersAsItAlwaysDid(t *testing.T) {
	if got := MockPrompt(ModelInput{System: "sys", User: "user"}); got != "sys\nuser" {
		t.Errorf("prompt = %q", got)
	}
}
