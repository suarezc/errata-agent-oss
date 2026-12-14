package runner

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func saying(t *testing.T, reply string) *Conversation {
	t.Helper()
	t.Setenv(model.EnvProvider, model.ProviderMock)
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	models := model.NewRegistry(nil)
	models.MockRules = []model.MockRule{{Reply: reply}}
	return &Conversation{
		Caller:  &Caller{Store: db, Models: models},
		Seat:    model.SeatWorker,
		Looking: true,
		Items:   []model.Item{model.UserItem("<message>\ndid you send it?\n</message>")},
		OnCall: func(context.Context, model.FunctionCall) (Answer, Done) {
			t.Fatal("the script made a call")
			return Answer{}, Stop
		},
		OnCallFailed: func(_ context.Context, err error) Done {
			t.Fatalf("the call failed: %v", err)
			return Stop
		},
	}
}

func TestAReplyWithNoCallGoesInTheWindowAsTheAgentsOwnWords(t *testing.T) {
	const said = "I have not sent it yet."
	conv := saying(t, said)

	conv.OnText = func(context.Context, model.ModelOutput) Done {
		last := conv.Items[len(conv.Items)-1]
		if last.Role != model.RoleAssistant || last.Text != said {
			t.Errorf("the words were not in the window when the run ended: %+v", last)
		}
		return Stop
	}
	conv.Run(t.Context())

	if len(conv.Items) != 2 {
		t.Fatalf("window = %d items: %+v", len(conv.Items), conv.Items)
	}
	last := conv.Items[1]
	if last.Role != model.RoleAssistant || last.Text != said {
		t.Errorf("the window does not end on what the agent said: %+v", last)
	}
}

func TestAReplyThatSaidNothingPutsNothingInTheWindow(t *testing.T) {
	conv := saying(t, "")
	conv.OnText = func(context.Context, model.ModelOutput) Done { return Stop }
	conv.Run(t.Context())

	if len(conv.Items) != 1 {
		t.Errorf("window = %d items, want the one it started with: %+v",
			len(conv.Items), conv.Items)
	}
}

func TestTheTurnLogCarriesTheModelsReasoningSummary(t *testing.T) {
	t.Setenv(model.EnvProvider, model.ProviderMock)
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	thinking := []string{"**Reading the page** I looked for the hours.",
		"**Answering** they close at six."}
	models := model.NewRegistry(nil)
	models.MockRules = []model.MockRule{{Reply: "they close at six.", Reasoning: thinking}}
	log := turnlog.StepPath("t1", "s1")
	conv := &Conversation{
		Caller: &Caller{Store: db, Models: models, LogPath: log},
		Seat:   model.SeatWorker,
		Items:  []model.Item{model.UserItem("<message>\nwhen do they close?\n</message>")},
		OnText: func(context.Context, model.ModelOutput) Done { return Stop },
	}
	conv.Run(t.Context())

	turns, err := turnlog.Read(db.DataDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 1 || turns[0].Kind != turnlog.KindModel {
		t.Fatalf("turns = %+v, want the one model line", turns)
	}
	if got := turns[0].Reasoning; len(got) != 2 || got[0] != thinking[0] || got[1] != thinking[1] {
		t.Errorf("the line's reasoning = %q, want both parts in order", got)
	}

	quiet := turnlog.StepPath("t1", "s2")
	silent := model.NewRegistry(nil)
	silent.MockRules = []model.MockRule{{Reply: "they close at six."}}
	conv.Caller = &Caller{Store: db, Models: silent, LogPath: quiet}
	conv.Items = []model.Item{model.UserItem("<message>\nand on Sunday?\n</message>")}
	conv.Run(t.Context())
	line, err := os.ReadFile(filepath.Join(db.DataDir(), quiet))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(line), "reasoning") {
		t.Errorf("a turn with no summary wrote the field anyway: %s", line)
	}
}
