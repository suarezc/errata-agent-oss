package contract

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/turnlog"
)

type namedTable struct {
	Table string          `json:"table"`
	Defs  []model.ToolDef `json:"defs"`
}

func everyTable() []namedTable {
	return []namedTable{
		{"agent", runner.AgentDefs()},
		{"agent-with-box", boxedAgent()},
		{"worker", runner.SeatDefs(schema.Worker)},
		{"agent-no-index-no-google", schema.Offered(schema.Agent, schema.Offer{})},
		{"worker-no-index-no-google", schema.Offered(schema.Worker, schema.Offer{})},
		{"every-seat", schema.Every()},
		{"writer-desk", []model.ToolDef{schema.DeskBashTool.ToolDef(), schema.DeskDoneTool.ToolDef()}},
		{"writer-composing", []model.ToolDef{schema.ComposeDef()}},
	}
}

func boxedAgent() []model.ToolDef { return boxed(schema.Agent) }

func boxed(seat schema.Seat) []model.ToolDef {
	was := schema.OfferingBox()
	defer schema.OfferBox(was)
	schema.OfferBox(true)
	return runner.SeatDefs(seat)
}

func TestTheModelSeesTheSameTable(t *testing.T) {
	encoded, err := json.Marshal(everyTable())
	if err != nil {
		t.Fatal(err)
	}
	text, err := canonical(encoded)
	if err != nil {
		t.Fatal(err)
	}
	raw := []byte(text + "\n")
	golden := filepath.Join("testdata", "table.json")
	if os.Getenv("WRITE_TABLE_GOLDEN") == "1" {
		if err := os.WriteFile(golden, raw, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Fatal("the golden was rewritten; run again without WRITE_TABLE_GOLDEN")
	}
	want, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != string(want) {
		out := filepath.Join(os.TempDir(), "table-now.json")
		_ = os.WriteFile(out, raw, 0o600)
		t.Errorf("the model is handed a different table; it was written to %s", out)
	}
}

const (
	agentToolsHash  = "835a64d6916c56c9"
	workerToolsHash = "504e607acd7ffcbe"

	boxedAgentToolsHash  = "1383e4a60959a7b0"
	boxedWorkerToolsHash = "00ab28b74e331068"
)

func TestTheStandingClockIsInTheAgentsTable(t *testing.T) {
	held := func(defs []model.ToolDef) map[string]bool {
		out := map[string]bool{}
		for _, def := range defs {
			out[def.Name] = true
		}
		return out
	}
	agent := held(runner.AgentDefs())
	worker := held(runner.SeatDefs(schema.Worker))
	for _, name := range []string{schema.WakeTool, schema.UnwakeTool} {
		if !agent[name] {
			t.Errorf("the agent is not offered %s", name)
		}
		if worker[name] {
			t.Errorf("a worker is offered %s", name)
		}
	}
}

func TestTheTurnLogsFingerprintIsUnchanged(t *testing.T) {
	for _, c := range []struct {
		name string
		want string
		defs []model.ToolDef
	}{
		{"agent", agentToolsHash, runner.AgentDefs()},
		{"agent with a box", boxedAgentToolsHash, boxedAgent()},
		{"worker", workerToolsHash, runner.SeatDefs(schema.Worker)},
		{"worker with a box", boxedWorkerToolsHash, boxed(schema.Worker)},
	} {
		hash, err := turnlog.WriteTools(t.TempDir(), "t1", "s1", c.defs)
		if err != nil {
			t.Fatal(err)
		}
		if hash != c.want {
			t.Errorf("%s: tools_hash is %s, want %s", c.name, hash, c.want)
		}
	}
}
