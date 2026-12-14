package prompts

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	LoopMessageBlock = "message"

	LoopMomentBlock = "moment"

	LoopStateBlock = "state"

	LoopAnswerBlock = "answer"

	LoopClockBlock = "now"
)

func stamped(block, timezone string, at time.Time) string {
	if at.IsZero() {
		return "<" + block + ">"
	}
	return fmt.Sprintf("<%s at=%q>", block, InZone(at, timezone).Format(MomentFormat))
}

func LoopMessage(text, taskID, channel, timezone string, at time.Time) string {
	var b strings.Builder
	opening := stamped(LoopMessageBlock, timezone, at)
	if channel = strings.TrimSpace(channel); channel != "" {
		opening = strings.TrimSuffix(opening, ">") + fmt.Sprintf(" channel=%q>", channel)
	}
	b.WriteString(opening + "\n")
	b.WriteString(strings.TrimSpace(text))
	b.WriteString("\n</" + LoopMessageBlock + ">\n")
	if strings.TrimSpace(taskID) != "" {
		fmt.Fprintf(&b, "<under task=%q/>\n", taskID)
	}
	return b.String()
}

func LoopAsk(goal, timezone string, at time.Time) string {
	return fmt.Sprintf("%s\n%s\n</%s>\n", stamped(LoopMessageBlock, timezone, at),
		strings.TrimSpace(goal), LoopMessageBlock)
}

func LoopMoment(at, title, brief string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<%s at=%q>\n", LoopMomentBlock, at)
	fmt.Fprintf(&b, "%s\n", oneLine(title))
	if body := strings.TrimSpace(brief); body != "" {
		fmt.Fprintf(&b, "%s\n", body)
	}
	fmt.Fprintf(&b, "</%s>\n", LoopMomentBlock)
	return b.String()
}

const LoopWakeBlock = "wake"

func LoopWake(id, kind, at, every, late, trigger, prompt string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<%s id=%q kind=%q at=%q", LoopWakeBlock, id, kind, at)
	if every = strings.TrimSpace(every); every != "" {
		fmt.Fprintf(&b, " every=%q", every)
	}
	if late = strings.TrimSpace(late); late != "" {
		fmt.Fprintf(&b, " late=%q", late)
	}
	b.WriteString(">\n")
	fmt.Fprintf(&b, "<prompt>\n%s\n</prompt>\n", strings.TrimSpace(prompt))
	if trigger = strings.TrimSpace(trigger); trigger != "" {
		fmt.Fprintf(&b, "<trigger>\n%s\n</trigger>\n", trigger)
	}
	fmt.Fprintf(&b, "</%s>\n", LoopWakeBlock)
	return b.String()
}

func LoopAnswer(output, timezone string, at time.Time) string {
	return fmt.Sprintf("%s\n%s\n</%s>", stamped(LoopAnswerBlock, timezone, at),
		strings.Trim(output, "\n"), LoopAnswerBlock)
}

const LoopHappenedBlock = "happened"

func LoopHappened(text string) string {
	return fmt.Sprintf("<%s>\n%s\n</%s>\n", LoopHappenedBlock,
		strings.TrimSpace(text), LoopHappenedBlock)
}

const WorkerBriefBlock = "brief"

func WorkerBrief(taskID, goal, title, brief string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<%s>\n", WorkerBriefBlock)
	if line := oneLine(title); line != "" {
		fmt.Fprintf(&b, "%s\n", line)
	}
	if body := strings.TrimSpace(brief); body != "" {
		fmt.Fprintf(&b, "%s\n", body)
	}
	if want := strings.TrimSpace(goal); want != "" {
		fmt.Fprintf(&b, "<for>%s</for>\n", want)
	}
	if id := strings.TrimSpace(taskID); id != "" {
		fmt.Fprintf(&b, "This task's id: %s\n", id)
	}
	fmt.Fprintf(&b, "</%s>\n", WorkerBriefBlock)
	return b.String()
}

const WorkerMemoryBlock = "memory"

func WorkerMemory(files []MemoryFile) string {
	if len(files) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "<%s>\n", WorkerMemoryBlock)
	b.WriteString("Of the memory files, these best match this task's goal and this step's title " +
		"and brief, best first. They were read when you started, each with the time it was " +
		"last written. They may not bear on the task.\n")
	for _, file := range files {
		fmt.Fprintf(&b, "<file id=%q title=%q updated=%q>\n%s\n</file>\n", file.ID,
			oneLine(file.Title), strings.TrimSpace(file.Updated), strings.TrimSpace(file.Text))
	}
	fmt.Fprintf(&b, "</%s>\n", WorkerMemoryBlock)
	return b.String()
}

const WorkerSaidBlock = "worker"

func WorkerSaid(stepID string, acts int, text string) string {
	return fmt.Sprintf("<%s id=%q acts=%q>\n%s\n</%s>\n", WorkerSaidBlock, stepID,
		strconv.Itoa(acts), strings.TrimSpace(text), WorkerSaidBlock)
}

const WorkerParkedBlock = "parked"

func WorkerParked(stepID string, acts int, text string) string {
	return fmt.Sprintf("<%s id=%q %s acts=%q>\n%s\n</%s>\n", WorkerSaidBlock, stepID,
		WorkerParkedBlock, strconv.Itoa(acts), strings.TrimSpace(text), WorkerSaidBlock)
}

func WorkerAsked(stepID, question string) string {
	return fmt.Sprintf("<%s id=%q waiting=\"yes\">\n%s\n</%s>\n", WorkerSaidBlock, stepID,
		strings.TrimSpace(question), WorkerSaidBlock)
}

const LoopSteeredBlock = "steer"

func LoopSteered(text string) string {
	return fmt.Sprintf("<%s>\n%s\n</%s>\n", LoopSteeredBlock,
		strings.TrimSpace(text), LoopSteeredBlock)
}
