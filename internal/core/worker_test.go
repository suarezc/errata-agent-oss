package core

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

const (
	workerBrief    = "book the garden-side room for the two nights"
	workerQuestion = "The garden-side room is $44.20 for the two nights. Book it?"
)

func asks() model.MockRule {

	return model.MockRule{When: "<brief>\nBook the room", Times: 1,
		Call: model.Calls(schema.AskTool, `{"question":"`+workerQuestion+`"}`)}
}

func TestAWorkerWaitsOnItsQuestionAndTheLoopKeepsTalking(t *testing.T) {
	c := loop(t,

		model.MockRule{
			When: "a room for two nights", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Book the room","brief":"`+workerBrief+`"}`),
		},

		model.MockRule{When: `waiting="yes"`, Times: 1,
			Reply: "Asking them about the garden-side room."},
	)
	span := spanForWorker(t, c)
	c.Models.MockRules = append([]model.MockRule{asks()}, c.Models.MockRules...)
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}

	worker := waitForWorker(t, c, span.ID)
	waitUntil(t, "the worker to stand on its question", func() bool {
		return c.Runner.Relay.Waiting(worker.ID)
	})
	step, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if step.Status != store.StepClaimed {
		t.Errorf("the worker is %s, want claimed — a waiting worker has not landed",
			step.Status)
	}
}

func TestADeclineReachesTheWaitingWorker(t *testing.T) {
	c := loop(t,
		model.MockRule{
			When: "a room for two nights", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Book the room","brief":"`+workerBrief+`"}`),
		},
		model.MockRule{When: `waiting="yes"`, Times: 1,
			Reply: "Asking them about the garden-side room."},

		model.MockRule{When: "too dear", Times: 1,
			Call: model.Calls(schema.SteerTool,
				`{"worker":"{{worker}}","text":"the owner said no — too dear"}`)},
		model.MockRule{When: `"carried_on"`, Times: 1, Reply: "Told it."},

		model.MockRule{When: "the owner said no", Times: 1,
			Reply: "They passed on the garden-side room, so nothing is booked."},
	)
	span := spanForWorker(t, c)
	c.Models.MockRules = append([]model.MockRule{asks()}, c.Models.MockRules...)
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	waitUntil(t, "the worker to stand on its question", func() bool {
		return c.Runner.Relay.Waiting(worker.ID)
	})
	if _, err := c.Inbound(context.Background(), "whatsapp",
		"No, too dear — leave it."); err != nil {
		t.Fatal(err)
	}

	waitUntil(t, "the worker to land", func() bool {
		step, err := c.Store.GetStep(worker.ID)
		return err == nil && step.Status != store.StepClaimed
	})
	if c.Runner.Relay.Waiting(worker.ID) {
		t.Error("the relay still holds a waiter for a worker that was answered")
	}
	step, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(step.Summary, "passed") {
		t.Errorf("the worker landed on %q — it never read the owner's no", step.Summary)
	}
}

