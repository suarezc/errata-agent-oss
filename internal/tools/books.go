package tools

import (
	"sort"
	"strings"
	"time"

	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const RowChars = 80

func ListLedger(db *store.Store) string {
	rows, _, err := Books(db)
	if err != nil {
		return schema.Answer(schema.LedgerListResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Detail: err.Error()})
	}
	return schema.Answer(schema.LedgerListResult{Status: schema.StatusOK,
		Open: len(rows), Entries: rows})
}

// Books returns the open entries, the owner's first, each with the wakes and
// workers set for it, and the standing wakes no open entry names.
func Books(db *store.Store) ([]schema.LedgerRow, []schema.WakeRow, error) {
	entries, err := db.OpenEntries()
	if err != nil {
		return nil, nil, err
	}
	wakes, err := db.StandingWakes()
	if err != nil {
		return nil, nil, err
	}
	workers, err := liveWorkers(db)
	if err != nil {
		return nil, nil, err
	}
	zone := OwnerZone(db)
	open := map[string]bool{}
	for _, entry := range entries {
		open[entry.ID] = true
	}
	rows := make([]schema.LedgerRow, 0, len(entries))
	for _, holder := range []string{store.HolderOwner, store.HolderYou} {
		for _, entry := range entries {
			if entry.Holder() != holder {
				continue
			}
			row := schema.LedgerRow{
				Entry:  entry.ID,
				Status: string(entry.Status),
				Holder: holder,
				Task:   entry.TaskID,
				Title:  clip(oneLine(entry.Title), RowChars),
			}
			for _, wake := range wakes {
				if wake.EntryID == entry.ID {
					row.Wakes = append(row.Wakes, wakeRow(wake, zone))
				}
			}
			for _, step := range workers {
				if step.EntryID == entry.ID {
					row.Workers = append(row.Workers, workerRow(step, zone))
				}
			}
			rows = append(rows, row)
		}
	}
	loose := []schema.WakeRow{}
	for _, wake := range wakes {
		if !open[wake.EntryID] {
			loose = append(loose, wakeRow(wake, zone))
		}
	}
	return rows, loose, nil
}

func ListWakes(db *store.Store) string {
	wakes, err := db.StandingWakes()
	if err != nil {
		return schema.Answer(schema.WakeListResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Detail: err.Error()})
	}
	zone := OwnerZone(db)
	rows := make([]schema.WakeRow, 0, len(wakes))
	for _, wake := range wakes {
		rows = append(rows, wakeRow(wake, zone))
	}
	return schema.Answer(schema.WakeListResult{Status: schema.StatusOK,
		Standing: len(rows), Wakes: rows})
}

func wakeRow(wake store.Wake, zone string) schema.WakeRow {
	row := schema.WakeRow{
		Wake:    wake.ID,
		Kind:    string(wake.Kind),
		At:      prompts.Stamp(wake.At, zone),
		Every:   wake.Every,
		Trigger: oneLine(wake.Trigger),
		Prompt:  clip(oneLine(wake.Prompt), RowChars),
		Entry:   wake.EntryID,
	}
	if wake.Watching() {
		row.Watch = clip(oneLine(wake.Watch), RowChars)
		row.Stop = oneLine(wake.Stop)
		row.Verdict, row.Falses = wake.Verdict, wake.Falses
		if wake.JudgedAt != "" {
			row.Judged = prompts.Stamp(wake.JudgedAt, zone)
		}
	}
	return row
}

// liveWorkers returns the running and parked workers, the first started first.
func liveWorkers(db *store.Store) ([]store.Step, error) {
	claimed, err := db.ClaimedSteps()
	if err != nil {
		return nil, err
	}
	parked, err := db.ParkedSteps()
	if err != nil {
		return nil, err
	}
	steps := []store.Step{}
	for _, step := range append(claimed, parked...) {
		if step.Kind == store.KindWorker {
			steps = append(steps, step)
		}
	}
	sort.SliceStable(steps, func(i, j int) bool {
		if steps[i].CreatedAt != steps[j].CreatedAt {
			return steps[i].CreatedAt < steps[j].CreatedAt
		}
		return steps[i].ID < steps[j].ID
	})
	return steps, nil
}

func ListWorkers(db *store.Store) string {
	steps, err := liveWorkers(db)
	if err != nil {
		return schema.Answer(schema.WorkerListResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Detail: err.Error()})
	}
	zone := OwnerZone(db)
	rows := make([]schema.WorkerRow, 0, len(steps))
	running, standing := 0, 0
	for _, step := range steps {
		if _, ok := store.ParkedAt(step); ok {
			standing++
		} else if step.Status == store.StepClaimed {
			running++
		}
		rows = append(rows, workerRow(step, zone))
	}
	return schema.Answer(schema.WorkerListResult{Status: schema.StatusOK,
		Running: running, Parked: standing, Workers: rows})
}

func workerRow(step store.Step, zone string) schema.WorkerRow {
	row := schema.WorkerRow{
		Worker: step.ID,
		Title:  clip(oneLine(step.Title), RowChars),
		Status: string(step.Status),
		Task:   step.TaskID,
		Entry:  step.EntryID,
	}
	if at, ok := store.ParkedAt(step); ok {
		row.ParkedAt = prompts.InZone(at, zone).Format(prompts.MomentFormat)
		row.Retires = prompts.InZone(at.Add(store.ParkExpiry()), zone).Format(prompts.MomentFormat)
	}
	browserRow(&row, store.BrowserOf(step), zone)
	return row
}

func browserRow(row *schema.WorkerRow, held store.BrowserWait, zone string) {
	moment := func(at time.Time) string {
		if at.IsZero() {
			return ""
		}
		return prompts.InZone(at, zone).Format(prompts.MomentFormat)
	}
	if held.Wait == "" {
		row.Browser = held.Kind
		return
	}
	row.BrowserWait, row.WaitSince, row.Misses = held.Wait, moment(held.Since), held.Misses
	for _, hold := range held.HeldBy {
		row.HeldBy = append(row.HeldBy, schema.BrowserHolder{
			Worker: hold.Step, Browser: hold.Kind, Since: moment(hold.Since)})
	}
}

func ListStanding(db *store.Store) string {
	documents, err := db.StandingWindow(store.StandingWindowSize)
	if err != nil {
		return schema.Answer(schema.StandingListResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Detail: err.Error()})
	}
	held, err := db.CountStanding()
	if err != nil {
		return schema.Answer(schema.StandingListResult{Status: schema.StatusError,
			Reason: schema.ReasonStoreError, Detail: err.Error()})
	}
	zone := OwnerZone(db)
	rows := make([]schema.StandingRow, 0, len(documents))
	for _, document := range documents {
		rows = append(rows, schema.StandingRow{
			Document: document.ID,
			Title:    oneLine(document.Title),
			Kind:     document.Kind,
			Type:     document.Type,
			Status:   document.Status,
			Updated:  prompts.Stamp(document.UpdatedAt, zone),
		})
	}
	return schema.Answer(schema.StandingListResult{Status: schema.StatusOK,
		Held: held, Documents: rows})
}

func blocking(db *store.Store, id string) []string {
	entries, err := db.OpenEntries()
	if err != nil {
		return nil
	}
	var out []string
	for _, entry := range entries {
		for _, waits := range entry.BlockedBy {

			if db.ResolveID(strings.TrimSpace(waits)) == id {
				out = append(out, entry.ID)
				break
			}
		}
	}
	return out
}
