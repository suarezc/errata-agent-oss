package runner

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

type scripted struct {
	runner *Runner
	store  *store.Store
	fake   *browser.Fake
	dir    string
	task   store.Task
	step   store.Step

	seat schema.Seat
}

type said struct{ moments []notify.Moment }

func (s *said) Say(moment notify.Moment) { s.moments = append(s.moments, moment) }

func (s *scripted) reach(to notify.Channel) {
	s.runner.Push = notify.Fan{Channels: []notify.Channel{to}}
}

func scriptedStep(t *testing.T, brief string, rules ...model.MockRule) *scripted {
	t.Helper()
	return scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: "Get the order ready", Brief: brief}, rules...)
}

func scriptedStepIn(t *testing.T, in store.StepInput, rules ...model.MockRule) *scripted {
	t.Helper()
	t.Setenv(model.EnvProvider, model.ProviderMock)
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })

	models := model.NewRegistry(nil)
	models.MockRules = rules
	fake := browser.NewFake()

	task, err := db.CreateTask("Get 40 units of FW-220 ready to order.", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	in.TaskID = task.ID
	step, err := db.AddStep(in)
	if err != nil {
		t.Fatal(err)
	}
	return &scripted{
		runner: &Runner{Store: db, Models: models, Browser: fake},
		store:  db, fake: fake, dir: dir, task: task, step: step,
	}
}

const runsAtMost = 200

func (s *scripted) run(t *testing.T) (store.StepStatus, string) {
	return s.runStep(t, s.step, true)
}

func (s *scripted) runStep(t *testing.T, step store.Step, hands bool) (store.StepStatus, string) {
	t.Helper()
	seat := s.seat
	if seat == 0 {
		seat = schema.Agent
		if hands {
			seat = schema.Worker
		}
	}
	ctx := t.Context()
	system := prompts.AgentSystem()
	set := s.runner.tools(s.task.ID, step.ID)
	secrets := s.runner.secretsFor(step.ID)
	defer s.runner.forgetSecrets(step.ID)
	caller := &Caller{
		Store: s.store, Models: s.runner.Models, LogPath: s.runner.logPathOf(step),
		StepID: step.ID, Secrets: secrets, HostedSearch: set.Hosted,
	}
	eventIDs := ids(s.task.ID, step.ID)
	kit := s.runner.OpenHands(s.task, step, caller, set, secrets, system, seat)

	items := []model.Item{model.UserItem("<message>\n" + step.Brief + "\n</message>")}
	if hands && kit.kit.browser == nil {
		if opened, failure := s.runner.openBrowser(ctx, s.task, step, caller,
			eventIDs, secrets, kit.trail); failure == nil {
			kit.kit.browser = opened
			items = append(items, model.UserItem(opened.opening))
		} else if opened != nil {
			opened.close(ctx)
		}
	}
	defer kit.Close(context.WithoutCancel(ctx))

	var said, failed string

	slide := &Window{}
	conv := &Conversation{
		Caller: caller, Seat: model.SeatWorker, IDs: eventIDs, System: system,
		Tools: kit.Defs(), Items: items, Looking: true,
		Parallel: kit.Parallel,
		OnParallel: func(n int) {
			_ = s.store.Append(EventTurnCalls, eventIDs, map[string]any{"n": n})
		},
		Billed: slide.Billed,
	}
	conv.Before = func(ctx context.Context, turn int) Done {

		if turn > runsAtMost {
			failed = "the run took more than the fixtures' turns"
			return Stop
		}
		conv.Tools = kit.Defs()
		if hash, err := turnlog.WriteTools(s.store.DataDir(), s.task.ID, step.ID,
			conv.Tools); err == nil {
			caller.ToolsHash = hash
		}
		if frozen, over := slide.Begin(conv.Items); over {
			before := WindowTokens(conv.Items)
			memo := fmt.Sprintf("%d exchanges of this step were taken out here.",
				len(frozen.Items))
			if slide.Finish(memo, frozen) {
				if done, ready := slide.Take(); ready {
					conv.Items = Apply(conv.Items, done)
					_ = s.store.Append(EventWindowSquashed, eventIDs, map[string]any{
						"items":  len(frozen.Items),
						"before": before, "after": WindowTokens(conv.Items),
					})
				}
			}
		}
		return Go
	}
	conv.OnCall = func(ctx context.Context, call model.FunctionCall) (Answer, Done) {
		if call.Name == schema.TellTool {
			for _, one := range schema.TellCall(call.Arguments).Messages {
				if one.Text != "" {
					said = one.Text
				}
			}
		}
		answer, extra, err := kit.Run(ctx, call)
		if err != nil {
			failed = err.Error()
			return Answer{}, Stop
		}
		return Answer{Output: answer.Output, Recorded: answer.Recorded, Extra: extra}, Go
	}
	conv.OnText = func(_ context.Context, out model.ModelOutput) Done {
		text := strings.TrimSpace(out.Text)
		if text == "" {
			return Stop
		}

		said = kit.Scrub(text)
		if _, err := kit.Told(store.KindAnswer, clipRunes(oneLine(said), 80), said); err != nil {
			return Stop
		}
		return Stop
	}
	conv.OnCallFailed = func(_ context.Context, err error) Done {
		failed = err.Error()
		return Stop
	}
	conv.Run(ctx)
	return s.landed(t, said, failed)
}

func (s *scripted) landed(t *testing.T, said, failed string) (store.StepStatus, string) {
	t.Helper()
	if failed != "" {
		return store.StepFailed, failed
	}
	return store.StepDone, said
}

func (s *scripted) turns(t *testing.T) []turnlog.Turn {
	t.Helper()
	turns, err := turnlog.Read(s.dir, turnlog.StepPath(s.task.ID, s.step.ID))
	if err != nil {
		t.Fatal(err)
	}
	return turns
}

func (s *scripted) promptsAfter(t *testing.T, n int) []string {
	t.Helper()
	out := []string{}
	for _, turn := range s.turns(t) {
		if turn.N > n && turn.Kind == turnlog.KindModel {
			out = append(out, turn.Prompt)
		}
	}
	return out
}
