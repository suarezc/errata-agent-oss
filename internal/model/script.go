package model

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

var DefaultScript = []MockRule{
	DeskWrites(map[string]string{
		"$DOC": "What happened\n- The Q3 budget shift went to the owner and they said yes.\n\n" +
			"Still open\n- Nothing.\n",
		"one-pager.md": "What is standing\n- The Q3 budget shift was put to the owner and " +
			"they said yes (t1)\n\nSubjects\n- Q3 ad budget\n",
	}),
	{

		When:   StepMarker,
		Unless: "<call_output",
		Call:   Calls("search", `{"query":"roas by channel instagram"}`),
	},
	{

		When:   StepMarker,
		Unless: `<call name="write"`,
		Call:   Calls("write", mockWritten),
	},
	{

		When:  StepMarker,
		Reply: "The memo is written. It argues for moving $500.00 a month of Q3 ad budget into Instagram Ads.",
	},
}

// DeskMarker is in the brief of every writer pass at the desk.
const DeskMarker = "/desk/record.md"

// DeskWrites is a writer pass that writes each file, by its path under
// /desk/memory, and ends with done. "$DOC" is the pass's own document.
func DeskWrites(files map[string]string) MockRule {
	paths := make([]string, 0, len(files))
	for path := range files {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	var script strings.Builder
	for _, path := range paths {
		target := path
		if path != "$DOC" {
			target = "'" + path + "'"
		}
		fmt.Fprintf(&script, "mkdir -p \"$(dirname %s)\" && cat > %s <<'MOCKEOF'\n%s\nMOCKEOF\n",
			target, target, strings.TrimRight(files[path], "\n"))
	}
	command, _ := json.Marshal(map[string]string{"command": script.String()})
	return MockRule{
		When: DeskMarker, Unless: "<call_output",
		Call: Calls("bash", string(command)),
		Also: []*MockCall{Calls("done", "{}")},
	}
}

const StepMarker = "You are working this step. Do it."

const mockWritten = `{
  "path": "q3-ad-budget-memo.md",
  "content": "## Recommendation\n\nMove $500 of monthly ad budget from Search to Instagram Ads for Q3.\n\n## Why\n\nInstagram returned 4.1x on $46,000 of spend in Q2, the highest return of any paid channel. Search returned 2.2x on $184,000 — four times the budget for half the return per dollar. The gap has held for two quarters.\n\n## What is not changing\n\nNothing about the Search budget changes yet. $500 is small enough to read as a test and to reverse inside a month if the return falls.\n\n## What to watch\n\nInstagram ROAS at four weeks. If it drops below 3.0x, the shift comes back."
}`
