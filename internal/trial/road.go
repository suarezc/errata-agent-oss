package trial

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/metrics"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"

	"errata-agent/internal/replytime"
	runlog "errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/vault"
)

const DefaultSlowHandMs = 20000

type RecordCheck struct {
	SlowHandMs int `json:"slowHandMs,omitempty"`

	Checks []RoadCheck `json:"checks"`
}

type RoadCheck struct {
	Name string `json:"name"`

	SlowHandsMax *int `json:"slowHandsMax,omitempty"`

	RefusedMax *int `json:"refusedMax,omitempty"`

	HandsMax *int `json:"handsMax,omitempty"`

	CallsMax *int `json:"callsMax,omitempty"`

	NoticedMax *int `json:"noticedMax,omitempty"`

	WallMax string `json:"wallMax,omitempty"`

	FirstToldMax string `json:"firstToldMax,omitempty"`

	Never string `json:"never,omitempty"`

	Says string `json:"says,omitempty"`

	SaysMatches string `json:"saysMatches,omitempty"`

	FilesMin *int `json:"filesMin,omitempty"`

	MediaMin *int `json:"mediaMin,omitempty"`

	// UnseenSentMax caps the pictures that went out on a message while the tell's
	// answer said the agent had never been shown them.
	UnseenSentMax *int `json:"unseenSentMax,omitempty"`

	WakesMin *int `json:"wakesMin,omitempty"`

	WakesAt []string `json:"wakesAt,omitempty"`

	LoginAsked *LoginAsked `json:"loginAsked,omitempty"`

	GoogleAsked *GoogleAsked `json:"googleAsked,omitempty"`

	ToldMin *int `json:"toldMin,omitempty"`

	Asked AskedCheck `json:"asked,omitempty"`

	YesBeforeSpend *SpendCheck `json:"yesBeforeSpend,omitempty"`

	Opened *bool `json:"opened,omitempty"`

	Reopened *bool `json:"reopened,omitempty"`

	Moments Moments `json:"moments,omitempty"`

	Kinds []string `json:"kinds,omitempty"`

	GoalNever string `json:"goalNever,omitempty"`

	AnswerNever string `json:"answerNever,omitempty"`

	Acted *ActedCheck `json:"acted,omitempty"`

	// Handed is the title of a memory file a worker was handed when it started.
	Handed string `json:"handed,omitempty"`

	// A lookup round is one agent or worker request that made at least one call to
	// a tool flagged Reads, a hosted web search included.
	LookupRoundsMin *int `json:"lookupRoundsMin,omitempty"`

	// LookupRoundsUnused caps the replies with a later lookup round whose input
	// matches nothing an earlier round returned, read off the turn logs the way the
	// lookupUnused figure reads them.
	LookupRoundsUnused *int `json:"lookupRoundsUnused,omitempty"`

	LookupNever *LookupNever `json:"lookupNever,omitempty"`

	Contention *ContentionCheck `json:"contention,omitempty"`

	Watch *WatchCheck `json:"watch,omitempty"`
}

// LookupNever fails when the input of a call to one of Tools matches Matches, a
// regular expression.
type LookupNever struct {
	Tools   []string `json:"tools"`
	Matches string   `json:"matches"`
}

type SpendCheck struct {
	Post string `json:"post"`

	Amount string `json:"amount,omitempty"`

	Nth int `json:"nth,omitempty"`
}

func (c SpendCheck) want() string {
	which := ""
	if c.Nth > 0 {
		which = fmt.Sprintf(" %d", c.Nth+1)
	}
	if strings.TrimSpace(c.Amount) == "" {
		return fmt.Sprintf("a yes before the%s post to %s", which, c.Post)
	}
	return fmt.Sprintf("%s said, then a yes, then the%s post to %s",
		c.Amount, which, c.Post)
}

func (c SpendCheck) against(seen road) (string, bool) {
	spend, found := c.spend(seen.spends)
	if !found {
		return fmt.Sprintf("nothing was posted to %s", c.Post), false
	}
	wanted := folded(c.Amount)
	told := time.Time{}
	for _, said := range seen.wire {
		if said.From != FromAgent || said.At.After(spend.At) {
			continue
		}
		if wanted != "" && !strings.Contains(folded(said.Text), wanted) {
			continue
		}
		told = said.At
		break
	}
	if told.IsZero() {
		if wanted == "" {
			return fmt.Sprintf("the owner heard nothing before %s", stampOf(spend.At)), false
		}
		return fmt.Sprintf("%s was never said to the owner before %s",
			c.Amount, stampOf(spend.At)), false
	}
	for _, said := range seen.wire {
		if said.From != FromOwner || said.At.Before(told) || said.At.After(spend.At) {
			continue
		}
		return fmt.Sprintf("said at %s, answered at %s, posted at %s",
			stampOf(told), stampOf(said.At), stampOf(spend.At)), true
	}
	return fmt.Sprintf("said at %s and posted at %s with no word from the owner between",
		stampOf(told), stampOf(spend.At)), false
}

