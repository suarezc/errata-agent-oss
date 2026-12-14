package cli

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"strings"

	"errata-agent/internal/turnlog"
)

const summaryWidth = 120

func transcriptsFamily() family {
	return family{
		name: "transcripts",
		line: "The record of what an agent did, turn by turn.",
		about: `Every model call, every tool call and every tool result is a turn, and the
turns of a run in order are its record. Read this family to find out what
actually happened — what a worker was shown, what it called, and what came
back — instead of inferring it from a summary.

A step is one worker's run. A task is the whole thread the owner asked for,
and it holds steps.`,
		verbs: []verb{{
			name:  "read",
			line:  "Print the turns of one step, or of a whole task.",
			usage: "errata transcripts read (--step <id> | --task <id>) [--kind <kind>] [--limit <n>] [--json]",
			about: `Name exactly one of --step or --task. A task prints its own log first and then
each of its steps, in order.

Reach for this to read work that is already done: an earlier step of your own,
or a worker's. A record is long, so narrow it with --kind, or take the newest
turns with --limit, before reading one whole.

Each line is one turn, cut to fit. Take --json for the turns whole: one JSON
object per line, which jq reads as a stream.`,
			bind: func(fs *flag.FlagSet) func(*env) error {
				step := fs.String("step", "", "the `id` of the step whose turns to print")
				task := fs.String("task", "", "the `id` of the task whose turns to print")
				kind := fs.String("kind", "",
					"print only turns of this `kind`: model, tool, action, item, amend or compact")
				limit := fs.Int("limit", 0,
					"print at most `n` turns, keeping the newest; 0 prints every turn")
				return func(e *env) error {
					return transcriptsRead(e, *step, *task, *kind, *limit)
				}
			},
		}},
	}
}

func transcriptsRead(e *env, step, task, kind string, limit int) error {
	path := ""
	switch {
	case step != "" && task != "":
		return &misuse{"errata transcripts read takes --step or --task, and was given both"}
	case step != "":
		path = "/steps/" + url.PathEscape(step) + "/turns"
	case task != "":
		path = "/tasks/" + url.PathEscape(task) + "/turns"
	default:
		return &misuse{"errata transcripts read needs --step or --task, and was given neither"}
	}
	if limit < 0 {
		return &misuse{"--limit counts turns, so it is 0 or more"}
	}
	body, err := e.bridge.get(path, nil)
	if err != nil {
		return err
	}
	defer body.Close()

	var newest []line
	reader := bufio.NewReader(body)
	for {
		text, readErr := reader.ReadString('\n')
		if parsed, ok := readLine(text, kind); ok {
			if limit == 0 {
				if err := writeTurn(e, parsed); err != nil {
					return err
				}
			} else {
				newest = append(newest, parsed)
				if len(newest) > limit {
					newest = newest[1:]
				}
			}
		}
		if readErr != nil {
			if readErr == io.EOF {
				break
			}
			return &unreachable{"the record stopped mid-answer: " + readErr.Error()}
		}
	}
	for _, parsed := range newest {
		if err := writeTurn(e, parsed); err != nil {
			return err
		}
	}
	return nil
}

type line struct {
	raw  string
	turn turnlog.Turn
	read bool
}

func readLine(text, kind string) (line, bool) {
	text = strings.TrimSpace(text)
	if text == "" {
		return line{}, false
	}
	out := line{raw: text}
	if err := json.Unmarshal([]byte(text), &out.turn); err == nil {
		out.read = true
	}
	if kind != "" && (!out.read || out.turn.Kind != kind) {
		return line{}, false
	}
	return out, true
}

func writeTurn(e *env, l line) error {
	if e.json {
		_, err := fmt.Fprintln(e.out, l.raw)
		return err
	}
	_, err := fmt.Fprintln(e.out, summarize(l))
	return err
}

func summarize(l line) string {
	if !l.read {
		return cut(oneLine(l.raw))
	}
	t := l.turn
	return fmt.Sprintf("%4d  %-24s  %-7s  %-8s  %s",
		t.N, dash(t.At), dash(t.Kind), dash(t.Seat), cut(oneLine(said(t))))
}

func said(t turnlog.Turn) string {
	switch t.Kind {
	case turnlog.KindModel:
		return strings.TrimSpace(t.Model + " " + t.RawReply)
	case turnlog.KindTool, turnlog.KindAction:
		return strings.TrimSpace(t.ToolName + " " + t.ToolInput + " -> " + t.ToolOutput)
	}
	for _, piece := range []string{t.ToolOutput, t.RawReply, t.ToolInput, t.Prompt} {
		if strings.TrimSpace(piece) != "" {
			return piece
		}
	}
	return ""
}

func cut(text string) string {
	runes := []rune(text)
	if len(runes) <= summaryWidth {
		return text
	}
	return string(runes[:summaryWidth]) + "…"
}

func dash(text string) string {
	if strings.TrimSpace(text) == "" {
		return "-"
	}
	return text
}
