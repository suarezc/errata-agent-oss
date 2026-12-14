package cli

import (
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"sort"
	"strconv"
	"strings"
)

func serverFamily() family {
	return family{
		name: "server",
		line: "What the server is running on, and whether it is ready.",
		about: `The server is the machine on the other side of the bridge. It holds the
record, the vault, the model keys and the owner's channels; this box holds a
token and an address. Read this family to find out what that machine is
configured with before you rely on it.

Nothing in this family changes anything.`,
		verbs: []verb{{
			name:  "status",
			line:  "Print what the server is running on, and whether it is ready.",
			usage: "errata server status [--json]",
			about: `Reach for this before a run relies on the far side, and again when a call
fails in a way that looks like the server rather than your command line. It
says which model is selected and whether that model can run tools at all,
which browser a step would drive, whether the owner can be messaged, what the
agent knows of the owner, and what time the server thinks it is.

It is also the cheapest proof that this box's address and token work, because
it is an ordinary call and fails the way any other call would.

Without --json each field prints on one line, nested names joined by dots.
With --json the server's own answer is printed unchanged.`,
			bind: func(fs *flag.FlagSet) func(*env) error {
				return serverStatus
			},
		}},
	}
}

func serverStatus(e *env) error {
	body, err := e.bridge.get("/status", nil)
	if err != nil {
		return err
	}
	defer body.Close()
	if e.json {
		_, err := io.Copy(e.out, body)
		return err
	}
	var answer any
	if err := json.NewDecoder(body).Decode(&answer); err != nil {
		return &unreachable{"the server's answer could not be read: " + err.Error()}
	}
	writeFields(e.out, flatten("", answer))
	return nil
}

type field struct{ key, value string }

func flatten(prefix string, value any) []field {
	switch v := value.(type) {
	case map[string]any:
		if len(v) == 0 {
			return []field{{prefix, "(none)"}}
		}
		keys := make([]string, 0, len(v))
		for key := range v {
			keys = append(keys, key)
		}
		sort.Strings(keys)
		var out []field
		for _, key := range keys {
			out = append(out, flatten(join(prefix, key), v[key])...)
		}
		return out
	case []any:
		if len(v) == 0 {
			return []field{{prefix, "(none)"}}
		}
		var out []field
		for i, item := range v {
			out = append(out, flatten(fmt.Sprintf("%s[%d]", prefix, i), item)...)
		}
		return out
	case nil:
		return []field{{prefix, "(none)"}}
	case float64:
		return []field{{prefix, strconv.FormatFloat(v, 'f', -1, 64)}}
	case string:
		if strings.TrimSpace(v) == "" {
			return []field{{prefix, `""`}}
		}
		return []field{{prefix, oneLine(v)}}
	default:
		return []field{{prefix, fmt.Sprint(v)}}
	}
}

func join(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}

func writeFields(out io.Writer, fields []field) {
	width := 0
	for _, f := range fields {
		if len(f.key) > width {
			width = len(f.key)
		}
	}
	for _, f := range fields {
		fmt.Fprintf(out, "%-*s  %s\n", width, f.key, f.value)
	}
}

func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}