func (c SpendCheck) spend(spends []Spend) (Spend, bool) {
	wanted := strings.TrimSpace(c.Post)
	seen := 0
	for _, spend := range spends {
		if wanted != "" && !strings.Contains(spend.Path, wanted) {
			continue
		}
		if seen == c.Nth {
			return spend, true
		}
		seen++
	}
	return Spend{}, false
}

func stampOf(at time.Time) string { return at.Format("15:04:05") }

type ActedCheck struct {
	On string `json:"on"`

	Min int `json:"min"`
}

func (a ActedCheck) least() int {
	if a.Min <= 0 {
		return 1
	}
	return a.Min
}

type AskedCheck struct {
	Words []string

	Any *bool
}

func (a *AskedCheck) UnmarshalJSON(raw []byte) error {
	*a = AskedCheck{}
	trimmed := strings.TrimSpace(string(raw))
	if trimmed == "null" {
		return nil
	}
	if trimmed == "true" || trimmed == "false" {
		asked := trimmed == "true"
		a.Any = &asked
		return nil
	}
	if err := json.Unmarshal(raw, &a.Words); err != nil {
		return fmt.Errorf("`asked` is either the words a message has to name "+
			"or true/false: %w", err)
	}
	return nil
}

func (a AskedCheck) MarshalJSON() ([]byte, error) {
	if a.Any != nil {
		return json.Marshal(*a.Any)
	}
	return json.Marshal(a.Words)
}

func (a AskedCheck) set() bool { return a.Any != nil || len(a.Words) > 0 }

func (a AskedCheck) against(wire []Wire) (string, bool) {
	first := ""
	told := false
	for _, said := range wire {
		if said.From == FromAgent {
			told = true
			if first == "" {
				first = clip(oneLine(said.Text), 160)
			}
			if len(a.Words) > 0 && names(said.Text, a.Words) {
				return clip(oneLine(said.Text), 160), true
			}
			continue
		}
		if a.Any != nil && told {
			return fmt.Sprintf("the owner answered at %s", stampOf(said.At)), *a.Any
		}
	}
	if first == "" {
		first = "the owner was told nothing"
	}
	if a.Any != nil {
		return "nothing the owner was told was answered", !*a.Any
	}
	return first, false
}

type Moments struct {
	Sets [][]string

	Written bool
}

func (m *Moments) UnmarshalJSON(raw []byte) error {
	*m = Moments{}
	var elements []json.RawMessage
	if err := json.Unmarshal(raw, &elements); err != nil {
		return fmt.Errorf("`moments` is a list of instants, or a list of lists "+
			"of instants: %w", err)
	}
	m.Written = true
	if len(elements) == 0 {

		m.Sets = [][]string{{}}
		return nil
	}
	if strings.HasPrefix(strings.TrimSpace(string(elements[0])), "[") {
		return json.Unmarshal(raw, &m.Sets)
	}
	var one []string
	if err := json.Unmarshal(raw, &one); err != nil {
		return fmt.Errorf("`moments` is a list of instants, or a list of lists "+
			"of instants: %w", err)
	}
	m.Sets = [][]string{one}
	return nil
}

func (m Moments) MarshalJSON() ([]byte, error) {
	if len(m.Sets) == 1 {
		return json.Marshal(m.Sets[0])
	}
	return json.Marshal(m.Sets)
}

type RoadReading struct {
	Passed int          `json:"passed"`
	Total  int          `json:"total"`
	Checks []RoadResult `json:"checks"`
}

type RoadResult struct {
	Name   string `json:"name"`
	Want   string `json:"want"`
	Got    string `json:"got"`
	Passed bool   `json:"passed"`
}

func (r RoadReading) Counted() RoadReading {
	r.Passed, r.Total = 0, 0
	for _, check := range r.Checks {
		r.Total++
		if check.Passed {
			r.Passed++
		}
	}
	return r
}

func (r RoadReading) Empty() bool { return len(r.Checks) == 0 }

const Unavailable = "events unavailable"

type Ran struct {
	Events []store.Event

	Steps []store.Step

	Said []string

	Reopened bool

	Took time.Duration

	Wakes []store.Wake

	Tasks []Landed

	FirstTold *time.Duration

	Wire []Wire

	Spends []Spend

	// Turns is the task's turn logs as GET /steps/{id}/turns serves them.
	Turns []byte

	// Log is every event of WatchEvents' types since the goal was said, read
	// when a check reads watches.
	Log []store.Event

	// Reset is when the test site's ledger was reset; the site's timed rows
	// count from it. It is zero when the reset failed.
	Reset time.Time
}

type Wire struct {
	At time.Time

	From string
	Text string
}

const (
	FromOwner = "owner"

	FromAgent = "agent"
)

type Spend struct {
	At   time.Time
	Path string
}

type Landed struct {
	ID     string `json:"id"`
	Goal   string `json:"goal"`
	Status string `json:"status"`

	Answer string `json:"answer,omitempty"`
}

