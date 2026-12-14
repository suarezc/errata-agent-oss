package trial

import (
	"fmt"
	"regexp"
	"strings"
	"time"

	"errata-agent/internal/metrics"
	"errata-agent/internal/model"
)

type Record struct {
	Name string `json:"name"`

	Label     string `json:"label,omitempty"`
	Goal      string `json:"goal"`
	NotBefore string `json:"notBefore,omitempty"`

	Now     string  `json:"now,omitempty"`
	Sources []Given `json:"sources,omitempty"`
	Server  Status  `json:"server"`

	TaskID     string     `json:"taskId"`
	Status     string     `json:"status"`
	Stall      *Stall     `json:"stall,omitempty"`
	StartedAt  string     `json:"startedAt"`
	FinishedAt string     `json:"finishedAt"`
	WallMs     int64      `json:"wallMs"`
	Wall       string     `json:"wall"`
	Plan       [][]string `json:"plan"`
	PlanLine   string     `json:"planLine"`
	Steps      []Step     `json:"steps"`
	Artifacts  []Written  `json:"artifacts"`
	Answer     *Answer    `json:"answer"`

	Ledger *LedgerReading `json:"ledger,omitempty"`

	Tasks []Landed `json:"tasks,omitempty"`

	Owed []Owed `json:"owed,omitempty"`

	Race *RaceReading `json:"race,omitempty"`

	Owner []OwnerTurn `json:"owner,omitempty"`

	// Infra lists what failed outside the agent. The gate reads no check of a
	// record that has any.
	Infra []string `json:"infra,omitempty"`

	Road  *RoadReading `json:"record,omitempty"`
	Usage Total        `json:"usage"`

	Metrics *metrics.Task `json:"metrics,omitempty"`
}

type Owed struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Carrier string `json:"carrier,omitempty"`
}

type RaceReading struct {
	MidTurn string `json:"midTurn"`

	After string `json:"after"`

	Queued bool `json:"queued"`

	Ahead bool `json:"ahead"`
}

func (r RaceReading) Took() bool { return r.Queued && r.Ahead }

func (r RaceReading) Line() string {
	switch {
	case r.Took():
		return "the race took: the word landed on a held loop before it opened its span"
	case r.Queued:
		return "the race did not take: the word was queued, but the span was already open"
	}
	return "the race did not take: nothing was queued on the loop"
}

func (r Record) Checks() (passed, total int) {
	if r.Ledger == nil {
		return 0, 0
	}
	return r.Ledger.Passed, r.Ledger.Total
}

func (r Record) RoadChecks() (passed, total int) {
	if r.Road == nil {
		return 0, 0
	}
	return r.Road.Passed, r.Road.Total
}

func (r Record) LedgerSite() string {
	if r.Ledger == nil {
		return ""
	}
	return r.Ledger.Site
}

func (r Record) checksLine() string {
	passed, total := r.Checks()
	if total == 0 {
		return ""
	}
	line := fmt.Sprintf("ledger %d/%d", passed, total)
	if site := r.LedgerSite(); site != "" && site != TestsiteLocal {
		line += " at " + site
	}
	for _, check := range r.Ledger.Checks {
		if !check.Passed {
			return line + " — " + check.Name + ": " + check.Path + " " +
				check.Want + ", got " + clip(oneLine(check.Got), 80)
		}
	}
	return line
}

func (r Record) roadLine() string {
	passed, total := r.RoadChecks()
	if total == 0 {
		return ""
	}
	line := fmt.Sprintf("record %d/%d", passed, total)
	for _, check := range r.Road.Checks {
		if !check.Passed {
			return line + " — " + check.Name + ": " + check.Want + ", got " +
				clip(oneLine(check.Got), 80)
		}
	}
	return line
}

const (
	StatusClosed     = "closed"
	StatusCancelled  = "cancelled"
	StatusStalled    = "stalled"
	StatusUnfinished = "unfinished"
	StatusError      = "error"
)

type Given struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Chars int    `json:"chars"`
	File  string `json:"file,omitempty"`
}

type Status struct {
	Provider string         `json:"provider"`
	Label    string         `json:"label"`
	SignedIn bool           `json:"signedIn"`
	Settings model.Settings `json:"settings"`
}

func (s Status) ModelForKind(string) string { return s.Settings.Model }

type Stall struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Text string `json:"text"`

	ready bool
}

type Step struct {
	ID           string  `json:"id"`
	Kind         string  `json:"kind"`
	Title        string  `json:"title"`
	Status       string  `json:"status"`
	FailureClass string  `json:"failureClass,omitempty"`
	Summary      string  `json:"summary,omitempty"`
	Model        string  `json:"model"`
	ModelCalls   int     `json:"modelCalls"`
	ToolCalls    int     `json:"toolCalls"`
	Actions      int     `json:"actions"`
	InputTokens  int     `json:"inputTokens"`
	CachedTokens int     `json:"cachedTokens"`
	OutputTokens int     `json:"outputTokens"`
	WallMs       int64   `json:"wallMs"`
	Wall         string  `json:"wall"`
	CostUSD      float64 `json:"costUsd"`
	ClaimedAt    string  `json:"claimedAt,omitempty"`
	FinishedAt   string  `json:"finishedAt,omitempty"`
}

