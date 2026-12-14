package tools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"errata-agent/internal/boxes"
	"errata-agent/internal/execd"
	"errata-agent/internal/prompts/schema"
)

type stubBox struct {
	command string
	timeout int
	result  boxes.Result
	err     error
}

func (b *stubBox) Run(_ context.Context, command string, timeoutMS int) (boxes.Result, error) {
	b.command, b.timeout = command, timeoutMS
	return b.result, b.err
}

func (b *stubBox) Put(context.Context, string, string) error { return nil }

func setWith(box *stubBox) *Set {
	return &Set{Seat: schema.Agent, Shell: func(context.Context) (boxes.Session, boxes.Revival, error) {
		return box, boxes.Revival{}, nil
	}}
}

func TestACommandGoesToTheBoxAsItWasWritten(t *testing.T) {
	box := &stubBox{result: boxes.Result{Stdout: "12 note.txt\n"}}
	set := setWith(box)
	args, _ := json.Marshal(schema.BashArgs{
		Command: "wc -l note.txt", TimeoutSeconds: 45})

	out, err := set.Call(context.Background(), schema.Bash, args)
	if err != nil {
		t.Fatal(err)
	}
	if box.command != "wc -l note.txt" || box.timeout != 45_000 {
		t.Errorf("the box was asked %q for %d ms", box.command, box.timeout)
	}

	if out != `{"status":"ok","stdout":"12 note.txt"}` {
		t.Errorf("the answer is %q", out)
	}
}

func TestTheOneArgumentFormRunsTheCommandOnTheBoxsOwnClock(t *testing.T) {
	box := &stubBox{result: boxes.Result{Stdout: "ok"}}
	if _, err := setWith(box).Run(context.Background(), schema.Bash, "ls /work"); err != nil {
		t.Fatal(err)
	}
	if box.command != "ls /work" || box.timeout != 0 {
		t.Errorf("the box was asked %q for %d ms", box.command, box.timeout)
	}
}

func TestAFailedCommandIsAnsweredWithItsCodeAndBothStreams(t *testing.T) {
	out := BashRan(boxes.Result{Stdout: "half of it", Stderr: "no such file", Exit: 2})
	if out.Status != schema.StatusOK || out.Exit != 2 ||
		out.Stdout != "half of it" || out.Stderr != "no such file" {
		t.Errorf("the answer is %+v", out)
	}
}

func TestACutAnswerSaysItWasCut(t *testing.T) {
	out := BashRan(boxes.Result{Stdout: "the start of it", Truncated: true})
	if !out.Cut {
		t.Errorf("the answer does not declare the cut: %+v", out)
	}
}

func TestATimedOutCommandSaysItRanOutOfTime(t *testing.T) {
	out := BashRan(boxes.Result{Exit: execd.TimedOut})
	if !out.TimedOut || out.Exit != execd.TimedOut {
		t.Errorf("the answer is %+v", out)
	}
}

func TestABoxThatCannotBeReachedAnswersInWords(t *testing.T) {
	set := &Set{Seat: schema.Agent, Shell: func(context.Context) (boxes.Session, boxes.Revival, error) {
		return nil, boxes.Revival{}, errors.New("nothing announced itself in 1m0s")
	}}
	out, err := set.Run(context.Background(), schema.Bash, "echo hello")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, schema.ReasonBoxUnreachable) ||
		!strings.Contains(out, "nothing announced itself") {
		t.Errorf("the answer is %q", out)
	}

	out, _ = (&Set{Seat: schema.Agent}).Run(context.Background(), schema.Bash, "echo hello")
	if !strings.Contains(out, schema.ReasonNotOnThisServer) {
		t.Errorf("a server with no box answered %q", out)
	}
}

func TestAServerWithNoPoolOffersNoShell(t *testing.T) {
	was := schema.OfferingBox()
	defer schema.OfferBox(was)

	schema.OfferBox(false)
	if names := schema.Names(schema.Seated(schema.Agent)); offers(names, schema.Bash) {
		t.Error("a server with no pool offers `bash`")
	}
	if schema.Seats(schema.Agent, schema.Bash) {
		t.Error("a server with no pool would dispatch a `bash` call")
	}
	schema.OfferBox(true)
	if names := schema.Names(schema.Seated(schema.Agent)); !offers(names, schema.Bash) {
		t.Error("a server with a pool does not offer `bash`")
	}

	if !offers(schema.Names(schema.Seated(schema.Worker)), schema.Bash) {
		t.Error("a worker on a server with a pool does not hold `bash`")
	}
}

func TestACommandRunsOnARevivedBoxAndALostBoxIsAnError(t *testing.T) {
	for what, c := range map[string]struct {
		revival boxes.Revival
		err     error
		status  string
	}{
		"started": {
			revival: boxes.Revival{VMID: 9300, Down: "the box did not answer", Started: true},
			status:  schema.StatusOK,
		},
		"replaced": {
			revival: boxes.Revival{VMID: 9300, Down: "the box did not answer",
				StartFailed: "it did not answer within 1m30s", Replaced: 9301},
			status: schema.StatusOK,
		},
		"lost": {
			revival: boxes.Revival{VMID: 9300, Down: "the box did not answer",
				StartFailed: "Proxmox would not start it", Lost: "every vmid is taken"},
			err:    errors.New("every vmid is taken"),
			status: schema.StatusError,
		},
	} {
		box := &stubBox{result: boxes.Result{Stdout: "ok"}}
		set := &Set{Seat: schema.Agent, Shell: func(context.Context) (boxes.Session, boxes.Revival, error) {
			if c.err != nil {
				return nil, c.revival, c.err
			}
			return box, c.revival, nil
		}}
		out := set.BashAnswer(context.Background(), "ls", 0)
		if out.Status != c.status {
			t.Errorf("%s: status %q", what, out.Status)
		}
		if c.err != nil && !strings.Contains(out.Detail, c.err.Error()) {
			t.Errorf("%s: detail %q", what, out.Detail)
		}
		if c.err == nil && out.Stdout != "ok" {
			t.Errorf("%s: stdout %q", what, out.Stdout)
		}
	}
}

func offers(names []string, want string) bool {
	for _, name := range names {
		if name == want {
			return true
		}
	}
	return false
}
