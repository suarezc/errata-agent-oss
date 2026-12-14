package trial

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

type Trial struct {
	Name string `json:"name"`
	Goal string `json:"goal"`

	Sources []Source `json:"sources,omitempty"`

	NotBefore string `json:"notBefore,omitempty"`

	Ledger *LedgerCheck `json:"ledger,omitempty"`

	Record *RecordCheck `json:"record,omitempty"`

	Answer []Reply `json:"answer,omitempty"`

	// Owner is what the owner wants and knows. A message no reply matches is
	// read by a model playing the owner, which replies or does not.
	Owner string `json:"owner,omitempty"`

	Now string `json:"now,omitempty"`

	KeepDate bool `json:"keepDate,omitempty"`

	Wait string `json:"wait,omitempty"`

	// Hold keeps the lane open until this long after the goal was said, once
	// the span has closed, so that a watch the span set can fire.
	Hold string `json:"hold,omitempty"`

	Then string `json:"then,omitempty"`

	MidTurn string `json:"midTurn,omitempty"`

	// Memory is a condition on the writer's passes, which asks no server.
	Memory *MemoryTrial `json:"memory,omitempty"`
}

func (t Trial) wall(run time.Duration) time.Duration {
	held, err := time.ParseDuration(strings.TrimSpace(t.Wait))
	if err != nil || held <= 0 {
		return run
	}
	return held
}

// Wall is how long the condition may take: its own `wait`, or run.
func (t Trial) Wall(run time.Duration) time.Duration { return t.wall(run) }

func (t Trial) held() time.Duration {
	held, err := time.ParseDuration(strings.TrimSpace(t.Hold))
	if err != nil {
		return 0
	}
	return held
}

type Reply struct {
	When string `json:"when"`
	Text string `json:"text"`
}

func (t Trial) replyTo(sent string) (string, bool) {
	said := strings.ToLower(sent)
	for _, reply := range t.Answer {
		when := strings.ToLower(strings.TrimSpace(reply.When))
		if when == "" || strings.Contains(said, when) {
			return reply.Text, true
		}
	}
	return "", false
}

type Source struct {
	Title    string `json:"title"`
	Filename string `json:"filename,omitempty"`
	Body     string `json:"body,omitempty"`
	File     string `json:"file,omitempty"`
}

const (
	TestsiteFile      = "trials/testsite.json"
	SchedulingFile    = "trials/scheduling.json"
	ReadsFile         = "trials/reads.json"
	ReadsUnseededFile = "trials/reads-unseeded.json"
	CorrectionFile    = "trials/correction.json"
	LookupsFile       = "trials/lookups.json"
)

const RaceFile = "trials/race.json"

func Only(trials []Trial, names []string) ([]Trial, error) {
	if len(names) == 0 {
		return trials, nil
	}
	wanted := map[string]bool{}
	for _, name := range names {
		wanted[strings.TrimSpace(name)] = true
	}
	out := make([]Trial, 0, len(names))
	for _, condition := range trials {
		if wanted[condition.Name] {
			out = append(out, condition)
			delete(wanted, condition.Name)
		}
	}
	missing := make([]string, 0, len(wanted))
	for name := range wanted {
		missing = append(missing, name)
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		return nil, fmt.Errorf("no such condition: %s", strings.Join(missing, ", "))
	}
	return out, nil
}

var calendarDate = regexp.MustCompile(`(?i)\b(january|february|march|april|may|june|july|` +
	`august|september|october|november|december) \d{1,2}\b|\b\d{1,2} (january|february|` +
	`march|april|may|june|july|august|september|october|november|december)\b|\b20\d\d-\d\d-\d\d\b`)

// namedDate is the first calendar date the condition says to the agent.
func namedDate(t Trial) string {
	said := []string{t.Goal, t.Then, t.MidTurn, t.Owner}
	for _, reply := range t.Answer {
		said = append(said, reply.Text)
	}
	for _, text := range said {
		if date := calendarDate.FindString(text); date != "" {
			return date
		}
	}
	return ""
}

