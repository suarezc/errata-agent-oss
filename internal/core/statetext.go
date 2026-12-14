package core

import (
	"fmt"
	"strings"

	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

type State struct {
	Owner store.Owner `json:"owner"`

	Tasks []TaskState `json:"tasks"`

	Recent []ClosedTask `json:"recent"`

	Messages []ChannelMessage `json:"messages"`

	Standing []store.StandingDocument `json:"standing"`

	Preferences []store.PreferenceFile `json:"-"`

	OnePager string `json:"onePager,omitempty"`

	Ledger []store.Entry `json:"ledger"`

	Wakes []store.Wake `json:"wakes"`
}

type TaskState struct {
	ID        string `json:"id"`
	Goal      string `json:"goal"`
	Status    string `json:"status"`
	CreatedAt string `json:"createdAt"`

	After string `json:"after,omitempty"`

	Steps []StepState `json:"steps"`
}

type StepState struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Title  string `json:"title"`
	Status string `json:"status"`

	Summary string `json:"summary,omitempty"`

	Moment string `json:"moment,omitempty"`

	Progress *prompts.Progress `json:"progress,omitempty"`
}

type ClosedTask struct {
	ID       string `json:"id"`
	Goal     string `json:"goal"`
	ClosedAt string `json:"closedAt"`
	Answer   string `json:"answer"`

	Acts int `json:"acts"`
}

func (s State) Task(id string) (TaskState, bool) {
	if id == "" {
		return TaskState{}, false
	}
	for _, task := range s.Tasks {
		if task.ID == id {
			return task, true
		}
	}
	return TaskState{}, false
}

func (s State) Closed(id string) (ClosedTask, bool) {
	if id == "" {
		return ClosedTask{}, false
	}
	for _, task := range s.Recent {
		if task.ID == id {
			return task, true
		}
	}
	return ClosedTask{}, false
}

func LoopState(state State) string {
	var b strings.Builder
	prompts.WriteHead(&b, headOf(state))
	return strings.TrimSpace(b.String())
}

func headOf(state State) prompts.Page {
	return prompts.Page{Owner: state.Owner, Preferences: state.Preferences,
		OnePager: state.OnePager}
}

const HandleChars = 80

func WorkerKnown(state State) string {
	var b strings.Builder
	writeStanding(&b, state)
	prompts.WriteHead(&b, headOf(state))
	return strings.TrimSpace(b.String())
}

func writeStanding(b *strings.Builder, state State) {
	if len(state.Standing) == 0 {
		return
	}
	b.WriteString("\n<standing>\n")
	for _, document := range state.Standing {
		prompts.StandingEntry(b, document)
	}
	b.WriteString("</standing>\n")
}

// LedgerBlock renders the open entries with the wakes and workers set for
// each, then the standing wakes that no open entry names. Wakes and workers are
// plain lines so they never read as a fired <wake> or a reporting <worker>.
func LedgerBlock(rows []schema.LedgerRow, loose []schema.WakeRow) string {
	var b strings.Builder
	b.WriteString("<" + prompts.LoopStateBlock + ">\n")
	for _, row := range rows {
		writeLedgerRow(&b, row)
	}
	for _, wake := range loose {
		writeWakeLine(&b, wake)
	}
	b.WriteString("</" + prompts.LoopStateBlock + ">\n")
	return b.String()
}

func writeLedgerRow(b *strings.Builder, row schema.LedgerRow) {
	fmt.Fprintf(b, "<item id=%q status=%q holder=%q", row.Entry, row.Status, row.Holder)
	if row.Task != "" {
		fmt.Fprintf(b, " task=%q", row.Task)
	}
	b.WriteString(">" + row.Title)
	if len(row.Wakes) == 0 && len(row.Workers) == 0 {
		b.WriteString("</item>\n")
		return
	}
	b.WriteString("\n")
	for _, wake := range row.Wakes {
		writeWakeLine(b, wake)
	}
	for _, worker := range row.Workers {
		fmt.Fprintf(b, "worker %s, %s: %s\n", worker.Worker, workerState(worker), worker.Title)
	}
	b.WriteString("</item>\n")
}

func writeWakeLine(b *strings.Builder, wake schema.WakeRow) {
	fmt.Fprintf(b, "wake %s, next %s", wake.Wake, wake.At)
	if wake.Every != "" {
		fmt.Fprintf(b, ", every %s", wake.Every)
	}
	if wake.Watch != "" {
		b.WriteString(", a watch")
	}
	fmt.Fprintf(b, ": %s\n", wake.Prompt)
}

func workerState(worker schema.WorkerRow) string {
	if worker.ParkedAt != "" {
		return "parked"
	}
	return "running"
}
