package metrics

import (
	"fmt"
	"sort"
	"strings"
	"time"
)

type Table struct {
	Head []string
	Rows [][]string
}

func (t Table) String() string {
	widths := make([]int, len(t.Head))
	for i, cell := range t.Head {
		widths[i] = len([]rune(cell))
	}
	for _, row := range t.Rows {
		for i, cell := range row {
			if i < len(widths) && len([]rune(cell)) > widths[i] {
				widths[i] = len([]rune(cell))
			}
		}
	}
	lines := []string{line(t.Head, widths)}
	rule := make([]string, len(widths))
	for i, width := range widths {
		rule[i] = strings.Repeat("─", width)
	}
	lines = append(lines, line(rule, widths))
	for _, row := range t.Rows {
		lines = append(lines, line(row, widths))
	}
	return strings.Join(lines, "\n")
}

func line(cells []string, widths []int) string {
	out := make([]string, 0, len(cells))
	for i, cell := range cells {
		width := 0
		if i < len(widths) {
			width = widths[i]
		}
		pad := width - len([]rune(cell))
		if pad < 0 {
			pad = 0
		}
		out = append(out, cell+strings.Repeat(" ", pad))
	}
	return strings.TrimRight(strings.Join(out, "  "), " ")
}

func TasksTable(tasks []Task) string {
	table := Table{Head: []string{"id", "when", "status", "wall", "calls", "actions",
		"keys", "tokens", "cost", "waste%", "first-try", "goal"}}
	for _, task := range tasks {
		table.Rows = append(table.Rows, []string{
			task.ID, day(task.CreatedAt), task.StatusLine(), Wall(task.WallMs),
			itoa(task.Calls), itoa(task.Actions), itoa(task.KeyPresses),
			Tokens(task.InputTokens + task.CachedTokens + task.OutputTokens),
			Money(task.CostUSD), Percent(task.Waste.WasteCallShare),
			FirstTry(task.Waste.FirstTryRate, task.Actions),
			clip(task.Goal, 60),
		})
	}
	if len(table.Rows) == 0 {
		return "No tasks."
	}
	return table.String()
}

func Rollup(task Task) string {
	out := &strings.Builder{}
	fmt.Fprintf(out, "%s · %s · %s\n", task.ID, task.StatusLine(), clip(task.Goal, 100))
	line := "  " + day(task.CreatedAt) + " · " + Wall(task.WallMs)
	if task.Commit != "" {
		line += " · built at " + task.Commit
	}
	if task.Label != "" {
		line += " · " + task.Label
	}
	if task.Condition != "" {
		line += " · " + task.Condition
	}
	fmt.Fprintln(out, line)

	fmt.Fprintf(out, "\n  calls %d (%s) · tools %d · actions %d\n",
		task.Calls, byCount(task.CallsByRole), task.ToolCalls, task.Actions)
	fmt.Fprintf(out, "  keys %d · typed %d · looks %d · steps %d (%s)\n",
		task.KeyPresses, task.Typed, task.Looks, task.Steps,
		byCount(task.StepsByKind))
	fmt.Fprintf(out, "  unexpressed %d\n", task.Unexpressed)
	fmt.Fprintf(out, "  tokens %s in (%s cached) / %s out · ~%s at API rates\n",
		Tokens(task.InputTokens), Tokens(task.CachedTokens), Tokens(task.OutputTokens),
		Money(task.CostUSD))
	if seats := bySpend(task.SpendByRole); seats != "" {
		fmt.Fprintf(out, "  by seat %s\n", seats)
	}
	if task.VaultRequests.Asked > 0 || task.VaultRequests.Refused > 0 {
		fmt.Fprintf(out, "  vault requests %d asked / %d filled / %d refused\n",
			task.VaultRequests.Asked, task.VaultRequests.Filled,
			task.VaultRequests.Refused)
	}
	if task.Logins.Refused > 0 {
		fmt.Fprintf(out, "  logins %d refused off their own site\n", task.Logins.Refused)
	}
	if task.Recipes.Hinted > 0 {
		fmt.Fprintf(out, "  recipes: hinted %d\n", task.Recipes.Hinted)
	}
	if task.Addressed.Actions > 0 {
		fmt.Fprintf(out, "  addressed %d actions · %d controls with an address · %s\n",
			task.Addressed.Actions, task.Addressed.Found, Wall(task.Addressed.MS))
	}

	fmt.Fprintf(out, "\n  wall — %s\n", Wall(task.WallMs))
	split := task.WallSplit
	parts := []struct {
		name string
		ms   int64
	}{
		{"model", split.Model}, {"browser", split.Browser}, {"tools", split.Tools},
		{"dispatch", split.Dispatch}, {"other", split.Other},
	}

	var whole int64
	for _, part := range parts {
		whole += part.ms
	}
	for _, part := range parts {
		fmt.Fprintf(out, "    %-9s %8s  %s\n", part.name, Wall(part.ms),
			bar(part.ms, whole))
	}

	if len(task.FoundBy) > 0 {
		fmt.Fprintln(out, "\n  found by")
		for _, pair := range sorted(task.FoundBy) {
			fmt.Fprintf(out, "    %-16s %d\n", pair.name, pair.count)
		}
	}

	fmt.Fprint(out, WasteBlock(task))

	if len(task.StepsDetail) > 0 {
		fmt.Fprintln(out, "\n  steps")
		table := Table{Head: []string{"id", "kind", "status", "calls", "actions",
			"wall", "title", "summary"}}
		for _, step := range task.StepsDetail {
			table.Rows = append(table.Rows, []string{
				step.ID, step.Kind, step.Status, itoa(step.Calls), itoa(step.Actions),
				Wall(step.WallMs), clip(step.Title, 40), clip(step.Summary, 60),
			})
		}
		fmt.Fprintln(out, indent(table.String(), "    "))
	}

	if task.Ledger != nil && len(task.Ledger.Checks) > 0 {
		fmt.Fprintf(out, "\n  ledger %d/%d", task.Ledger.Passed, task.Ledger.Total)
		if task.Ledger.Site != "" {
			fmt.Fprintf(out, " at %s", task.Ledger.Site)
		}
		fmt.Fprintln(out)
		for _, check := range task.Ledger.Checks {
			mark := "·"
			if !check.Passed {
				mark = "✗"
			}
			fmt.Fprintf(out, "    %s %s — %s %s, got %s\n", mark, check.Name,
				check.Path, check.Want, clip(check.Got, 60))
		}
	}
	return out.String()
}

