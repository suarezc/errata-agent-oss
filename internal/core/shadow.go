package core

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"errata-agent/internal/desk"
	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

// The shadow memory is a second tree beside the live one that no turn reads.
// Its passes write nothing the live agent reads: their model calls and turn
// logs go to a store of their own under ShadowDir.
const (
	EnvShadowMemory = "ERRATA_AGENT_SHADOW_MEMORY"

	ShadowTreeDir = "memory-shadow"
	ShadowDir     = "shadow"
	ShadowTopFile = "top.md"
	ShadowLog     = "shadow-writer"
	ByShadow      = "shadow"

	EventShadowPassed = "shadow.passed"
	EventShadowFailed = "shadow.failed"
)

func ShadowOn() bool { return strings.TrimSpace(os.Getenv(EnvShadowMemory)) == "1" }

// ShadowPass is what one shadow pass wrote to its tree and what it spent.
type ShadowPass struct {
	Kind     string      `json:"kind"`
	For      string      `json:"for"`
	Written  []string    `json:"written,omitempty"`
	Deleted  []string    `json:"deleted,omitempty"`
	Skipped  []skipped   `json:"skipped,omitempty"`
	TopWords int         `json:"topWords"`
	Usage    store.Usage `json:"usage"`
	CostUSD  float64     `json:"costUsd"`
	WallMs   int64       `json:"wallMs"`
}

// shadowAfter runs the shadow pass for an occasion the live writer has just
// written. A failure is recorded in the shadow's own store and nowhere else.
func (c *Core) shadowAfter(ctx context.Context, occ occasion) {
	_, _ = c.shadowPass(ctx, occ)
}

func (c *Core) ShadowDay(ctx context.Context, date string) (ShadowPass, error) {
	date = strings.TrimSpace(date)
	record, err := c.dayText(date)
	if err != nil {
		return ShadowPass{}, err
	}
	return c.shadowPass(ctx, occasion{kind: store.KindDay, title: date, date: date,
		record: record})
}

func (c *Core) ShadowWeek(ctx context.Context, sunday string) (ShadowPass, error) {
	sunday = strings.TrimSpace(sunday)
	if _, _, err := c.dayBounds(sunday); err != nil {
		return ShadowPass{}, err
	}
	return c.shadowPass(ctx, occasion{kind: store.KindWeek, title: WeekTitle(sunday),
		date: sunday})
}

func (c *Core) dayText(date string) (string, error) {
	from, to, err := c.dayBounds(date)
	if err != nil {
		return "", err
	}
	parts, err := c.dayRecord(from, to)
	if err != nil {
		return "", err
	}
	return strings.Join(parts, ""), nil
}

// shadowWeekRecord is the record of each day of the week ending on sunday:
// the shadow's week reads the days themselves, not the live writer's documents.
func (c *Core) shadowWeekRecord(sunday string) (string, error) {
	end, err := time.Parse(DayFormat, sunday)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for back := 6; back >= 0; back-- {
		date := end.AddDate(0, 0, -back).Format(DayFormat)
		text, err := c.dayText(date)
		if err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "<day date=%q>\n%s\n</day>\n", date, strings.TrimSpace(text))
	}
	return b.String(), nil
}

func (c *Core) ShadowTree() string { return filepath.Join(c.Store.DataDir(), ShadowTreeDir) }

func (c *Core) shadowPass(ctx context.Context, occ occasion) (ShadowPass, error) {
	started := time.Now()
	pass := ShadowPass{Kind: occ.kind, For: occ.title}
	own, err := store.Open(filepath.Join(c.Store.DataDir(), ShadowDir))
	if err != nil {
		return pass, err
	}
	defer own.Close()
	fail := func(err error) (ShadowPass, error) {
		_ = own.Append(EventShadowFailed, store.EventIDs{}, map[string]any{
			"kind": occ.kind, "for": occ.title, "why": err.Error(), "by": ByShadow,
		})
		return pass, err
	}
	record := occ.record
	if occ.kind == store.KindWeek {
		if record, err = c.shadowWeekRecord(occ.date); err != nil {
			return fail(err)
		}
	}
	tree := c.ShadowTree()
	if err := startShadowTree(tree); err != nil {
		return fail(err)
	}
	stamp := time.Now().UTC().Format("20060102T150405Z")
	d, err := desk.Open(tree, filepath.Join(own.DataDir(), DeskDir),
		occ.kind+"-"+occ.date+"-"+stamp)
	if err != nil {
		return fail(err)
	}
	if err := d.Put("record.md", record); err != nil {
		return fail(err)
	}
	// The sites and the profile are copies to read; nothing is landed from them.
	if _, err := c.putSites(d); err != nil {
		return fail(err)
	}
	if _, err := c.putProfile(d); err != nil {
		return fail(err)
	}
	caller := &runner.Caller{
		Store: own, Models: c.Models, LogPath: turnlog.ChannelPath(ShadowLog),
		LogSeat: turnlog.SeatWriter,
		Input:   map[string]any{"by": ByShadow, "kind": occ.kind, "for": occ.title},
		Effort:  model.EffortFor(model.SeatWriter),
	}
	before, _ := turnlog.Read(own.DataDir(), caller.LogPath)
	landed, failed := false, error(nil)
	talkAtDesk(ctx, d, caller, prompts.ShadowDeskSystem(), shadowBrief(occ),
		func() (string, runner.Done) {
			landShadow(&pass, d, tree, occ)
			landed = true
			raw, _ := json.Marshal(struct {
				Written []string  `json:"written,omitempty"`
				Deleted []string  `json:"deleted,omitempty"`
				Skipped []skipped `json:"skipped,omitempty"`
			}{pass.Written, pass.Deleted, pass.Skipped})
			return string(raw), runner.Stop
		},
		func(err error) { failed = err })
	after, _ := turnlog.Read(own.DataDir(), caller.LogPath)
	if len(after) >= len(before) {
		for _, turn := range after[len(before):] {
			used := store.UsageOfTurn(turn)
			pass.Usage.Add(used)
			if turn.Kind == turnlog.KindModel {
				pass.CostUSD += model.Cost(model.RateFor(turn.Model), used.InputTokens,
					used.CacheReadTokens, used.OutputTokens)
			}
		}
	}
	pass.TopWords = prompts.OnePagerWords(readOr(filepath.Join(tree, ShadowTopFile)))
	pass.WallMs = time.Since(started).Milliseconds()
	if !landed {
		if failed == nil {
			failed = errors.New("the " + occ.kind + " pass ended without done")
		}
		return fail(failed)
	}
	_ = own.Append(EventShadowPassed, store.EventIDs{}, map[string]any{
		"kind": occ.kind, "for": occ.title, "written": pass.Written, "deleted": pass.Deleted,
		"skipped": pass.Skipped, "topWords": pass.TopWords, "usage": pass.Usage,
		"costUsd": pass.CostUSD, "wallMs": pass.WallMs, "log": d.Log(), "by": ByShadow,
	})
	return pass, nil
}

