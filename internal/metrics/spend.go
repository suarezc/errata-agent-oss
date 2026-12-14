package metrics

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

type Spend struct {
	Calls        int     `json:"calls"`
	InputTokens  int     `json:"inputTokens"`
	CachedTokens int     `json:"cachedTokens"`
	OutputTokens int     `json:"outputTokens"`
	CostUSD      float64 `json:"costUsd"`
}

func (s *Spend) add(other Spend) {
	s.Calls += other.Calls
	s.InputTokens += other.InputTokens
	s.CachedTokens += other.CachedTokens
	s.OutputTokens += other.OutputTokens
	s.CostUSD += other.CostUSD
}

type Day struct {
	Day   string           `json:"day"`
	Roles map[string]Spend `json:"roles"`
	Total Spend            `json:"total"`
}

type SpendRollup struct {
	Days  []Day            `json:"days"`
	Roles map[string]Spend `json:"roles"`
	Total Spend            `json:"total"`
}

func SpendOf(db *store.Store, opts Options) (SpendRollup, error) {
	rows, err := db.SpendByDay(runner.EventRequestCompleted,
		stamp(opts.Since), stamp(opts.Until))
	if err != nil {
		return SpendRollup{}, err
	}
	out := SpendRollup{Days: []Day{}, Roles: map[string]Spend{}}
	byDay := map[string]*Day{}
	for _, row := range rows {
		one := spendOfRow(row)
		day, known := byDay[row.Day]
		if !known {
			day = &Day{Day: row.Day, Roles: map[string]Spend{}}
			byDay[row.Day] = day
		}
		held := day.Roles[row.Role]
		held.add(one)
		day.Roles[row.Role] = held
		day.Total.add(one)

		role := out.Roles[row.Role]
		role.add(one)
		out.Roles[row.Role] = role
		out.Total.add(one)
	}
	for _, day := range byDay {
		out.Days = append(out.Days, *day)
	}
	sort.SliceStable(out.Days, func(i, j int) bool { return out.Days[i].Day > out.Days[j].Day })
	return out, nil
}

func (s Spend) Tokens() int { return s.InputTokens + s.OutputTokens }

func (s Spend) CachedShare() float64 {
	if s.InputTokens == 0 {
		return 0
	}
	return float64(s.CachedTokens) / float64(s.InputTokens)
}

func (r SpendRollup) Seats() []string {
	out := make([]string, 0, len(r.Roles))
	for role, spend := range r.Roles {
		if spend.Tokens() > 0 {
			out = append(out, role)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		return r.Roles[out[i]].Tokens() > r.Roles[out[j]].Tokens()
	})
	return out
}

func bySpend(byRole map[string]Spend) string {
	seats := SpendRollup{Roles: byRole}.Seats()
	parts := make([]string, 0, len(seats))
	for _, seat := range seats {
		parts = append(parts, fmt.Sprintf("%s %s %s", seat,
			Tokens(byRole[seat].Tokens()), Money(byRole[seat].CostUSD)))
	}
	return strings.Join(parts, " · ")
}

func SpendTable(rollup SpendRollup) string {
	seats := rollup.Seats()
	if len(seats) == 0 {
		return "No model call in this window filed a token count."
	}
	table := Table{Head: append(append([]string{"day"}, seats...),
		"tokens", "cached", "calls", "cost")}
	for _, day := range rollup.Days {
		row := []string{day.Day}
		for _, seat := range seats {
			if held, known := day.Roles[seat]; known {
				row = append(row, Tokens(held.Tokens()))
				continue
			}
			row = append(row, "—")
		}
		table.Rows = append(table.Rows, append(row,
			Tokens(day.Total.Tokens()), Percent(day.Total.CachedShare()),
			itoa(day.Total.Calls), Money(day.Total.CostUSD)))
	}
	row := []string{"all"}
	for _, seat := range seats {
		row = append(row, Tokens(rollup.Roles[seat].Tokens()))
	}
	table.Rows = append(table.Rows, append(row,
		Tokens(rollup.Total.Tokens()), Percent(rollup.Total.CachedShare()),
		itoa(rollup.Total.Calls), Money(rollup.Total.CostUSD)))
	return table.String()
}

func (t *Task) spent(role, name string, input, cached, output int) {
	if t.SpendByRole == nil {
		t.SpendByRole = map[string]Spend{}
	}
	held := t.SpendByRole[role]
	held.add(Spend{
		Calls: 1, InputTokens: input, CachedTokens: cached, OutputTokens: output,
		CostUSD: model.Cost(model.RateFor(name), input, cached, output),
	})
	t.SpendByRole[role] = held
}

func spendOfRow(row store.SpendRow) Spend {
	return Spend{
		Calls: row.Calls, InputTokens: row.InputTokens,
		CachedTokens: row.CachedTokens, OutputTokens: row.OutputTokens,
		CostUSD: model.Cost(model.RateFor(row.Model),
			row.InputTokens, row.CachedTokens, row.OutputTokens),
	}
}

func stamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format("2006-01-02T15:04:05.000") + "Z"
}
