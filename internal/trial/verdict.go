package trial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"errata-agent/internal/core"
	"errata-agent/internal/model"
	calls "errata-agent/internal/runner"
	"errata-agent/internal/store"
)

// VerdictFile holds the cases `trial verdict` runs the verdict step on.
const VerdictFile = "trials/verdict/cases.json"

// PagePlaceholder in a case's watched text is replaced by the page's address.
const PagePlaceholder = "{page}"

// VerdictCaseWait caps one case's verdict step.
const VerdictCaseWait = 3 * time.Minute

// VerdictCase is one watch the verdict step is asked about at one fire, and
// the verdict it should give.
type VerdictCase struct {
	Name    string `json:"name"`
	Page    string `json:"page"`
	Watched string `json:"watched"`
	Trigger string `json:"trigger"`
	Stop    string `json:"stop,omitempty"`
	// Last is the body of what the watch's last watcher wrote; empty is none.
	Last     string `json:"last,omitempty"`
	Want     string `json:"want"`
	WantStop bool   `json:"wantStop"`
}

func LoadVerdictCases(path string) ([]VerdictCase, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var cases []VerdictCase
	if err := json.Unmarshal(raw, &cases); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	seen := map[string]bool{}
	for _, one := range cases {
		switch {
		case strings.TrimSpace(one.Name) == "" || seen[one.Name]:
			return nil, fmt.Errorf("%s: a case has no name or a name used twice: %q", path,
				one.Name)
		case !strings.Contains(one.Watched, PagePlaceholder) || one.Page == "":
			return nil, fmt.Errorf("%s: %s names no page in its watched text", path, one.Name)
		case strings.TrimSpace(one.Trigger) == "":
			return nil, fmt.Errorf("%s: %s has no trigger", path, one.Name)
		}
		switch one.Want {
		case store.VerdictTrue, store.VerdictFalse, store.VerdictUnreadable:
		default:
			return nil, fmt.Errorf("%s: %s wants %q, and a verdict is true, false or "+
				"unreadable", path, one.Name, one.Want)
		}
		seen[one.Name] = true
	}
	return cases, nil
}

// OnlyCases returns the named cases in the file's order, or every case where
// names is empty.
func OnlyCases(cases []VerdictCase, names []string) ([]VerdictCase, error) {
	if len(names) == 0 {
		return cases, nil
	}
	want := map[string]bool{}
	for _, name := range names {
		want[name] = true
	}
	out := []VerdictCase{}
	for _, one := range cases {
		if want[one.Name] {
			out = append(out, one)
			delete(want, one.Name)
		}
	}
	if len(want) > 0 {
		missing := []string{}
		for name := range want {
			missing = append(missing, name)
		}
		sort.Strings(missing)
		return nil, fmt.Errorf("no case named %s", strings.Join(missing, ", "))
	}
	return out, nil
}

// VerdictResult is one run of the verdict step on one case.
type VerdictResult struct {
	Name     string   `json:"name"`
	Want     string   `json:"want"`
	WantStop bool     `json:"wantStop"`
	Trigger  string   `json:"trigger"`
	Stop     bool     `json:"stop"`
	Right    bool     `json:"right"`
	Why      string   `json:"why"`
	Read     []string `json:"read"`
	Calls    int      `json:"calls"`
	Tools    int      `json:"tools"`
	Models   []string `json:"models"`
	WallMs   int64    `json:"wallMs"`
	Input    int      `json:"input"`
	Cached   int      `json:"cached"`
	Output   int      `json:"output"`
	CostUSD  float64  `json:"costUsd"`
	Failed   int      `json:"failedCalls,omitempty"`
}

// VerdictRun is one pass of `trial verdict`: one model and effort on a set of
// cases.
type VerdictRun struct {
	Label     string          `json:"label,omitempty"`
	Provider  string          `json:"provider"`
	Model     string          `json:"model"`
	Effort    string          `json:"effort"`
	Site      string          `json:"site"`
	StartedAt string          `json:"startedAt"`
	Results   []VerdictResult `json:"results"`
	Summary   VerdictSummary  `json:"summary"`
}

