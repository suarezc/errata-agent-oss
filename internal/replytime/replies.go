package replytime

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode"

	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/turnlog"
)

// AgentLog is the turn log of the agent's conversation with the owner,
// relative to an instance's data directory.
var AgentLog = turnlog.ChannelPath("loop")

// Reply is one owner message read off the agent's turn log and the lookup
// rounds before the agent's first `tell` after it. It holds no text.
type Reply struct {
	Line   int
	At     string
	Rounds int
	Unused bool
}

type logLine struct {
	N          int    `json:"n"`
	At         string `json:"at"`
	Kind       string `json:"kind"`
	Seat       string `json:"role"`
	Said       bool   `json:"said"`
	ToolName   string `json:"tool_name"`
	ToolInput  string `json:"tool_input"`
	ToolOutput string `json:"tool_output"`
}

type round struct {
	lookups  []string
	returned []string
	ended    bool
}

type pending struct {
	start  int64
	line   int
	at     string
	rounds []*round
	joined *pending
}

// A lookup round is a model turn whose calls include a tool flagged Reads. A
// later lookup round is unused when no input of its Reads calls matches (see
// matches) the output of any call from an earlier round of the same reply.
func (p *pending) reply() Reply {
	out := Reply{Line: p.line, At: p.at}
	var returned strings.Builder
	for _, r := range p.rounds {
		if len(r.lookups) > 0 {
			out.Rounds++
			if out.Rounds > 1 && !out.Unused {
				used := false
				for _, input := range r.lookups {
					used = used || matches(input, returned.String())
				}
				out.Unused = !used
			}
		}
		for _, text := range r.returned {
			returned.WriteString("\n" + collapse(text))
		}
	}
	return out
}

func (p *pending) last() *round {
	if p == nil || len(p.rounds) == 0 {
		return nil
	}
	return p.rounds[len(p.rounds)-1]
}

// over reports whether the run under the reply stopped: its last model turn
// wrote text or made no call.
func (p *pending) over() bool {
	last := p.last()
	return last != nil && (last.ended || len(last.returned) == 0)
}

// ReadReplies reads the turn log log of the record at dataDir from byte
// offset from. It returns the replies that went out and the offset to read
// from next, which is the start of an owner message whose reply has not gone
// out yet.
func ReadReplies(dataDir, log string, from int64) ([]Reply, int64, error) {
	raw, size, err := turnlog.ReadFrom(dataDir, log, from)
	if err != nil {
		return nil, from, err
	}
	if size < from {
		from = 0
		if raw, _, err = turnlog.ReadFrom(dataDir, log, 0); err != nil {
			return nil, from, err
		}
	}
	return readReplies(bufio.NewReaderSize(bytes.NewReader(raw), 1<<20), from)
}

// RepliesIn reads the replies that went out in a whole turn log.
func RepliesIn(log io.Reader) ([]Reply, error) {
	out, _, err := readReplies(bufio.NewReader(log), 0)
	return out, err
}

func readReplies(reader *bufio.Reader, from int64) ([]Reply, int64, error) {
	out := []Reply{}
	at, next := from, from
	var open *pending
	for {
		raw, err := reader.ReadBytes('\n')
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, from, err
		}
		start := at
		at += int64(len(raw))
		var line logLine
		if json.Unmarshal(raw, &line) == nil && line.Seat == turnlog.SeatAgent {
			open = step(open, line, start, &out)
		}
		if open == nil {
			next = at
		}
	}
	if open != nil {
		next = open.start
	}
	return out, next, nil
}

// step reads one agent line into the reply under way. An owner message that
// arrives while a run is going on joins its reply. A run that stops with no
// `tell` drops its reply, and the next run answers the message that joined.
func step(open *pending, line logLine, start int64, out *[]Reply) *pending {
	switch line.Kind {
	case turnlog.KindItem:
		if !ownerMessage(line.ToolOutput) {
			return open
		}
		fresh := &pending{start: start, line: line.N, at: line.At}
		if open == nil || (open.last() != nil && open.last().ended) {
			return fresh
		}
		if open.joined == nil {
			open.joined = fresh
		}
	case turnlog.KindModel:
		if open != nil && open.over() {
			open = open.joined
		}
		if open == nil {
			return nil
		}
		open.joined = nil
		open.rounds = append(open.rounds, &round{ended: line.Said})
	case turnlog.KindTool:
		last := open.last()
		if last == nil {
			return open
		}
		if line.ToolName == schema.TellTool {
			*out = append(*out, open.reply())
			return nil
		}
		if schema.Flagged(line.ToolName, schema.Reads) {
			last.lookups = append(last.lookups, line.ToolInput)
		}
		last.returned = append(last.returned, line.ToolOutput)
	}
	return open
}

func ownerMessage(text string) bool {
	return strings.HasPrefix(strings.TrimSpace(text), "<"+prompts.LoopMessageBlock)
}

// matches reports whether a call input uses text from returned: a string
// value of the input of 4 or more characters, a word of it with a digit and 4
// or more characters, or two adjacent words of it of 8 or more characters.
func matches(input, returned string) bool {
	for _, value := range leaves(input) {
		value = collapse(value)
		if len(value) >= 4 && strings.Contains(returned, value) {
			return true
		}
		words := strings.Fields(value)
		for i := range words {
			words[i] = strings.TrimFunc(words[i], func(r rune) bool {
				return unicode.IsPunct(r) && r != '#' && r != '/'
			})
		}
		for i, word := range words {
			if len(word) >= 4 && strings.ContainsAny(word, "0123456789") &&
				strings.Contains(returned, word) {
				return true
			}
			if i+1 < len(words) {
				pair := word + " " + words[i+1]
				if len(pair) >= 8 && strings.Contains(returned, pair) {
					return true
				}
			}
		}
	}
	return false
}

// leaves returns the string values in a JSON input, or the input itself when
// it is not JSON.
func leaves(input string) []string {
	var parsed any
	if json.Unmarshal([]byte(input), &parsed) != nil {
		return []string{input}
	}
	out := []string{}
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case string:
			out = append(out, v)
		case []any:
			for _, one := range v {
				walk(one)
			}
		case map[string]any:
			for _, one := range v {
				walk(one)
			}
		}
	}
	walk(parsed)
	return out
}

func collapse(text string) string {
	return strings.Join(strings.Fields(strings.ToLower(text)), " ")
}