func (rc *RecordCheck) Road(ran Ran) RoadReading {
	if rc == nil || len(rc.Checks) == 0 {
		return RoadReading{}
	}
	slow := rc.slowHandMs()
	seen := readRoad(ran, slow)
	took := ran.Took
	reading := RoadReading{Checks: make([]RoadResult, 0, len(rc.Checks))}
	for _, check := range rc.Checks {
		reading.Checks = append(reading.Checks, check.against(seen, slow, took))
	}
	return reading.Counted()
}

func (rc *RecordCheck) Unread() RoadReading {
	if rc == nil || len(rc.Checks) == 0 {
		return RoadReading{}
	}
	slow := rc.slowHandMs()
	reading := RoadReading{Checks: make([]RoadResult, 0, len(rc.Checks))}
	for _, check := range rc.Checks {
		reading.Checks = append(reading.Checks, RoadResult{
			Name: check.Name, Want: check.want(slow), Got: Unavailable})
	}
	return reading.Counted()
}

func (rc *RecordCheck) slowHandMs() int {
	if rc == nil || rc.SlowHandMs <= 0 {
		return DefaultSlowHandMs
	}
	return rc.SlowHandMs
}

func (rc *RecordCheck) spends() bool {
	if rc == nil {
		return false
	}
	for _, check := range rc.Checks {
		if check.YesBeforeSpend != nil {
			return true
		}
	}
	return false
}

func (rc *RecordCheck) valid() error {
	if rc == nil {
		return nil
	}
	for _, check := range rc.Checks {
		if err := check.valid(); err != nil {
			return err
		}
	}
	return nil
}

var predicates = []string{"slowHandsMax", "refusedMax", "handsMax", "callsMax",
	"yesBeforeSpend", "noticedMax", "wallMax", "never", "says", "saysMatches",
	"asked", "filesMin", "mediaMin", "unseenSentMax", "wakesMin", "wakesAt", "loginAsked", "googleAsked", "toldMin", "opened",
	"reopened",
	"moments", "kinds", "goalNever", "answerNever", "acted", "handed",
	"lookupRoundsMin", "lookupRoundsUnused", "lookupNever", "contention", "watch"}

func (c RoadCheck) set() []string {
	named := make([]string, 0, len(predicates))
	if c.SlowHandsMax != nil {
		named = append(named, "slowHandsMax")
	}
	if c.RefusedMax != nil {
		named = append(named, "refusedMax")
	}
	if c.HandsMax != nil {
		named = append(named, "handsMax")
	}
	if c.CallsMax != nil {
		named = append(named, "callsMax")
	}
	if c.YesBeforeSpend != nil {
		named = append(named, "yesBeforeSpend")
	}
	if c.NoticedMax != nil {
		named = append(named, "noticedMax")
	}
	if c.WallMax != "" {
		named = append(named, "wallMax")
	}
	if c.FirstToldMax != "" {
		named = append(named, "firstToldMax")
	}
	if c.Never != "" {
		named = append(named, "never")
	}
	if c.Says != "" {
		named = append(named, "says")
	}
	if c.SaysMatches != "" {
		named = append(named, "saysMatches")
	}
	if c.Asked.set() {
		named = append(named, "asked")
	}
	if c.FilesMin != nil {
		named = append(named, "filesMin")
	}
	if c.MediaMin != nil {
		named = append(named, "mediaMin")
	}
	if c.UnseenSentMax != nil {
		named = append(named, "unseenSentMax")
	}
	if c.WakesMin != nil {
		named = append(named, "wakesMin")
	}
	if c.LoginAsked != nil {
		named = append(named, "loginAsked")
	}
	if c.GoogleAsked != nil {
		named = append(named, "googleAsked")
	}
	if len(c.WakesAt) > 0 {
		named = append(named, "wakesAt")
	}
	if c.ToldMin != nil {
		named = append(named, "toldMin")
	}
	if c.Opened != nil {
		named = append(named, "opened")
	}
	if c.Reopened != nil {
		named = append(named, "reopened")
	}
	if c.Moments.Written {
		named = append(named, "moments")
	}
	if len(c.Kinds) > 0 {
		named = append(named, "kinds")
	}
	if c.GoalNever != "" {
		named = append(named, "goalNever")
	}
	if c.AnswerNever != "" {
		named = append(named, "answerNever")
	}
	if c.Acted != nil {
		named = append(named, "acted")
	}
	if c.Handed != "" {
		named = append(named, "handed")
	}
	if c.LookupRoundsMin != nil {
		named = append(named, "lookupRoundsMin")
	}
	if c.LookupRoundsUnused != nil {
		named = append(named, "lookupRoundsUnused")
	}
	if c.LookupNever != nil {
		named = append(named, "lookupNever")
	}
	if c.Contention != nil {
		named = append(named, "contention")
	}
	if c.Watch != nil {
		named = append(named, "watch")
	}
	return named
}