func spanForWorker(t *testing.T, c *Core) store.Task {
	t.Helper()
	span, err := c.Store.CreateTask("get me a room for two nights", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	return span
}

func waitUntil(t *testing.T, what string, done func() bool) {
	t.Helper()
	if !waitFor(done) {
		t.Fatalf("waited for %s and it never happened", what)
	}
}

func TestAWorkersReportCarriesTheCallsBehindIt(t *testing.T) {
	c := loop(t,

		model.MockRule{When: "<worker id=", Times: 1, Reply: "Paper Hostel it is."},

		model.MockRule{When: "find me a hostel", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Find a hostel","brief":"find one hostel in Kyoto"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Looking."},

		model.MockRule{When: "<brief>\nFind a hostel", Unless: "Paper Hostel", Times: 1,
			Call: model.Calls(schema.Web, `{"query":"Kyoto hostel"}`)},
		model.MockRule{When: "Paper Hostel Kyoto, from ¥4,200", Times: 1,
			Reply: "Paper Hostel Kyoto, a bed from ¥4,200."},
	)
	c.Runner.Web = fixedIndex("Paper Hostel Kyoto, from ¥4,200 a bed")
	span, err := c.Store.CreateTask("find me a hostel in Kyoto", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	c.Wait()

	step, err := c.Store.GetStep(worker.ID)
	if err != nil {
		t.Fatal(err)
	}
	if step.Usage.Acts() != 1 {
		t.Fatalf("the worker's row says %d acts, want the one look it made: %+v",
			step.Usage.Acts(), step.Usage)
	}
	want := `<worker id="` + worker.ID + `" parked acts="1">`
	if block := workerBlock(t, c, worker.ID); !strings.Contains(block, want) {
		t.Errorf("the report on the loop's window is %q, want it to carry %q", block, want)
	}
}

func TestACallessWorkersReportSaysItCalledNothing(t *testing.T) {
	c := loop(t,
		model.MockRule{When: "<worker id=", Times: 1, Reply: "Heard."},
		model.MockRule{When: "find me a hostel", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Find a hostel","brief":"find one hostel in Kyoto"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Looking."},

		model.MockRule{When: "<brief>\nFind a hostel", Times: 1,
			Reply: "Actively searching for well-reviewed hostels in Kyoto."},
	)
	span, err := c.Store.CreateTask("find me a hostel in Kyoto", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	c.Wait()

	want := `<worker id="` + worker.ID + `" parked acts="0">`
	if block := workerBlock(t, c, worker.ID); !strings.Contains(block, want) {
		t.Errorf("the report on the loop's window is %q, want it to carry %q", block, want)
	}
}

func TestAWorkersLastMessageReachesTheAgentAsItsReport(t *testing.T) {
	const report = "Paper Hostel Kyoto, a bed from ¥4,200: https://paperhostel.example/kyoto. " +
		"The comparison is in hostels.md."
	c := loop(t,
		model.MockRule{When: "<worker id=", Times: 1, Reply: "Paper Hostel it is."},

		model.MockRule{When: "find me a hostel", Unless: "is going", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Find a hostel","brief":"find one hostel in Kyoto"}`)},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Looking."},

		model.MockRule{When: "<brief>\nFind a hostel", Unless: `"path":"hostels.md"`, Times: 1,
			Call: model.Calls(schema.WriteTool,
				`{"path":"hostels.md","content":"Paper Hostel Kyoto, from ¥4,200 a bed."}`)},
		model.MockRule{When: `"path":"hostels.md"`, Times: 1, Reply: report},
	)
	span, err := c.Store.CreateTask("find me a hostel in Kyoto", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	worker := waitForWorker(t, c, span.ID)
	c.Wait()

	if block := workerBlock(t, c, worker.ID); !strings.Contains(block, report) {
		t.Errorf("the report on the loop's window is %q, want the worker's last message %q",
			block, report)
	}
	artifacts, err := c.Store.ListArtifacts(span.ID)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[store.ArtifactKind]int{}
	for _, a := range artifacts {
		if a.StepID == nil || *a.StepID != worker.ID {
			continue
		}
		kinds[a.Kind]++
		if a.Kind == store.KindDigest && a.Body != report {
			t.Errorf("the report on the record is %q", a.Body)
		}
	}
	if kinds[store.KindDigest] != 1 || kinds[store.KindFile] != 1 {
		t.Errorf("the worker left %v, want its report and the file it wrote", kinds)
	}
}

func workerBlock(t *testing.T, c *Core, workerID string) string {
	t.Helper()
	turns, err := turnlog.Read(c.Store.DataDir(), turnlog.ChannelPath(c.loopChannel()))
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range turns {
		if turn.Kind == turnlog.KindItem &&
			strings.Contains(turn.ToolOutput, `<worker id="`+workerID+`"`) {
			return turn.ToolOutput
		}
	}
	t.Fatalf("nothing on the loop's window came from %s", workerID)
	return ""
}

func TestAWorkersTurnsAreNotSavedAsTheMainConversation(t *testing.T) {
	working, second := make(chan struct{}), make(chan struct{})
	c := loop(t,
		model.MockRule{
			When: "a room for two nights", Times: 1,
			Call: model.Calls(schema.SpawnTool,
				`{"title":"Book the room","brief":"`+workerBrief+`"}`),
		},
		model.MockRule{When: `{"status":"ok","worker":"`, Times: 1, Reply: "Looking now."},
		model.MockRule{When: "<brief>\nBook the room", Times: 1, Hold: working,
			Call: model.Calls(schema.SearchRecord,
				`{"query":"the garden-side room","task":null,"scope":null,"since":null,"until":null,"order":null,"page":null}`)},
		model.MockRule{When: `<call name="search_record">`, Times: 1, Hold: second,
			Reply: "Found it."},
	)
	t.Cleanup(func() { close(second) })
	span := spanForWorker(t, c)
	if err := c.Run(context.Background(), span.ID); err != nil {
		t.Fatal(err)
	}
	waitForWorker(t, c, span.ID)
	close(working)
	waitUntil(t, "the worker's second turn", func() bool {
		for _, asked := range mockOf(t, c).Asked() {
			if strings.Contains(model.MockPrompt(asked), `<call name="search_record">`) {
				return true
			}
		}
		return false
	})
	stored, found, err := c.Store.LoadWindow(c.loopChannel())
	if err != nil || !found {
		t.Fatalf("no stored main conversation: %v", err)
	}
	var items []model.Item
	if err := json.Unmarshal([]byte(stored.Items), &items); err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		if strings.HasPrefix(item.Text, "<"+prompts.WorkerBriefBlock+">") {
			t.Fatalf("the stored main conversation is the worker's: %.80q", item.Text)
		}
	}
}
