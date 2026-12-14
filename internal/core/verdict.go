package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/turnlog"
)

// VerdictSeat is the seat the verdict step runs on. Its model and effort are
// model.EnvVerdictModel and model.EnvVerdictEffort.
const VerdictSeat = model.SeatVerdict

// VerdictTools are the reads the verdict step holds: no browser, no writes,
// no `tell`, no hiring and no clock.
var VerdictTools = []string{schema.Read, schema.SearchRecord, schema.SQL, schema.Web,
	schema.Open}

// VerdictCalls caps the model calls of one verdict step.
const VerdictCalls = 8

type Verdict struct {
	Trigger string   `json:"trigger"`
	Stop    bool     `json:"stop"`
	Why     string   `json:"why"`
	Read    []string `json:"read"`
	Calls   int      `json:"calls"`
	Tools   int      `json:"tools"`
}

func (c *Core) verdictDefs() []model.ToolDef {
	web := c.search(VerdictSeat).Offers()
	defs := []model.ToolDef{}
	for _, name := range VerdictTools {
		if name == schema.Web && !web {
			continue
		}
		if def, known := schema.Of(name); known {
			defs = append(defs, def.ToolDef())
		}
	}
	return append(defs, prompts.VerdictDef())
}

// Judge runs the verdict step for wake at at. It writes the step's turns and
// reads, and no watch.judged event.
func (c *Core) Judge(ctx context.Context, wake store.Wake, at time.Time) Verdict {
	return c.judge(ctx, wake, at)
}

// judge is the verdict step: one model conversation, off the loop's window,
// that settles a watch's trigger and stop condition at the fire at.
func (c *Core) judge(ctx context.Context, wake store.Wake, at time.Time) Verdict {
	ids := store.EventIDs{TaskID: wake.TaskID}
	search := c.search(VerdictSeat)
	hosted, domains := c.hosted(VerdictSeat)
	caller := &runner.Caller{Store: c.Store, Models: c.Models,
		LogPath: turnlog.WatchPath(wake.ID), LogSeat: turnlog.SeatVerdict,
		HostedSearch: hosted, WebDomains: domains}
	set := &tools.Set{Store: c.Store, TaskID: wake.TaskID, Web: search.Searcher(),
		Hosted: search.Hosted(), Seat: schema.Agent}

	lastID, lastTitle, lastBody := "", "", ""
	if last, err := c.Store.WatchArtifacts(wake.ID, 1); err == nil && len(last) == 1 {
		lastID, lastTitle, lastBody = last[0].ID, last[0].Title, last[0].Body
	}
	items := []model.Item{model.UserItem(prompts.VerdictAsk(wake.ID,
		prompts.InZone(at, c.ownerZone()).Format(prompts.MomentFormat),
		wake.Watch, wake.Trigger, wake.Stop, lastID, lastTitle, lastBody))}
	defs := c.verdictDefs()
	held := map[string]bool{}
	for _, def := range defs {
		held[def.Name] = true
	}

	used := 0
	for call := 1; call <= VerdictCalls; call++ {
		out, err := caller.Turn(ctx, VerdictSeat, ids, prompts.VerdictSystem(), items, defs)
		if err != nil {
			return Verdict{Trigger: store.VerdictUnreadable, Calls: call, Tools: used,
				Why: "the verdict step's model call failed: " + err.Error()}
		}
		for _, carried := range out.Carry {
			items = append(items, model.Item{Opaque: carried})
		}
		if len(out.Calls) == 0 && strings.TrimSpace(out.Text) != "" {
			items = append(items, model.AssistantItem(out.Text))
		}
		for _, fc := range out.Calls {
			if fc.Name == prompts.VerdictTool {
				verdict, fault := readVerdict(fc.Arguments)
				if fault == "" {
					verdict.Calls, verdict.Tools = call, used
					return verdict
				}
				items = append(items, model.CallItem(fc), model.OutputItem(fc.ID, fault))
				continue
			}
			output := fmt.Sprintf("%s %q here — the tools are %s.", tools.NoSuchTool,
				fc.Name, strings.Join(schema.Names(defs), ", "))
			if held[fc.Name] {
				started := time.Now()
				answer, err := set.Call(ctx, fc.Name, fc.Arguments)
				if err != nil {
					answer = "the tool failed: " + err.Error()
				}
				output = answer
				caller.Tool(ids, fc.Name, string(fc.Arguments), output, time.Since(started))
				used++
			}
			items = append(items, model.CallItem(fc), model.OutputItem(fc.ID, output))
		}
	}
	return Verdict{Trigger: store.VerdictUnreadable, Calls: VerdictCalls, Tools: used,
		Why: fmt.Sprintf("the verdict step gave no verdict in %d model calls", VerdictCalls)}
}

func readVerdict(arguments json.RawMessage) (Verdict, string) {
	var in prompts.VerdictArgs
	if err := json.Unmarshal(arguments, &in); err != nil {
		return Verdict{}, "the verdict was not read: " + err.Error()
	}
	switch in.Trigger {
	case store.VerdictTrue, store.VerdictFalse, store.VerdictUnreadable:
	default:
		return Verdict{}, fmt.Sprintf("the verdict was not read: trigger is %q, and it is "+
			"true, false or unreadable", in.Trigger)
	}
	if in.Read == nil {
		in.Read = []string{}
	}
	return Verdict{Trigger: in.Trigger, Stop: in.Stop, Why: oneLine(in.Why),
		Read: in.Read}, ""
}