type VerdictSummary struct {
	Runs         int      `json:"runs"`
	Right        int      `json:"right"`
	Wrong        []string `json:"wrong"`
	MedianWallMs int64    `json:"medianWallMs"`
	WorstWallMs  int64    `json:"worstWallMs"`
	Input        float64  `json:"inputPerFire"`
	Cached       float64  `json:"cachedPerFire"`
	Output       float64  `json:"outputPerFire"`
	CostUSD      float64  `json:"costPerFire"`
}

// RunVerdicts asks the verdict step about each case repeat times, on a record
// in dataDir that holds a sign-in, against the test site at site.
func RunVerdicts(ctx context.Context, dataDir, site string, models *model.Registry,
	cases []VerdictCase, repeat int, progress func(VerdictResult)) (VerdictRun, error) {

	run := VerdictRun{Provider: models.Selected(), Model: model.ModelFor(model.SeatVerdict),
		Effort: model.EffortFor(model.SeatVerdict), Site: site,
		StartedAt: time.Now().UTC().Format(time.RFC3339)}
	db, err := store.Open(dataDir)
	if err != nil {
		return run, err
	}
	defer db.Close()
	loop := core.New(db, models, nil)
	loop.Runner.Web = noIndex{}
	defer loop.Wait()
	for i := 0; i < max(1, repeat); i++ {
		for _, one := range cases {
			if err := ctx.Err(); err != nil {
				return run, err
			}
			result, err := judgeCase(ctx, loop, site, one)
			if err != nil {
				return run, fmt.Errorf("%s: %w", one.Name, err)
			}
			run.Results = append(run.Results, result)
			if progress != nil {
				progress(result)
			}
		}
	}
	run.Summary = SummariseVerdicts(run.Results)
	return run, nil
}

func judgeCase(ctx context.Context, loop *core.Core, site string, one VerdictCase) (
	VerdictResult, error) {

	db := loop.Store
	task, err := db.CreateTask("a watch on "+one.Name, store.Constraints{})
	if err != nil {
		return VerdictResult{}, err
	}
	now := time.Now()
	page := strings.TrimRight(site, "/") + one.Page
	wake, err := db.AddWake(store.WakeInput{Kind: store.WakeCadence,
		At: now.Add(time.Minute), Every: "2m", Prompt: "Tell the owner.",
		Trigger: one.Trigger, TaskID: task.ID,
		Watch: strings.ReplaceAll(one.Watched, PagePlaceholder, page), Stop: one.Stop})
	if err != nil {
		return VerdictResult{}, err
	}
	if strings.TrimSpace(one.Last) != "" {
		step, err := db.AddStep(store.StepInput{TaskID: task.ID, Kind: store.KindWorker,
			Title: "watcher", Meta: map[string]any{store.StepMetaWatch: wake.ID}})
		if err != nil {
			return VerdictResult{}, err
		}
		if _, err := db.AddArtifact(store.ArtifactInput{TaskID: task.ID, StepID: step.ID,
			Kind: store.KindDigest, Title: "What the watch found", Body: one.Last}); err != nil {
			return VerdictResult{}, err
		}
	}

	bounded, cancel := context.WithTimeout(ctx, VerdictCaseWait)
	defer cancel()
	started := time.Now()
	verdict := loop.Judge(bounded, wake, now)
	result := VerdictResult{Name: one.Name, Want: one.Want, WantStop: one.WantStop,
		Trigger: verdict.Trigger, Stop: verdict.Stop, Why: verdict.Why, Read: verdict.Read,
		Calls: verdict.Calls, Tools: verdict.Tools,
		WallMs: time.Since(started).Milliseconds()}
	result.Right = verdict.Trigger == one.Want && verdict.Stop == one.WantStop

	events, err := db.EventsForTask(task.ID)
	if err != nil {
		return result, err
	}
	seen := map[string]bool{}
	for _, event := range events {
		switch event.Type {
		case calls.EventRequestFailed:
			result.Failed++
		case calls.EventRequestCompleted:
			var done struct {
				Model  string `json:"model"`
				Input  int    `json:"inputTokens"`
				Cached int    `json:"cachedTokens"`
				Output int    `json:"outputTokens"`
			}
			if err := json.Unmarshal(event.Payload, &done); err != nil {
				return result, err
			}
			result.Input += done.Input
			result.Cached += done.Cached
			result.Output += done.Output
			result.CostUSD += model.Cost(model.RateFor(done.Model), done.Input, done.Cached,
				done.Output)
			if !seen[done.Model] {
				seen[done.Model] = true
				result.Models = append(result.Models, done.Model)
			}
		}
	}
	return result, nil
}