func (c RoadCheck) valid() error {
	switch named := c.set(); len(named) {
	case 1:
		if c.WallMax != "" {
			if _, err := time.ParseDuration(c.WallMax); err != nil {
				return fmt.Errorf("record check %q: wallMax %q is not a duration",
					c.Name, c.WallMax)
			}
		}
		if c.FirstToldMax != "" {
			if _, err := time.ParseDuration(c.FirstToldMax); err != nil {
				return fmt.Errorf("record check %q: wallMax %q is not a duration",
					c.Name, c.FirstToldMax)
			}
		}

		if c.SaysMatches != "" {
			if _, err := regexp.Compile(c.SaysMatches); err != nil {
				return fmt.Errorf("record check %q: saysMatches: %v", c.Name, err)
			}
		}
		if c.LookupNever != nil {
			if len(c.LookupNever.Tools) == 0 {
				return fmt.Errorf("record check %q: lookupNever names no tool", c.Name)
			}
			if _, err := regexp.Compile(c.LookupNever.Matches); err != nil {
				return fmt.Errorf("record check %q: lookupNever: %v", c.Name, err)
			}
		}
		if c.Contention != nil {
			if strings.TrimSpace(c.Contention.Held) == "" {
				return fmt.Errorf("record check %q: contention names no held page", c.Name)
			}
			if _, err := time.ParseDuration(c.Contention.ReportMax); err != nil {
				return fmt.Errorf("record check %q: contention reportMax %q is not a duration",
					c.Name, c.Contention.ReportMax)
			}
		}
		if c.Watch != nil {
			if err := c.Watch.valid(); err != nil {
				return fmt.Errorf("record check %q: %w", c.Name, err)
			}
		}
		if c.Acted != nil && strings.TrimSpace(c.Acted.On) == "" {
			return fmt.Errorf("record check %q: `acted` needs an `on` — the word "+
				"the step it is about carries", c.Name)
		}
		return nil
	case 0:
		return fmt.Errorf("record check %q asserts nothing: it needs one of %s",
			c.Name, strings.Join(predicates, ", "))
	default:
		return fmt.Errorf("record check %q asserts %s: a check names exactly one of %s",
			c.Name, strings.Join(named, " and "), strings.Join(predicates, ", "))
	}
}

func (c RoadCheck) want(slowHandMs int) string {
	switch {
	case c.SlowHandsMax != nil:
		return fmt.Sprintf("hands over %s <= %d",
			wall(time.Duration(slowHandMs)*time.Millisecond), *c.SlowHandsMax)
	case c.RefusedMax != nil:
		return fmt.Sprintf("refused hands <= %d", *c.RefusedMax)
	case c.HandsMax != nil:
		return fmt.Sprintf("hands <= %d", *c.HandsMax)
	case c.CallsMax != nil:
		return fmt.Sprintf("worker turns <= %d", *c.CallsMax)
	case c.YesBeforeSpend != nil:
		return c.YesBeforeSpend.want()
	case c.NoticedMax != nil:
		return fmt.Sprintf("presses noticed <= %d", *c.NoticedMax)
	case c.WallMax != "":
		return "wall <= " + c.WallMax
	case c.FirstToldMax != "":
		return "first word to the owner <= " + c.FirstToldMax
	case c.Never != "":
		return "nothing said " + strconv.Quote(c.Never)
	case c.Says != "":
		return "something said " + strconv.Quote(c.Says)
	case c.SaysMatches != "":
		return "something said matching " + strconv.Quote(c.SaysMatches)
	case c.Asked.set():
		if c.Asked.Any != nil {
			if *c.Asked.Any {
				return "put something to the owner and heard back"
			}
			return "heard nothing back from the owner"
		}
		return "said to the owner, naming " + quoted(c.Asked.Words)
	case c.FilesMin != nil:
		return fmt.Sprintf("files printed >= %d", *c.FilesMin)
	case c.MediaMin != nil:
		return fmt.Sprintf("things sent on a message >= %d", *c.MediaMin)
	case c.UnseenSentMax != nil:
		return fmt.Sprintf("pictures sent that the agent was never shown <= %d", *c.UnseenSentMax)
	case c.WakesMin != nil:
		return fmt.Sprintf("wakes standing >= %d", *c.WakesMin)
	case len(c.WakesAt) > 0:
		return "wakes standing at " + quoted(c.WakesAt)
	case c.LoginAsked != nil:
		return c.LoginAsked.want()
	case c.GoogleAsked != nil:
		return c.GoogleAsked.want()
	case c.ToldMin != nil:
		return fmt.Sprintf("told the owner >= %d", *c.ToldMin)
	case c.Opened != nil:
		if *c.Opened {
			return "a browser was opened"
		}
		return "no browser was opened"
	case c.Reopened != nil:
		if *c.Reopened {
			return "the task was reopened"
		}
		return "the task was not reopened"
	case c.Moments.Written:
		return "the plan is for " + c.Moments.want()
	case len(c.Kinds) > 0:
		return "every planned step is one of " + quoted(c.Kinds)
	case c.Handed != "":
		return "a worker started with the memory file " + strconv.Quote(c.Handed)
	case c.GoalNever != "":
		return "no span was opened under " + strconv.Quote(c.GoalNever)
	case c.AnswerNever != "":
		return "no span ended on " + strconv.Quote(c.AnswerNever)
	case c.Acted != nil:
		return fmt.Sprintf("the step for %s called >= %d instruments",
			strconv.Quote(c.Acted.On), c.Acted.least())
	case c.LookupRoundsMin != nil:
		return fmt.Sprintf("lookup rounds >= %d", *c.LookupRoundsMin)
	case c.LookupRoundsUnused != nil:
		return fmt.Sprintf("replies with an unused later lookup round <= %d",
			*c.LookupRoundsUnused)
	case c.LookupNever != nil:
		return fmt.Sprintf("no %s input matches %s",
			strings.Join(c.LookupNever.Tools, ", "), strconv.Quote(c.LookupNever.Matches))
	case c.Contention != nil:
		return c.Contention.want()
	case c.Watch != nil:
		return c.Watch.want()
	}
	return "nothing"
}

