package trial

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"errata-agent/internal/metrics"
)

func LoadRecords(dir string) ([]Record, error) {
	names, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(names)
	out := make([]Record, 0, len(names))
	for _, name := range names {
		raw, err := os.ReadFile(name)
		if err != nil {
			return nil, err
		}
		var record Record
		if err := json.Unmarshal(raw, &record); err != nil {
			return nil, fmt.Errorf("%s is not a trial record: %w", name, err)
		}
		if record.TaskID == "" && record.Name == "" {
			continue
		}
		out = append(out, record)
	}
	return out, nil
}

func (r Record) Calls() int {
	if r.Metrics != nil {
		return r.Metrics.Calls
	}
	return r.Usage.ModelCalls
}

func (r Record) ActionCount() int {
	if r.Metrics != nil {
		return r.Metrics.Actions
	}
	return r.Usage.Actions
}

func (r Record) Keys() int {
	if r.Metrics != nil {
		return r.Metrics.KeyPresses
	}
	return 0
}

func (r Record) FoundBy() map[string]int {
	if r.Metrics == nil {
		return nil
	}
	return r.Metrics.FoundBy
}

func (r Record) Closed() bool { return r.Status == StatusClosed }

func (r Record) Stalled() bool { return r.Metrics != nil && r.Metrics.StalledClosed }

func (r Record) ClosedClean() bool { return r.Closed() && !r.Stalled() }

func (r Record) StatusLine() string {
	if r.Stalled() {
		return r.Status + " (stalled)"
	}
	return r.Status
}

func (r Record) Fixture() string { return Fixture(r.Name) }

type Totals struct {
	Runs   int `json:"runs"`
	Closed int `json:"closed"`

	Clean  int `json:"clean"`
	Passed int `json:"passed"`
	Checks int `json:"checks"`

	RoadPassed int   `json:"recordPassed"`
	RoadChecks int   `json:"recordChecks"`
	Calls      int   `json:"calls"`
	Actions    int   `json:"actions"`
	Keys       int   `json:"keys"`
	WallMs     int64 `json:"wallMs"`

	FoundBy map[string]int `json:"foundBy"`
}

func (t *Totals) Add(record Record) {
	t.Runs++
	if record.Closed() {
		t.Closed++
	}
	if record.ClosedClean() {
		t.Clean++
	}
	passed, checks := record.Checks()
	t.Passed, t.Checks = t.Passed+passed, t.Checks+checks
	roadPassed, roadChecks := record.RoadChecks()
	t.RoadPassed, t.RoadChecks = t.RoadPassed+roadPassed, t.RoadChecks+roadChecks
	t.Calls += record.Calls()
	t.Actions += record.ActionCount()
	t.Keys += record.Keys()
	t.WallMs += record.WallMs
	for name, count := range record.FoundBy() {
		if t.FoundBy == nil {
			t.FoundBy = map[string]int{}
		}
		t.FoundBy[name] += count
	}
}

type Group struct {
	Name    string   `json:"name"`
	Totals  Totals   `json:"totals"`
	Records []Record `json:"records,omitempty"`
}

func ByLabel(records []Record) []Group {
	return group(records, func(r Record) string { return r.Label })
}

func ByFixture(records []Record) []Group {
	return group(records, func(r Record) string { return r.Fixture() })
}

func group(records []Record, key func(Record) string) []Group {
	at := map[string]int{}
	out := []Group{}
	for _, record := range records {
		name := strings.TrimSpace(key(record))
		if name == "" {
			name = "(unlabelled)"
		}
		index, found := at[name]
		if !found {
			at[name] = len(out)
			index = len(out)
			out = append(out, Group{Name: name})
		}
		out[index].Totals.Add(record)
		out[index].Records = append(out[index].Records, record)
	}
	return out
}

