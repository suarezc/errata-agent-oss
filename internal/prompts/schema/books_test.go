package schema

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestEveryBookTheAgentWritesItCanAlsoRead(t *testing.T) {
	held := map[string]bool{}
	for _, def := range Seated(Agent) {
		held[def.Name] = true
	}
	for _, pair := range []struct{ writes, lists string }{
		{OweTool, LedgerList},
		{SettleTool, LedgerList},
		{WakeTool, WakeList},
		{UnwakeTool, WakeList},
		{SpawnTool, WorkerList},
		{SteerTool, WorkerList},
		{DismissTool, WorkerList},
	} {
		if !held[pair.writes] {
			t.Errorf("the agent does not hold %s", pair.writes)
		}
		if !held[pair.lists] {
			t.Errorf("the agent writes %s and holds no %s to read it back",
				pair.writes, pair.lists)
		}
	}

	for _, name := range []string{StandingList, Read} {
		if !held[name] {
			t.Errorf("the agent does not hold %s", name)
		}
	}
}

func TestTheListsTakeNoArgumentsAndSayWhatTheyAnswer(t *testing.T) {
	for _, name := range []string{LedgerList, WakeList, WorkerList, StandingList} {
		def, known := Of(name)
		if !known {
			t.Fatalf("%s is not in the one table", name)
		}
		var shape struct {
			Properties map[string]any `json:"properties"`
			Required   []string       `json:"required"`
		}
		if err := json.Unmarshal(def.ToolDef().Parameters, &shape); err != nil {
			t.Fatal(err)
		}
		if len(shape.Properties) != 0 || len(shape.Required) != 0 {
			t.Errorf("%s asks for %v", name, shape.Properties)
		}

		if def.Result == nil {
			t.Errorf("%s describes no answer", name)
		}
		if !strings.Contains(def.ToolDef().Description, "OUTPUT.") {
			t.Errorf("%s is offered without the shape it answers in", name)
		}

		if !def.Has(Reads) || !def.Has(OwnWriting) {
			t.Errorf("%s does not carry Reads|OwnWriting", name)
		}
	}
}

func TestEachListNamesTheReadUnderIt(t *testing.T) {
	for _, name := range []string{LedgerList, WakeList, StandingList} {
		def, _ := Of(name)
		if !strings.Contains(def.Text, "`"+Read+"`") {
			t.Errorf("%s does not say what reads one of its rows whole", name)
		}
	}

	worker, _ := Of(WorkerList)
	if !strings.Contains(worker.Text, SteerTool) {
		t.Errorf("%s does not say what reaches one of its rows", WorkerList)
	}
}