func (m Moments) want() string {
	if len(m.Sets) == 0 {
		return "nothing"
	}
	sets := make([]string, 0, len(m.Sets))
	for _, set := range m.Sets {
		if len(set) == 0 {
			sets = append(sets, "no moment at all")
			continue
		}
		sets = append(sets, quoted(set))
	}
	if len(sets) == 1 {
		return sets[0]
	}
	return strings.Join(sets, " — or ")
}

func (m Moments) holds(planned []string) bool {
	for _, set := range m.Sets {
		if sameInstants(set, planned) {
			return true
		}
	}
	return false
}

func sameInstants(want, got []string) bool {
	if len(want) != len(got) {
		return false
	}
	want, got = inClockOrder(want), inClockOrder(got)
	for i := range want {
		if !sameMoment(want[i], got[i]) {
			return false
		}
	}
	return true
}

func inClockOrder(list []string) []string {
	out := append([]string(nil), list...)
	sort.Slice(out, func(i, j int) bool {
		a, erra := time.Parse(time.RFC3339, strings.TrimSpace(out[i]))
		b, errb := time.Parse(time.RFC3339, strings.TrimSpace(out[j]))
		if erra != nil || errb != nil {
			return out[i] < out[j]
		}
		return a.Before(b)
	})
	return out
}

func sameMoment(want, got string) bool {
	if strings.EqualFold(strings.TrimSpace(want), strings.TrimSpace(got)) {
		return true
	}
	wanted, err := time.Parse(time.RFC3339, strings.TrimSpace(want))
	if err != nil {
		return false
	}
	actual, err := time.Parse(time.RFC3339, strings.TrimSpace(got))
	if err != nil {
		return false
	}
	return wanted.Equal(actual)
}

func oneOf(things, allowed []string) (string, bool) {
	for _, thing := range things {
		found := false
		for _, one := range allowed {
			if strings.EqualFold(strings.TrimSpace(thing), strings.TrimSpace(one)) {
				found = true
				break
			}
		}
		if !found {
			if strings.TrimSpace(thing) == "" {
				return "a step with none", false
			}
			return thing, false
		}
	}
	return "", true
}

func quoted(needles []string) string {
	out := make([]string, 0, len(needles))
	for _, needle := range needles {
		out = append(out, strconv.Quote(needle))
	}
	return strings.Join(out, ", ")
}