func TrialsTable(records []Record) string {
	groups := ByLabel(records)
	if len(groups) == 0 {
		return "No trial records."
	}
	out := &strings.Builder{}
	for i, group := range groups {
		if i > 0 {
			fmt.Fprintln(out)
		}
		total := group.Totals
		fmt.Fprintf(out, "%s — %d run(s), %d closed (%d clean), ledger %d/%d, "+
			"record %d/%d, %d calls, %d actions, %d keys, %s\n",
			group.Name, total.Runs, total.Closed, total.Clean,
			total.Passed, total.Checks, total.RoadPassed, total.RoadChecks,
			total.Calls, total.Actions, total.Keys, metrics.Wall(total.WallMs))
		table := metrics.Table{Head: []string{"name", "task", "status", "ledger",
			"record", "calls", "actions", "keys", "wall", "site"}}
		for _, record := range group.Records {
			passed, checks := record.Checks()
			roadPassed, roadChecks := record.RoadChecks()
			table.Rows = append(table.Rows, []string{
				record.Name, record.TaskID, record.StatusLine(),
				fmt.Sprintf("%d/%d", passed, checks),
				fmt.Sprintf("%d/%d", roadPassed, roadChecks),
				itoa(record.Calls()), itoa(record.ActionCount()), itoa(record.Keys()),
				record.Wall, record.LedgerSite(),
			})
		}
		fmt.Fprintln(out, indent(table.String(), "  "))
	}
	return strings.TrimRight(out.String(), "\n")
}

func CompareTable(records []Record, labels []string) string {
	wanted := map[string]int{}
	for i, label := range labels {
		wanted[strings.TrimSpace(label)] = i
	}
	kept := records
	if len(wanted) > 0 {
		kept = kept[:0:0]
		for _, record := range records {
			if _, found := wanted[strings.TrimSpace(record.Label)]; found {
				kept = append(kept, record)
			}
		}
	}
	fixtures := ByFixture(kept)
	if len(fixtures) == 0 {
		return "Nothing to compare."
	}
	out := &strings.Builder{}
	for i, fixture := range fixtures {
		if i > 0 {
			fmt.Fprintln(out)
		}
		fmt.Fprintf(out, "%s\n", fixture.Name)
		conditions := ByLabel(fixture.Records)
		if len(wanted) > 0 {
			sort.SliceStable(conditions, func(a, b int) bool {
				return wanted[conditions[a].Name] < wanted[conditions[b].Name]
			})
		}
		table := metrics.Table{Head: []string{"condition", "runs", "closed", "clean",
			"ledger", "record", "calls", "actions", "keys", "wall", "found by"}}
		for _, condition := range conditions {
			total := condition.Totals
			table.Rows = append(table.Rows, []string{
				condition.Name, itoa(total.Runs), itoa(total.Closed), itoa(total.Clean),
				fmt.Sprintf("%d/%d", total.Passed, total.Checks),
				fmt.Sprintf("%d/%d", total.RoadPassed, total.RoadChecks),
				mean(total.Calls, total.Runs), mean(total.Actions, total.Runs),
				mean(total.Keys, total.Runs),
				metrics.Wall(total.WallMs / int64(max(total.Runs, 1))),
				foundLine(total.FoundBy),
			})
		}
		fmt.Fprintln(out, indent(table.String(), "  "))
	}
	return strings.TrimRight(out.String(), "\n")
}

func mean(total, runs int) string {
	if runs <= 0 {
		return "0"
	}
	return fmt.Sprintf("%.1f", float64(total)/float64(runs))
}

func foundLine(counts map[string]int) string {
	if len(counts) == 0 {
		return ""
	}
	names := make([]string, 0, len(counts))
	for name := range counts {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if counts[names[i]] != counts[names[j]] {
			return counts[names[i]] > counts[names[j]]
		}
		return names[i] < names[j]
	})
	parts := make([]string, 0, len(names))
	for _, name := range names {
		parts = append(parts, fmt.Sprintf("%s %d", name, counts[name]))
	}
	return strings.Join(parts, ", ")
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }

func indent(text, by string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = by + line
	}
	return strings.Join(lines, "\n")
}
