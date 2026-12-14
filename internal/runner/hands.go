package runner

import (
	"context"
	"errors"
	"strings"

	"errata-agent/internal/boxes"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

type Hands struct {
	kit    *instruments
	trail  *Trail
	system string

	opening string
}

func (r *Runner) OpenHands(task store.Task, step store.Step, caller *Caller,
	set *tools.Set, secrets *Secrets, system string, seat schema.Seat) *Hands {

	trail := &Trail{}
	eventIDs := ids(task.ID, step.ID)

	if set != nil {
		set.Seat = seat
	}
	kit := &instruments{
		runner: r, caller: caller, task: task, step: step, eventIDs: eventIDs,
		set: set, trail: trail, secrets: secrets,

		seat: seat,

		saidKind: store.KindAnswer,
	}
	hands := &Hands{kit: kit, trail: trail, system: system}

	if holding(step) {
		if opened, failure := r.openBrowser(withoutWait(context.Background()), task, step, caller,
			eventIDs, secrets, trail); failure == nil {
			kit.browser, hands.opening = opened, opened.opening
		} else if opened != nil {
			opened.close(context.Background())
		}
	}
	return hands
}

func (h *Hands) Opening() string { return h.opening }

func (h *Hands) InChannel(channel string) {
	if h.kit == nil {
		return
	}
	h.kit.channel = channel
	pool := h.kit.runner.Boxes
	if h.kit.set == nil || pool == nil || strings.TrimSpace(channel) == "" {
		return
	}

	h.kit.set.Shell = func(ctx context.Context) (boxes.Session, boxes.Revival, error) {
		return pool.Session(ctx, channel)
	}
	h.kit.set.Bridge = func(ctx context.Context) (string, func()) {
		return h.kit.runner.armBoxCall(ctx, channel)
	}
}

func AgentDefs() []model.ToolDef {
	return SeatDefs(schema.Agent)
}

func SeatDefs(seat schema.Seat) []model.ToolDef {
	return schema.Seated(seat)
}

func (h *Hands) Defs() []model.ToolDef {
	return h.kit.runner.Defs(h.kit.seat)
}

func (h *Hands) Parallel(call model.FunctionCall) bool { return h.kit.parallel(call) }

func (h *Hands) Step() store.Step { return h.kit.step }

var ErrToolFault = errors.New("a tool could not be run")

type ToolFault struct {
	Class   string
	Rule    string
	Summary string
}

func (f *ToolFault) Error() string { return f.Summary }

func (f *ToolFault) Is(target error) bool { return target == ErrToolFault }

func (h *Hands) Run(ctx context.Context, call model.FunctionCall) (Answer, []model.Item, error) {
	out, extra, failure := h.kit.run(ctx, call)
	if failure != nil {
		return Answer{}, nil, &ToolFault{
			Class: failure.Class, Rule: failure.Rule, Summary: failure.Summary,
		}
	}

	return Answer{Output: out.Output, Recorded: out.Recorded, Asked: out.Asked,
		Parks: out.Parks, Line: out.Line}, extra, nil
}

func (h *Hands) Told(kind store.ArtifactKind, title, body string) (store.Artifact, error) {
	return h.ToldThen(kind, title, body, nil)
}

func (h *Hands) ToldThen(kind store.ArtifactKind, title, body string,
	then func(*store.Store, store.Artifact) error) (store.Artifact, error) {

	var told store.Artifact
	err := h.kit.runner.Store.Tx(func(tx *store.Store) error {
		var err error
		told, err = tx.AddArtifact(store.ArtifactInput{
			TaskID:  h.kit.task.ID,
			EntryID: tx.EntryUnder(h.kit.task.ID),
			StepID:  h.kit.step.ID, Kind: kind,
			Title: title, Body: h.kit.runner.scrub(h.kit.step.ID, body),

			Meta: store.WithSources(map[string]any{}, h.trail.Take()),
		})
		if err != nil || then == nil {
			return err
		}
		return then(tx, told)
	})
	if err != nil {
		return store.Artifact{}, err
	}
	return told, nil
}

func (h *Hands) Scrub(text string) string { return h.kit.runner.scrub(h.kit.step.ID, text) }

func (h *Hands) Meter() prompts.Meter { return h.kit.runner.meterOf(h.kit.task, h.kit.step.ID) }

func (h *Hands) Close(ctx context.Context) { h.kit.browser.close(ctx) }

func (h *Hands) Park() {
	if h.kit != nil && h.kit.browser != nil {
		h.kit.browser.parked = true
	}
}
