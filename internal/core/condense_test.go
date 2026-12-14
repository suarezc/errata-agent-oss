package core

import (
	"context"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/turnlog"
)

func callsByRole(t *testing.T, c *Core, _ string) map[string]int {
	t.Helper()
	out := map[string]int{}
	for _, payload := range events(t, c, runner.EventRequestCompleted) {
		role, _ := payload["role"].(string)
		out[role]++
	}
	return out
}

func TestTheWriterRunsUnderItsOwnRole(t *testing.T) {
	const ask = "what does the RFC say MUST means?"
	c := loop(t,
		model.MockRule{When: workerOccasion, Reply: "It means an absolute requirement."},
		rollsUp("The RFC was read.", ""),
	)
	inbound, err := c.Inbound(context.Background(), "whatsapp", ask)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	if _, err := c.ConsolidateDay(context.Background(), today(c)); err != nil {
		t.Fatal(err)
	}

	for role := range callsByRole(t, c, inbound.TaskID()) {
		switch model.Seat(role) {
		case model.SeatAgent, model.SeatWorker, model.SeatWriter:
		default:
			t.Errorf("a call was filed under %q, which is not a role", role)
		}
	}
	seen := map[string]bool{}
	for _, path := range []string{
		turnlog.ChannelPath(c.loopChannel()), turnlog.ChannelPath(WriterLog),
	} {
		turns, err := turnlog.Read(c.Store.DataDir(), path)
		if err != nil {
			t.Fatal(err)
		}
		for _, one := range turns {
			seen[one.Seat] = true
			switch one.Seat {
			case turnlog.SeatAgent, turnlog.SeatWorker, turnlog.SeatWriter:
			default:
				t.Errorf("%s line %d is filed under %q", path, one.N, one.Seat)
			}
		}
	}
	if !seen[turnlog.SeatAgent] || !seen[turnlog.SeatWriter] {
		t.Errorf("the logs of a read say %v, want the agent's lines and the writer's", seen)
	}
}

func TestAReadCostsTheChatAndNoWriterCall(t *testing.T) {
	const ask = "what does the RFC say MUST means?"
	c := loop(t,
		model.MockRule{
			When: workerOccasion, Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.Web, `{"query":"rfc 2119 MUST"}`),
		},
		model.MockRule{When: "<call_output>", Times: 1,
			Call: tellCall("It means an absolute requirement.")},
		model.MockRule{When: "<call_output>", Times: 1, Reply: ""},
	)
	c.Runner.Web = fixedIndex("MUST is an absolute requirement.")
	inbound, err := c.Inbound(context.Background(), "whatsapp", ask)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()
	taskID := inbound.TaskID()

	byRole := callsByRole(t, c, taskID)

	if byRole[string(model.SeatAgent)] != 3 {
		t.Errorf("agent calls = %d, want the look, the telling and the finish (%v)",
			byRole[string(model.SeatAgent)], byRole)
	}
	if byRole[string(model.SeatWriter)] != 0 {
		t.Errorf("writer calls = %d: the writer runs when the day ends (%v)",
			byRole[string(model.SeatWriter)], byRole)
	}

	for role, n := range byRole {
		switch model.Seat(role) {
		case model.SeatAgent:
		default:
			t.Errorf("%s calls = %d on a read (%v)", role, n, byRole)
		}
	}

	answer, _ := Answer(c.Store, taskID)
	if answer != "It means an absolute requirement." {
		t.Errorf("the answer = %q, want the finish as it stands", answer)
	}
}

const workerOccasion = "You are errata-agent"