type Written struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	StepID string `json:"stepId,omitempty"`
	Chars  int    `json:"chars"`
}

type Answer struct {
	Body string `json:"body"`
}

type Total struct {
	ModelCalls   int             `json:"modelCalls"`
	ToolCalls    int             `json:"toolCalls"`
	Actions      int             `json:"actions"`
	InputTokens  int             `json:"inputTokens"`
	CachedTokens int             `json:"cachedTokens"`
	OutputTokens int             `json:"outputTokens"`
	WallMs       int64           `json:"wallMs"`
	CostUSD      float64         `json:"costUsd"`
	Rates        map[string]Rate `json:"rates"`

	FirstToldMs *int64 `json:"firstToldMs"`
}

type Rate = model.Rate

func rateFor(name string) (Rate, string) { return model.RateNamed(name) }

func cost(rate Rate, input, cached, output int) float64 {
	return model.Cost(rate, input, cached, output)
}

func (r Record) Line() string {
	parts := []string{r.Name, r.Status}
	if r.PlanLine != "" {
		parts = append(parts, "steps: "+r.PlanLine)
	}
	calls := fmt.Sprintf("calls %d", r.Usage.ModelCalls)
	parts = append(parts, calls,
		fmt.Sprintf("actions %d", r.Usage.Actions),
		fmt.Sprintf("%s/%s/%s", tokens(r.Usage.InputTokens-r.Usage.CachedTokens),
			tokens(r.Usage.CachedTokens), tokens(r.Usage.OutputTokens)),
		r.Wall, "~"+money(r.Usage.CostUSD))
	if line := r.checksLine(); line != "" {
		parts = append(parts, line)
	}
	if line := r.roadLine(); line != "" {
		parts = append(parts, line)
	}
	return strings.Join(parts, " · ")
}

func (r Record) planned() int {
	count := 0
	for _, step := range r.Steps {
		if step.Kind != "orchestrator" {
			count++
		}
	}
	return count
}

func (r Record) Row() string {
	date := r.StartedAt
	if len(date) >= 10 {
		date = date[:10]
	}
	ask := fmt.Sprintf("%q (%s, %s)", oneLine(r.Goal), r.Name, r.TaskID)
	if r.Label != "" {
		ask += " — " + oneLine(r.Label)
	}
	answered := r.Server.Label
	if answered == "" {
		answered = r.Server.Provider
	}
	answered += " · " + short(r.Server.Settings.Model)
	if effort := r.Server.Settings.Effort; effort != "" {
		answered += " at " + effort
	}
	if r.Usage.Actions > 0 {
		answered += " · browser"
	}
	outcome := r.Status
	if r.PlanLine != "" {
		outcome += fmt.Sprintf(": %d steps (%s)", r.planned(), r.PlanLine)
	}
	if r.Stall != nil {
		outcome += " — " + r.Stall.Kind + ": " + clip(oneLine(r.Stall.Text), 160)
	} else if r.Answer != nil {
		outcome += " — " + clip(oneLine(r.Answer.Body), 200)
	}

	if line := r.checksLine(); line != "" {
		outcome += " — " + line
	}

	if line := r.roadLine(); line != "" {
		outcome += " — " + line
	}
	calls := fmt.Sprintf("%d model", r.Usage.ModelCalls)
	calls += fmt.Sprintf(", %d actions", r.Usage.Actions)
	cost := fmt.Sprintf("%s uncached / %s cached / %s out — ~%s at API rates",
		tokens(r.Usage.InputTokens-r.Usage.CachedTokens), tokens(r.Usage.CachedTokens),
		tokens(r.Usage.OutputTokens), money(r.Usage.CostUSD))
	cells := []string{date, ask, answered, outcome, calls, r.Wall, cost}
	for i, cell := range cells {
		cells[i] = strings.ReplaceAll(cell, "|", "\\|")
	}
	return "| " + strings.Join(cells, " | ") + " |"
}

func short(model string) string {
	if at := strings.LastIndex(model, "-"); at >= 0 && at < len(model)-1 {
		return model[at+1:]
	}
	if model == "" {
		return "?"
	}
	return model
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(text, "\n", " ")), " ")
}

func clip(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n {
		return text
	}
	return strings.TrimSpace(string(runes[:n])) + "…"
}

func tokens(n int) string {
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

func money(dollars float64) string {
	if dollars > 0 && dollars < 0.01 {
		return fmt.Sprintf("$%.4f", dollars)
	}
	return fmt.Sprintf("$%.2f", dollars)
}

func wall(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	return d.Truncate(time.Second).String()
}

var runSuffix = regexp.MustCompile(`-r[0-9]+$`)

func Fixture(name string) string {
	return strings.TrimSpace(runSuffix.ReplaceAllString(strings.TrimSpace(name), ""))
}