func shadowBrief(occ occasion) string {
	if occ.kind == store.KindWeek {
		return fmt.Sprintf("The owner's week ending %s has ended in their own timezone.\n\n"+
			"Its seven days are in /desk/record.md. Its notes go in /desk/memory/weeks/%s.md.\n",
			occ.date, occ.date)
	}
	return fmt.Sprintf("The owner's day %s has ended in their own timezone.\n\n"+
		"Its record is /desk/record.md. Its notes go in /desk/memory/days/%s.md.\n",
		occ.date, occ.date)
}

// landShadow writes each Markdown file the pass changed into the shadow tree
// and commits it. A top page over the cap leaves the old one in place.
func landShadow(pass *ShadowPass, d *desk.Desk, tree string, occ occasion) {
	changes, err := d.Changes()
	if err != nil {
		pass.Skipped = append(pass.Skipped, skipped{Path: d.Root, Why: err.Error()})
		return
	}
	for _, change := range changes {
		where := filepath.Join(tree, filepath.FromSlash(change.Path))
		switch {
		case !strings.HasSuffix(change.Path, ".md"):
			pass.Skipped = append(pass.Skipped, skipped{Path: change.Path,
				Why: "the memory keeps only Markdown files"})
		case change.Path == ShadowTopFile && change.Gone:
			pass.Skipped = append(pass.Skipped, skipped{Path: change.Path,
				Why: "the top page stays"})
		case change.Path == ShadowTopFile &&
			prompts.OnePagerWords(change.Text) > prompts.OnePagerCap:
			pass.Skipped = append(pass.Skipped, skipped{Path: change.Path,
				Why: fmt.Sprintf("top.md holds %d words, and the top page holds at most %d",
					prompts.OnePagerWords(change.Text), prompts.OnePagerCap)})
		case change.Gone:
			if err := os.Remove(where); err != nil && !errors.Is(err, os.ErrNotExist) {
				pass.Skipped = append(pass.Skipped, skipped{Path: change.Path, Why: err.Error()})
				continue
			}
			pass.Deleted = append(pass.Deleted, change.Path)
		default:
			err := os.MkdirAll(filepath.Dir(where), 0o700)
			if err == nil {
				err = os.WriteFile(where, []byte(change.Text), 0o600)
			}
			if err != nil {
				pass.Skipped = append(pass.Skipped, skipped{Path: change.Path, Why: err.Error()})
				continue
			}
			pass.Written = append(pass.Written, change.Path)
		}
	}
	if len(pass.Written)+len(pass.Deleted) == 0 {
		return
	}
	title := "Day " + occ.title
	if occ.kind == store.KindWeek {
		title = occ.title
	}
	message := []string{"commit", "-q", "-m", title}
	if log := d.Log(); log != "" {
		message = append(message, "-m", log)
	}
	status, err := shadowGit(tree, "status", "--porcelain")
	if err == nil && strings.TrimSpace(status) != "" {
		if _, err = shadowGit(tree, "add", "-A"); err == nil {
			_, err = shadowGit(tree, message...)
		}
	}
	if err != nil {
		pass.Skipped = append(pass.Skipped, skipped{Path: tree, Why: err.Error()})
	}
}

func startShadowTree(tree string) error {
	if _, err := os.Stat(filepath.Join(tree, ".git")); err == nil {
		return nil
	}
	if err := os.MkdirAll(tree, 0o700); err != nil {
		return err
	}
	if _, err := shadowGit(tree, "init", "-q"); err != nil {
		return err
	}
	_, err := shadowGit(tree, "commit", "-q", "--allow-empty", "-m", "Empty tree")
	return err
}

func shadowGit(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	env := []string{}
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			env = append(env, kv)
		}
	}
	cmd.Env = append(env, "GIT_AUTHOR_NAME=errata-agent writer",
		"GIT_AUTHOR_EMAIL=agent@errata.example", "GIT_COMMITTER_NAME=errata-agent writer",
		"GIT_COMMITTER_EMAIL=agent@errata.example")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
}

func readOr(path string) string {
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	return string(raw)
}
