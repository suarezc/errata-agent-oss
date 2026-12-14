package runner

import (
	"context"
	"strings"

	"errata-agent/internal/store"
)

// A worker's box is leased to its own channel at its first command and is
// destroyed when the worker ends; a parked worker keeps it (docs/BOX.md).
const workerChannelPrefix = "worker/"

func WorkerChannel(stepID string) string { return workerChannelPrefix + strings.TrimSpace(stepID) }

const EventWorkerBoxFreed = "worker.box_freed"

func (r *Runner) FreeWorkerBox(ctx context.Context, step store.Step, why string) {
	if r.Boxes == nil || r.Store == nil {
		return
	}
	box, held, err := r.Store.BoxOfChannel(WorkerChannel(step.ID))
	if err != nil || !held {
		return
	}
	r.freeBox(ctx, box, store.EventIDs{TaskID: step.TaskID, StepID: step.ID}, why)
}

// FreeWorkerBoxes destroys every box still leased to a worker. Workers do not
// outlive the process, so at start every such box is left over.
func (r *Runner) FreeWorkerBoxes(ctx context.Context, why string) int {
	if r.Boxes == nil || r.Store == nil {
		return 0
	}
	leased, err := r.Store.BoxesIn(store.BoxLeased)
	if err != nil {
		return 0
	}
	freed := 0
	for _, box := range leased {
		stepID, found := strings.CutPrefix(box.Channel, workerChannelPrefix)
		if !found {
			continue
		}
		ids := store.EventIDs{StepID: stepID}
		if step, err := r.Store.GetStep(stepID); err == nil {
			ids.TaskID = step.TaskID
		}
		r.freeBox(ctx, box, ids, why)
		freed++
	}
	return freed
}

func (r *Runner) freeBox(ctx context.Context, box store.Box, ids store.EventIDs, why string) {
	payload := map[string]any{"vmid": box.VMID, "channel": box.Channel, "why": why}
	if err := r.Boxes.Release(context.WithoutCancel(ctx), box.VMID, why); err != nil {
		payload["error"] = err.Error()
	}
	_ = r.Store.Append(EventWorkerBoxFreed, ids, payload)
}