func SummariseVerdicts(results []VerdictResult) VerdictSummary {
	summary := VerdictSummary{Runs: len(results), Wrong: []string{}}
	if len(results) == 0 {
		return summary
	}
	walls := []int64{}
	for _, result := range results {
		if result.Right {
			summary.Right++
		} else {
			summary.Wrong = append(summary.Wrong, result.Name)
		}
		walls = append(walls, result.WallMs)
		summary.Input += float64(result.Input)
		summary.Cached += float64(result.Cached)
		summary.Output += float64(result.Output)
		summary.CostUSD += result.CostUSD
	}
	sort.Slice(walls, func(i, j int) bool { return walls[i] < walls[j] })
	summary.MedianWallMs = walls[len(walls)/2]
	if len(walls)%2 == 0 {
		summary.MedianWallMs = (walls[len(walls)/2-1] + walls[len(walls)/2]) / 2
	}
	summary.WorstWallMs = walls[len(walls)-1]
	n := float64(len(results))
	summary.Input /= n
	summary.Cached /= n
	summary.Output /= n
	summary.CostUSD /= n
	return summary
}

// Line is one line per result: the case, right or wrong, and what came back.
func (r VerdictResult) Line() string {
	mark := "right"
	if !r.Right {
		mark = fmt.Sprintf("WRONG (want %s stop=%v)", r.Want, r.WantStop)
	}
	return fmt.Sprintf("%-22s %s · %s stop=%v · %d calls · %.1fs · %d/%d/%d · $%.4f · %s",
		r.Name, mark, r.Trigger, r.Stop, r.Calls, float64(r.WallMs)/1000, r.Input, r.Cached,
		r.Output, r.CostUSD, r.Why)
}

func (s VerdictSummary) Line() string {
	return fmt.Sprintf("%d of %d right · wrong: %s · wall median %.1fs worst %.1fs · "+
		"per fire %.0f in (%.0f cached) %.0f out · $%.4f",
		s.Right, s.Runs, strings.Join(s.Wrong, ", "), float64(s.MedianWallMs)/1000,
		float64(s.WorstWallMs)/1000, s.Input, s.Cached, s.Output, s.CostUSD)
}

// WriteVerdictRun writes run as JSON into out and returns the file's path.
func WriteVerdictRun(out string, run VerdictRun) (string, error) {
	if err := os.MkdirAll(out, 0o755); err != nil {
		return "", err
	}
	raw, err := json.MarshalIndent(run, "", "  ")
	if err != nil {
		return "", err
	}
	name := fmt.Sprintf("%s-verdict-%s-%s.json", stamp(time.Now()), Slug(run.Model),
		Slug(run.Effort))
	path := filepath.Join(out, name)
	return path, os.WriteFile(path, append(raw, '\n'), 0o644)
}

// noIndex is the `web` tool's index during `trial verdict`: the verdict step
// holds the tool, as it does where a search index is configured, and a search
// returns no results.
type noIndex struct{}

var errNoIndex = errors.New("no search index is configured here")

func (noIndex) Search(context.Context, string) (string, error) { return "", errNoIndex }

func (noIndex) Name() string { return "none" }