func bar(part, whole int64) string {
	if whole <= 0 || part <= 0 {
		return ""
	}
	blocks := int(float64(part) / float64(whole) * 20)
	if blocks < 1 {
		blocks = 1
	}
	if blocks > 20 {
		blocks = 20
	}
	return strings.Repeat("█", blocks)
}

func indent(text, by string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = by + line
	}
	return strings.Join(lines, "\n")
}

type pair struct {
	name  string
	count int
}

func sorted(counts map[string]int) []pair {
	out := make([]pair, 0, len(counts))
	for name, count := range counts {
		out = append(out, pair{name, count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].count != out[j].count {
			return out[i].count > out[j].count
		}
		return out[i].name < out[j].name
	})
	return out
}

func byCount(counts map[string]int) string {
	if len(counts) == 0 {
		return "none"
	}
	parts := []string{}
	for _, pair := range sorted(counts) {
		parts = append(parts, fmt.Sprintf("%s %d", pair.name, pair.count))
	}
	return strings.Join(parts, ", ")
}

func itoa(n int) string { return fmt.Sprintf("%d", n) }

func Tokens(n int) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(n)/1e6)
	case n >= 10_000:
		return fmt.Sprintf("%dk", n/1000)
	case n >= 1_000:
		return fmt.Sprintf("%.1fk", float64(n)/1000)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func Money(dollars float64) string {
	if dollars > 0 && dollars < 0.01 {
		return fmt.Sprintf("$%.4f", dollars)
	}
	return fmt.Sprintf("$%.2f", dollars)
}

func Wall(ms int64) string {
	if ms <= 0 {
		return "0s"
	}
	return (time.Duration(ms) * time.Millisecond).Truncate(time.Second).String()
}

func day(at string) string {
	if parsed, ok := ParseTime(at); ok {
		return parsed.Format("2006-01-02 15:04")
	}
	return at
}

func WasteBlock(task Task) string {
	waste := task.Waste
	out := &strings.Builder{}
	fmt.Fprintf(out, "\n  do-overs — %s of calls wasted, %s of hands acted first time\n",
		Percent(waste.WasteCallShare), FirstTry(waste.FirstTryRate, task.Actions))
	if waste.Clean() {
		fmt.Fprintln(out, "    nothing was done twice")
		return out.String()
	}
	for _, part := range WasteParts(waste) {
		if part.Count == 0 {
			continue
		}
		fmt.Fprintf(out, "    %-18s %d\n", part.Name, part.Count)
	}
	return out.String()
}

type WastePart struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