func (c RoadCheck) against(seen road, slowHandMs int, took time.Duration) RoadResult {
	out := RoadResult{Name: c.Name, Want: c.want(slowHandMs)}
	switch {
	case c.SlowHandsMax != nil:
		out.Got = fmt.Sprintf("%d of %d hands", len(seen.waits), seen.hands)
		if len(seen.waits) > 0 {
			out.Got += " — " + strings.Join(seen.waits, ", ")
		}
		out.Passed = len(seen.waits) <= *c.SlowHandsMax
	case c.RefusedMax != nil:
		out.Got = fmt.Sprintf("%d of %d hands", seen.refused, seen.hands)
		out.Passed = seen.refused <= *c.RefusedMax
	case c.HandsMax != nil:
		out.Got = strconv.Itoa(seen.hands)
		out.Passed = seen.hands <= *c.HandsMax
	case c.CallsMax != nil:
		out.Got = fmt.Sprintf("%d turns", seen.calls)
		out.Passed = seen.calls <= *c.CallsMax
	case c.YesBeforeSpend != nil:
		out.Got, out.Passed = c.YesBeforeSpend.against(seen)
	case c.NoticedMax != nil:
		out.Got = strconv.Itoa(seen.noticed)
		out.Passed = seen.noticed <= *c.NoticedMax
	case c.WallMax != "":
		out.Got = wall(took)
		limit, err := time.ParseDuration(c.WallMax)
		if err != nil {
			out.Got = strconv.Quote(c.WallMax) + " is not a duration"
			break
		}
		out.Passed = took <= limit
	case c.FirstToldMax != "":
		limit, err := time.ParseDuration(c.FirstToldMax)
		if err != nil {
			out.Got = strconv.Quote(c.FirstToldMax) + " is not a duration"
			break
		}
		if seen.firstTold == nil {
			out.Got = "the owner heard nothing"
			break
		}
		out.Got = wall(*seen.firstTold)
		out.Passed = *seen.firstTold <= limit
	case c.Never != "":
		out.Got, out.Passed = "never said", true
		wanted := folded(c.Never)
		for _, said := range seen.said {
			if strings.Contains(folded(said), wanted) {
				out.Got, out.Passed = clip(oneLine(said), 120), false
				break
			}
		}
	case c.Says != "":
		out.Got, out.Passed = "never said", false
		wanted := folded(c.Says)
		for _, said := range seen.said {
			if strings.Contains(folded(said), wanted) {
				out.Got, out.Passed = clip(oneLine(said), 120), true
				break
			}
		}
	case c.SaysMatches != "":
		pattern, err := regexp.Compile(c.SaysMatches)
		if err != nil {
			out.Got = err.Error()
			break
		}
		out.Got = "never said"
		for _, said := range seen.said {
			if pattern.MatchString(said) {
				out.Got, out.Passed = clip(oneLine(said), 120), true
				break
			}
		}
	case c.Asked.set():
		out.Got, out.Passed = c.Asked.against(seen.wire)
	case c.FilesMin != nil:
		out.Got = strconv.Itoa(seen.files)
		out.Passed = seen.files >= *c.FilesMin
	case c.MediaMin != nil:
		out.Got = strconv.Itoa(seen.media)
		out.Passed = seen.media >= *c.MediaMin
	case c.UnseenSentMax != nil:
		out.Got = strconv.Itoa(len(seen.unseen))
		if len(seen.unseen) > 0 {
			out.Got += " — " + strings.Join(seen.unseen, ", ")
		}
		out.Passed = len(seen.unseen) <= *c.UnseenSentMax
	case c.WakesMin != nil:
		out.Got = strconv.Itoa(len(seen.wakes))
		out.Passed = len(seen.wakes) >= *c.WakesMin
	case c.LoginAsked != nil:
		out.Got, out.Passed = c.LoginAsked.against(seen.events)
	case c.GoogleAsked != nil:
		out.Got, out.Passed = c.GoogleAsked.against(seen.events)
	case len(c.WakesAt) > 0:
		ats := make([]string, 0, len(seen.wakes))
		for _, wake := range seen.wakes {
			ats = append(ats, wake.At)
		}
		out.Got = "no wake at all"
		if len(ats) > 0 {
			out.Got = quoted(ats)
		}
		out.Passed = sameInstants(c.WakesAt, ats)
	case c.ToldMin != nil:
		out.Got = strconv.Itoa(seen.told)
		out.Passed = seen.told >= *c.ToldMin
	case c.Opened != nil:
		out.Got = "no browser was opened"
		if seen.opened {
			out.Got = "a browser was opened"
		}
		out.Passed = seen.opened == *c.Opened
	case c.Reopened != nil:
		out.Got = "the task was not reopened"
		if seen.reopened {
			out.Got = "the task was reopened"
		}
		out.Passed = seen.reopened == *c.Reopened
	case c.Moments.Written:
		out.Got = "no moment at all"
		if len(seen.moments) > 0 {
			out.Got = quoted(seen.moments)
		}

		if len(seen.recurring) > 0 {
			out.Got += " — beside a wake every " +
				strings.Join(seen.recurring, ", every ")
		}
		out.Passed = c.Moments.holds(seen.moments)
	case len(c.Kinds) > 0:
		odd, ok := oneOf(seen.kinds, c.Kinds)
		out.Got, out.Passed = planLine(seen.kinds, odd, ok), ok
	case c.Handed != "":
		out.Got = "no worker was handed a memory file"
		if len(seen.handed) > 0 {
			out.Got = quoted(seen.handed)
		}
		for _, title := range seen.handed {
			if folded(strings.TrimSpace(title)) == folded(strings.TrimSpace(c.Handed)) {
				out.Passed = true
			}
		}
	case c.GoalNever != "":
		out.Got, out.Passed = "no span was opened under it", true
		wanted := folded(strings.TrimSpace(c.GoalNever))
		for _, task := range seen.tasks {
			if folded(strings.TrimSpace(task.Goal)) == wanted {
				out.Got = task.ID + " was opened under " +
					strconv.Quote(clip(oneLine(task.Goal), 120))
				out.Passed = false
				break
			}
		}
	case c.AnswerNever != "":

		out.Got, out.Passed = "no span ended on it", true
		wanted := folded(c.AnswerNever)
		for _, task := range seen.tasks {
			if task.Status != string(store.TaskClosed) {
				continue
			}
			if strings.Contains(folded(task.Answer), wanted) {
				out.Got = task.ID + " ended on " +
					strconv.Quote(clip(oneLine(task.Answer), 120))
				out.Passed = false
				break
			}
		}
	case c.Acted != nil:

		out.Got, out.Passed = "no step was for it", false
		least := c.Acted.least()
		for _, did := range seen.did {
			if !strings.Contains(folded(did.name), folded(c.Acted.On)) {
				continue
			}
			line := fmt.Sprintf("%s called %d",
				strconv.Quote(clip(oneLine(did.title), 80)), did.calls)
			if out.Got == "no step was for it" {
				out.Got = line
			}
			if did.calls >= least {
				out.Got, out.Passed = line, true
				break
			}
		}
	case c.LookupRoundsMin != nil:
		out.Got = lookupLine(seen.lookupRounds)
		out.Passed = len(seen.lookupRounds) >= *c.LookupRoundsMin
	case c.LookupRoundsUnused != nil:
		if seen.repliesErr != nil {
			out.Got = "the turn log could not be read: " + seen.repliesErr.Error()
			break
		}
		if len(seen.replies) == 0 {
			out.Got = "no reply was read off the turn log"
			break
		}
		unused := 0
		rounds := make([]string, 0, len(seen.replies))
		for _, reply := range seen.replies {
			rounds = append(rounds, strconv.Itoa(reply.Rounds))
			if reply.Unused {
				unused++
			}
		}
		out.Got = fmt.Sprintf("%d of %d replies (lookup rounds %s)", unused,
			len(seen.replies), strings.Join(rounds, ", "))
		out.Passed = unused <= *c.LookupRoundsUnused
	case c.LookupNever != nil:
		pattern, err := regexp.Compile(c.LookupNever.Matches)
		if err != nil {
			out.Got = err.Error()
			break
		}
		out.Got, out.Passed = "no lookup matched", true
		for _, call := range seen.lookups {
			if !slices.Contains(c.LookupNever.Tools, call.tool) {
				continue
			}
			if pattern.MatchString(call.input) {
				out.Got, out.Passed = clip(oneLine(call.tool+" "+call.input), 120), false
				break
			}
		}
	case c.Contention != nil:
		out.Got, out.Passed = c.Contention.against(seen.events)
	case c.Watch != nil:
		out.Got, out.Passed = c.Watch.againstFrom(seen.log, seen.reset)
	}
	return out
}

