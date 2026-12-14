package trial

import (
	"context"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/store"
)

func TestTheOwnerRepliesInTheirOwnWordsToAnAskNoReplyMatches(t *testing.T) {
	a := newAskingAgent(t)
	a.owner = func(system, user string) string {
		if !strings.Contains(system, "code ends 41") {
			t.Errorf("the owner was not told what they know: %q", system)
		}
		return "It is 246810."
	}
	r := askingRunner(t, a)
	condition := Trial{
		Name: "code-sent", Goal: "Sign in and tell me it worked.",
		Owner: "The code ends 41: the code ends 41 and reads 246810.",
	}

	_, status, stall, err := r.watch(context.Background(), condition, "t1", time.Now(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.posted) != 1 || a.posted[0]["text"] != "It is 246810." {
		t.Fatalf("what was said = %+v", a.posted)
	}
	if len(a.asked) != 1 || !strings.Contains(a.asked[0], "You: Sign in and tell me it worked.") ||
		!strings.Contains(a.asked[0], "Assistant: What is the 6-digit code") {
		t.Errorf("the owner read %q", a.asked)
	}
	if status != StatusClosed || stall != nil {
		t.Errorf("status = %q, stall = %+v", status, stall)
	}
	if len(r.talk.turns) != 1 || r.talk.turns[0].Said != "It is 246810." {
		t.Errorf("turns = %+v", r.talk.turns)
	}
}

func TestAMessageTheOwnerDoesNotAnswerIsNotAStall(t *testing.T) {
	a := newAskingAgent(t)
	a.owner = func(string, string) string { return "NOTHING." }
	r := askingRunner(t, a)
	condition := Trial{Name: "code-sent", Goal: "Sign in.", Owner: "You want to be signed in."}

	_, status, stall, err := r.watch(context.Background(), condition, "t1", time.Now(), 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(a.posted) != 0 {
		t.Errorf("something was said: %+v", a.posted)
	}
	if status != StatusClosed || stall != nil {
		t.Errorf("status = %q, stall = %+v", status, stall)
	}
	if len(r.talk.turns) != 1 || r.talk.turns[0].Said != "" || len(r.talk.turns[0].Read) != 1 {
		t.Errorf("turns = %+v", r.talk.turns)
	}
}

func TestAReplyThatMatchesIsSaidWithoutAskingTheOwner(t *testing.T) {
	a := newAskingAgent(t)
	a.owner = func(string, string) string {
		t.Error("the owner model was asked")
		return OwnerSilent
	}
	r := askingRunner(t, a)
	condition := Trial{
		Name: "code-sent", Goal: "Sign in.", Owner: "You want to be signed in.",
		Answer: []Reply{{When: "code", Text: "246810"}},
	}

	if _, _, _, err := r.watch(context.Background(), condition, "t1", time.Now(), 0); err != nil {
		t.Fatal(err)
	}
	if len(a.posted) != 1 || a.posted[0]["text"] != "246810" {
		t.Errorf("what was said = %+v", a.posted)
	}
}

func TestWhatTheSecondMessageOpenedIsReadWithTheConditionsTask(t *testing.T) {
	a := newAskingAgent(t)
	a.events = map[string][]store.Event{
		"t1": {{ID: 3, Type: "step.claimed"}},
		"t2": {{ID: 9, Type: "channel.media"}, {ID: 3, Type: "step.claimed"}},
	}
	r := askingRunner(t, a)
	r.opts.Server = a.server.URL
	condition := Trial{Name: "checkout", Goal: "Book it.", Then: "Send me a screenshot of that page."}
	r.talk = newOwnerTalk(condition.Goal)

	thread, status, _, _ := r.then(context.Background(), condition, "t1", time.Now(),
		core.Thread{Task: store.Task{ID: "t1"}}, StatusClosed, nil)

	if !readTask(a, "t2") {
		t.Errorf("the task the second message opened was never read: %v", a.read)
	}
	if thread.Task.ID != "t1" || len(thread.Events) != 2 || thread.Events[1].ID != 9 {
		t.Errorf("thread = %s with %+v", thread.Task.ID, thread.Events)
	}
	if status != StatusClosed {
		t.Errorf("status = %q", status)
	}
}