func WasteParts(waste Waste) []WastePart {
	return []WastePart{
		{"refused hands", waste.RefusedHands},
		{"repeated hands", waste.RepeatedHands},
		{"guard mismatches", waste.GuardMismatches},
		{"parse retries", waste.ParseRetries},
		{"calls failed", waste.RequestFailed},
	}
}

func Percent(share float64) string {
	return fmt.Sprintf("%.0f%%", share*100)
}

func FirstTry(rate float64, actions int) string {
	if actions <= 0 {
		return "—"
	}
	return Percent(rate)
}

func UsesTables(tasks []Task) string {
	out := &strings.Builder{}
	keys, single := 0, 0
	for _, task := range tasks {
		keys += task.KeyPresses
		single += task.SingleKeyPresses
	}
	hinted, told := 0, 0
	for _, task := range tasks {
		hinted += task.Recipes.Hinted
		if task.Recipes.Hinted > 0 {
			told++
		}
	}
	fmt.Fprintf(out, "%s over %s · %d key presses, %d of them one character\n",
		plural(len(tasks), "task"), plural(daysOf(tasks), "day"), keys, single)

	fmt.Fprintf(out, "recipes: %s handed to %s\n",
		plural(hinted, "hint"), plural(told, "task"))

	fmt.Fprint(out, "\n  tools the model called\n")
	fmt.Fprintln(out, indent(usedTable("tool", tasks, func(t Task) map[string]int {
		return t.Tools
	}), "    "))

	fmt.Fprint(out, "\n  hands laid on a page\n")
	fmt.Fprintln(out, indent(usedTable("action", tasks, func(t Task) map[string]int {
		return t.BrowserTools
	}), "    "))

	fmt.Fprint(out, "\n  credentials read\n")
	fmt.Fprintln(out, indent(credentialsTable(tasks), "    "))

	fmt.Fprint(out, "\n  spelled one key at a time\n")
	fmt.Fprintln(out, indent(spelledTable(tasks), "    "))

	return out.String()
}

func usedTable(head string, tasks []Task, of func(Task) map[string]int) string {
	counts, users := map[string]int{}, map[string]int{}
	for _, task := range tasks {
		for name, n := range of(task) {
			counts[name] += n
			users[name]++
		}
	}
	if len(counts) == 0 {
		return "nothing"
	}
	table := Table{Head: []string{head, "calls", "tasks"}}
	for _, pair := range sorted(counts) {
		table.Rows = append(table.Rows,
			[]string{pair.name, itoa(pair.count), itoa(users[pair.name])})
	}
	return table.String()
}

func credentialsTable(tasks []Task) string {
	reads, users, last := map[string]int{}, map[string]int{}, map[string]string{}
	kinds := map[string]map[string]int{}
	for _, task := range tasks {
		for name, n := range task.Credentials {
			reads[name] += n
			users[name]++
			if task.CreatedAt > last[name] {
				last[name] = task.CreatedAt
			}
		}
		for name, byKind := range task.CredentialKinds {
			if kinds[name] == nil {
				kinds[name] = map[string]int{}
			}
			for kind, n := range byKind {
				kinds[name][kind] += n
			}
		}
	}
	if len(reads) == 0 {
		return "nothing"
	}
	table := Table{Head: []string{"integration", "reads", "tasks", "last used", "steps"}}
	for _, pair := range sorted(reads) {
		table.Rows = append(table.Rows, []string{pair.name, itoa(pair.count),
			itoa(users[pair.name]), day(last[pair.name]),
			byCount(kinds[pair.name])})
	}
	return table.String()
}

func spelledTable(tasks []Task) string {
	table := Table{Head: []string{"task", "step", "site", "text", "keys"}}
	type row struct {
		task string
		of   Spelled
	}
	rows := []row{}
	for _, task := range tasks {
		for _, spelled := range task.Spelled {
			rows = append(rows, row{task.ID, spelled})
		}
	}
	if len(rows) == 0 {
		return "nothing was spelled a key at a time"
	}
	sort.SliceStable(rows, func(i, j int) bool { return rows[i].of.Keys > rows[j].of.Keys })
	for _, r := range rows {
		table.Rows = append(table.Rows, []string{r.task, r.of.StepID, r.of.Site,
			clip(r.of.Text, 60), itoa(r.of.Keys)})
	}
	return table.String()
}

func daysOf(tasks []Task) int {
	days := map[string]bool{}
	for _, task := range tasks {
		if at, ok := ParseTime(task.CreatedAt); ok {
			days[at.Format("2006-01-02")] = true
		}
	}
	return len(days)
}

func plural(n int, word string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, word)
	}
	return fmt.Sprintf("%d %ss", n, word)
}