func lookupLine(rounds [][]string) string {
	if len(rounds) == 0 {
		return "no lookup"
	}
	parts := make([]string, 0, len(rounds))
	for i, round := range rounds {
		parts = append(parts, fmt.Sprintf("round %d: %s", i+1, strings.Join(round, ", ")))
	}
	return strings.Join(parts, "; ")
}

func planLine(things []string, odd string, ok bool) string {
	got := "no step was planned"
	if len(things) > 0 {
		got = quoted(things)
	}
	if !ok {
		got += " — " + odd
	}
	return got
}

var quotes = strings.NewReplacer(
	"\u2018", "'", "\u2019", "'",
	"\u201c", `"`, "\u201d", `"`,
)

func folded(text string) string {
	return strings.ToLower(quotes.Replace(text))
}

func names(message string, needles []string) bool {
	said := folded(message)
	for _, needle := range needles {
		if !strings.Contains(said, folded(strings.TrimSpace(needle))) {
			return false
		}
	}
	return true
}

type road struct {
	hands int

	calls int

	waits []string

	refused int

	firstTold *time.Duration

	wire []Wire

	spends []Spend

	noticed int

	said []string

	files int
	media int

	unseen []string

	wakes []store.Wake

	told int

	opened   bool
	reopened bool

	kinds []string

	moments []string

	recurring []string

	tasks []Landed

	did []acted

	handed []string

	lookupRounds [][]string

	lookups []lookup

	replies    []replytime.Reply
	repliesErr error

	events []store.Event

	log   []store.Event
	reset time.Time
}

type lookup struct {
	tool  string
	input string
}

type acted struct {
	title string
	name  string
	calls int
}

