package runner

import (
	"context"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
)

// Toolset is the tools one kind of instance offers: which of the shared
// table's tools it keeps for a seat, and tools of its own that it runs itself.
// A Runner with no Toolset offers the whole table.
type Toolset interface {
	Keeps(seat schema.Seat, name string) bool
	Own(seat schema.Seat) []model.ToolDef
	// Run answers a call to one of its own tools; handled is false for any other.
	Run(ctx context.Context, seat schema.Seat, call model.FunctionCall) (output string, handled bool)
}

// Offers reports whether the seat is offered the tool by that name.
func (r *Runner) Offers(seat schema.Seat, name string) bool {
	if r.Toolset == nil {
		return true
	}
	if r.Toolset.Keeps(seat, name) {
		return true
	}
	for _, def := range r.Toolset.Own(seat) {
		if def.Name == name {
			return true
		}
	}
	return false
}

func (r *Runner) kept(seat schema.Seat, defs []model.ToolDef) []model.ToolDef {
	if r.Toolset == nil {
		return defs
	}
	out := make([]model.ToolDef, 0, len(defs))
	for _, def := range defs {
		if r.Toolset.Keeps(seat, def.Name) {
			out = append(out, def)
		}
	}
	return append(out, r.Toolset.Own(seat)...)
}
