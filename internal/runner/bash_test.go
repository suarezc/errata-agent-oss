package runner

import (
	"context"
	"strings"
	"testing"

	"errata-agent/internal/boxes"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/turnlog"
)

type onePool struct {
	leased   int
	channel  string
	box      *stubSession
	refuse   error
	released []int
}

func (p *onePool) Release(_ context.Context, vmid int, _ string) error {
	p.released = append(p.released, vmid)
	return nil
}

func (p *onePool) Session(_ context.Context, channel string) (boxes.Session, boxes.Revival, error) {
	p.leased++
	p.channel = channel
	if p.refuse != nil {
		return nil, boxes.Revival{}, p.refuse
	}
	return p.box, boxes.Revival{}, nil
}

type stubSession struct {
	commands []string
	files    map[string]string
}

func (s *stubSession) Run(_ context.Context, command string, _ int) (boxes.Result, error) {
	s.commands = append(s.commands, command)
	return boxes.Result{Stdout: "ran " + command}, nil
}

func (s *stubSession) Put(_ context.Context, path, content string) error {
	if s.files == nil {
		s.files = map[string]string{}
	}
	s.files[path] = content
	return nil
}

func TestTheShellIsLeasedByTheFirstCommandAndHeldAfter(t *testing.T) {
	was := schema.OfferingBox()
	defer schema.OfferBox(was)
	schema.OfferBox(true)

	s := scriptedStep(t, "count the lines of the brief")
	pool := &onePool{box: &stubSession{}}
	s.runner.Boxes = pool
	hands := handsFor(t, s, schema.Agent)
	hands.InChannel("channel/main.jsonl")

	if pool.leased != 0 {
		t.Fatalf("a box was leased before the first command (%d)", pool.leased)
	}
	if !strings.Contains(strings.Join(schema.Names(hands.Defs()), ","), schema.Bash) {
		t.Fatal("the agent's list has no `bash` on a server with a pool")
	}

	for _, command := range []string{"wc -l brief.txt", "grep -n owner brief.txt"} {
		answer, _, err := hands.Run(t.Context(),
			model.FunctionCall{ID: "c1", Name: schema.Bash,
				Arguments: []byte(`{"command":` + quote(command) + `}`)})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(answer.Output, "ran "+command) {
			t.Errorf("the answer to %q is %q", command, answer.Output)
		}
	}
	if pool.channel != "channel/main.jsonl" {
		t.Errorf("the box was leased to %q", pool.channel)
	}
	if len(pool.box.commands) != 2 {
		t.Errorf("the box ran %v", pool.box.commands)
	}

	turns, err := turnlog.Read(s.store.DataDir(), s.runner.logPathOf(s.step))
	if err != nil {
		t.Fatal(err)
	}
	ran := 0
	for _, turn := range turns {
		if turn.ToolName == schema.Bash {
			ran++
			if !strings.Contains(turn.ToolOutput, "ran ") {
				t.Errorf("the record does not hold what the command answered: %+v", turn)
			}
		}
	}
	if ran != 2 {
		t.Errorf("the record holds %d commands, want 2", ran)
	}
}

func TestARunWithNoPoolHasNoShell(t *testing.T) {
	was := schema.OfferingBox()
	defer schema.OfferBox(was)
	schema.OfferBox(false)

	s := scriptedStep(t, "count the lines of the brief")
	hands := handsFor(t, s, schema.Agent)
	hands.InChannel("channel/main.jsonl")
	if strings.Contains(strings.Join(schema.Names(hands.Defs()), ","), schema.Bash) {
		t.Error("a server with no pool offers the shell")
	}
	if hands.kit.set.Shell != nil {
		t.Error("a server with no pool wired a shell up anyway")
	}
}

func quote(text string) string {
	return `"` + strings.ReplaceAll(text, `"`, `\"`) + `"`
}

func TestAWorkerHasTheShellOnItsOwnChannel(t *testing.T) {
	was := schema.OfferingBox()
	defer schema.OfferBox(was)
	schema.OfferBox(true)

	s := scriptedStep(t, "count the lines of the page")
	pool := &onePool{box: &stubSession{}}
	s.runner.Boxes = pool
	hands := handsFor(t, s, schema.Worker)
	hands.InChannel(WorkerChannel(s.step.ID))
	if !strings.Contains(strings.Join(schema.Names(hands.Defs()), ","), schema.Bash) {
		t.Fatal("the worker's list has no `bash` on a server with a pool")
	}
	answer, _, err := hands.Run(t.Context(), model.FunctionCall{ID: "c1", Name: schema.Bash,
		Arguments: []byte(`{"command":"wc -l page.txt"}`)})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(answer.Output, "ran wc -l page.txt") {
		t.Errorf("the answer is %q", answer.Output)
	}
	if pool.channel != "worker/"+s.step.ID {
		t.Errorf("the box was leased to %q", pool.channel)
	}
}