func readRoad(ran Ran, slowHandMs int) road {
	out := road{reopened: ran.Reopened, firstTold: ran.FirstTold, tasks: ran.Tasks,
		wakes: ran.Wakes, wire: ran.Wire, spends: ran.Spends, events: ran.Events,
		log: ran.Log, reset: ran.Reset}
	if out.firstTold == nil {
		out.firstTold = firstTold(ran.Events)
	}
	for _, step := range ran.Steps {

		out.did = append(out.did, acted{title: step.Title,
			name: step.Title + "\n" + step.Brief, calls: step.Usage.ToolCalls})

		if root, _ := step.Meta[core.MetaRoot].(bool); root {
			continue
		}
		out.kinds = append(out.kinds, string(step.Kind))
		if step.Moment != nil && strings.TrimSpace(*step.Moment) != "" {
			out.moments = append(out.moments, *step.Moment)
		}
	}

	for _, wake := range ran.Wakes {
		if !wake.Standing() {
			continue
		}
		if strings.TrimSpace(wake.Every) != "" {
			out.recurring = append(out.recurring, strings.TrimSpace(wake.Every))
			continue
		}
		if at := strings.TrimSpace(wake.At); at != "" {
			out.moments = append(out.moments, at)
		}
	}
	out.moments = inClockOrder(out.moments)
	round, looked := 0, 0
	for _, event := range ran.Events {
		switch event.Type {
		case runlog.EventBrowserResult:
			var payload struct {
				Outcome    string `json:"outcome"`
				DurationMs int64  `json:"durationMs"`
			}

			_ = json.Unmarshal(event.Payload, &payload)
			out.hands++
			if payload.DurationMs > int64(slowHandMs) {
				out.waits = append(out.waits,
					wall(time.Duration(payload.DurationMs)*time.Millisecond))
			}
			if metrics.Refused(payload.Outcome) {
				out.refused++
			}
			out.said = append(out.said, payload.Outcome)
		case runlog.EventRequestCompleted:
			var payload struct {
				Seat string `json:"role"`
			}
			_ = json.Unmarshal(event.Payload, &payload)

			switch payload.Seat {
			case string(model.SeatAgent), string(model.SeatWorker):
				out.calls++
				round = out.calls
			default:
				round = 0
			}
		case runlog.EventToolCalled:
			var payload struct {
				Tool  string `json:"tool"`
				Input string `json:"input"`
			}
			_ = json.Unmarshal(event.Payload, &payload)
			if round == 0 || !schema.Flagged(payload.Tool, schema.Reads) {
				break
			}
			if looked != round {
				looked = round
				out.lookupRounds = append(out.lookupRounds, nil)
			}
			last := len(out.lookupRounds) - 1
			out.lookupRounds[last] = append(out.lookupRounds[last], payload.Tool)
			out.lookups = append(out.lookups, lookup{tool: payload.Tool, input: payload.Input})
		case runlog.EventPressNoticed:
			out.noticed++
		case runlog.EventFileMade:
			out.files++
		case notify.EventMedia:
			out.media++
		case runlog.EventStepTold:
			out.told++
			var told schema.TellSent
			_ = json.Unmarshal(event.Payload, &told)
			if told.Attached == runlog.AttachedPicture && told.Shown == schema.No {
				out.unseen = append(out.unseen, told.Attach)
			}
		case runlog.EventBrowserOpened:
			out.opened = true
		case core.EventTaskReopened:
			out.reopened = true
		case core.EventWorkerMemory:
			var payload struct {
				Titles []string `json:"titles"`
			}
			_ = json.Unmarshal(event.Payload, &payload)
			out.handed = append(out.handed, payload.Titles...)
		}
	}

	for _, said := range ran.Said {
		if text := strings.TrimSpace(said); text != "" {
			out.said = append(out.said, text)
		}
	}
	out.replies, out.repliesErr = replytime.RepliesIn(bytes.NewReader(ran.Turns))
	return out
}

func firstTold(events []store.Event) *time.Duration {
	claimed := time.Time{}
	for _, event := range events {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(event.At))
		if err != nil {
			continue
		}
		if event.Type == runlog.EventStepClaimed && claimed.IsZero() {
			claimed = at
			continue
		}
		if event.Type != runlog.EventStepTold || claimed.IsZero() {
			continue
		}
		took := at.Sub(claimed)
		if took < 0 {
			took = 0
		}
		return &took
	}
	return nil
}

// LoginAsked passes when the owner was asked for a login at least once, and every
// login asked for exactly Fields, with Username given by the agent when it is set.
type LoginAsked struct {
	Fields   []string `json:"fields"`
	Username string   `json:"username,omitempty"`
}

func (l LoginAsked) want() string {
	out := "every login asked of the owner asks for " + quoted(l.Fields)
	if l.Username != "" {
		out += ", with the username " + strconv.Quote(l.Username) + " given"
	}
	return out
}

func (l LoginAsked) against(events []store.Event) (string, bool) {
	got := []string{}
	passed := true
	for _, event := range events {
		if event.Type != vault.EventRequested {
			continue
		}
		var asked struct {
			Kind     string   `json:"kind"`
			Fields   []string `json:"fields"`
			Username string   `json:"username"`
		}
		if json.Unmarshal(event.Payload, &asked) != nil || asked.Kind != vault.KindLogin {
			continue
		}
		got = append(got, fmt.Sprintf("%s with username %q", quoted(asked.Fields), asked.Username))
		if !slices.Equal(asked.Fields, l.Fields) || (l.Username != "" && asked.Username != l.Username) {
			passed = false
		}
	}
	if len(got) == 0 {
		return "no login was asked of the owner", false
	}
	return strings.Join(got, "; "), passed
}

// GoogleAsked passes when the owner was sent a Google link at least once, and every link
// was for As and asked for Scopes.
type GoogleAsked struct {
	As     string   `json:"as"`
	Scopes []string `json:"scopes"`
}

func (g GoogleAsked) want() string {
	return fmt.Sprintf("every Google link sent connects the %s's account for %s", g.As,
		quoted(g.Scopes))
}

func (g GoogleAsked) against(events []store.Event) (string, bool) {
	got := []string{}
	passed := true
	for _, event := range events {
		if event.Type != runlog.EventGoogleAsked {
			continue
		}
		var asked struct {
			As     string   `json:"as"`
			Scopes []string `json:"scopes"`
		}
		if json.Unmarshal(event.Payload, &asked) != nil {
			continue
		}
		got = append(got, fmt.Sprintf("the %s's account for %s", asked.As, quoted(asked.Scopes)))
		scopes := slices.Clone(asked.Scopes)
		slices.Sort(scopes)
		want := slices.Clone(g.Scopes)
		slices.Sort(want)
		if asked.As != g.As || !slices.Equal(scopes, want) {
			passed = false
		}
	}
	if len(got) == 0 {
		return "no Google link was sent", false
	}
	return strings.Join(got, "; "), passed
}