func Load(path string) ([]Trial, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var trials []Trial
	if err := json.Unmarshal(raw, &trials); err != nil {
		return nil, fmt.Errorf("%s is not a JSON array of trials: %w", path, err)
	}
	if len(trials) == 0 {
		return nil, fmt.Errorf("%s holds no trials", path)
	}
	for i := range trials {
		trials[i].Goal = expand(trials[i].Goal)
		if strings.TrimSpace(trials[i].Goal) == "" {
			return nil, fmt.Errorf("%s: trial %d has no goal", path, i+1)
		}
		if strings.TrimSpace(trials[i].Name) == "" {
			trials[i].Name = Slug(trials[i].Goal)
		}

		if err := trials[i].Record.valid(); err != nil {
			return nil, fmt.Errorf("%s: %s: %w", path, trials[i].Name, err)
		}
		if err := trials[i].Memory.valid(); err != nil {
			return nil, fmt.Errorf("%s: %s: %w", path, trials[i].Name, err)
		}

		if date := namedDate(trials[i]); date != "" && trials[i].Memory == nil &&
			(strings.TrimSpace(trials[i].Now) == "" || !trials[i].KeepDate) {
			return nil, fmt.Errorf("%s: %s: it names the date %q, so it needs `now` before "+
				"that date and `keepDate`, or the real date passes it", path, trials[i].Name, date)
		}

		for _, reply := range trials[i].Answer {
			if strings.TrimSpace(reply.Text) == "" {
				return nil, fmt.Errorf(
					"%s: %s: an answer needs `text`", path, trials[i].Name)
			}
		}

		if wait := strings.TrimSpace(trials[i].Wait); wait != "" {
			held, err := time.ParseDuration(wait)
			if err != nil {
				return nil, fmt.Errorf(
					"%s: %s: `wait` is a duration, like \"8m\": %w",
					path, trials[i].Name, err)
			}
			if held <= 0 {
				return nil, fmt.Errorf("%s: %s: `wait` is %s, which is no wall at all",
					path, trials[i].Name, wait)
			}
		}

		if hold := strings.TrimSpace(trials[i].Hold); hold != "" {
			if held, err := time.ParseDuration(hold); err != nil || held <= 0 {
				return nil, fmt.Errorf("%s: %s: `hold` is a duration above zero, like \"12m\"",
					path, trials[i].Name)
			}
		}

		if now := strings.TrimSpace(trials[i].Now); now != "" {
			if _, err := time.Parse(time.RFC3339, now); err != nil {
				return nil, fmt.Errorf(
					"%s: %s: `now` is an instant, RFC3339 with an offset: %w",
					path, trials[i].Name, err)
			}
		}
		trials[i].Then = expand(trials[i].Then)
		trials[i].MidTurn = expand(trials[i].MidTurn)

		if strings.TrimSpace(trials[i].MidTurn) != "" {
			if len(trials[i].Sources) > 0 || strings.TrimSpace(trials[i].NotBefore) != "" {
				return nil, fmt.Errorf(
					"%s: %s: a `midTurn` condition is said through the owner's "+
						"door, which takes neither `sources` nor `notBefore`",
					path, trials[i].Name)
			}
		}
	}
	return trials, nil
}

// expand fills in the environment's values. os.Expand reads the "$1" of
// "$18.16" as a variable, so a name that starts with a digit is left as written.
func expand(goal string) string {
	return os.Expand(goal, func(name string) string {
		if name != "" && name[0] >= '0' && name[0] <= '9' {
			return "$" + name
		}
		if value := strings.TrimSpace(os.Getenv(name)); value != "" {
			return value
		}
		return "${" + name + "}"
	})
}

func (s Source) body(root string) (string, string, error) {
	if strings.TrimSpace(s.File) == "" {
		return s.Body, s.Filename, nil
	}
	path := s.File
	if !filepath.IsAbs(path) {
		path = filepath.Join(root, path)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", "", fmt.Errorf("source %q: %w", s.Title, err)
	}
	filename := s.Filename
	if filename == "" {
		filename = filepath.Base(path)
	}
	return string(raw), filename, nil
}

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func Slug(text string) string {
	slug := strings.Trim(notSlug.ReplaceAllString(strings.ToLower(text), "-"), "-")
	if len(slug) > 40 {
		slug = strings.Trim(slug[:40], "-")
	}
	if slug == "" {
		slug = "trial"
	}
	return slug
}

func stamp(at time.Time) string { return at.Format("20060102-150405") }
