package prompts

import (
	"fmt"
	"strings"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
)

const VerdictTool = "verdict"

type VerdictArgs struct {
	Trigger string   `json:"trigger" enum:"true|false|unreadable" desc:"true: what you read shows the trigger holds now. false: what you read shows it does not. unreadable: you could not read what the trigger is about."`
	Stop    bool     `json:"stop" desc:"true where what you read shows the stop condition holds now. false where it does not, where you could not read it, or where there is no stop condition."`
	Why     string   `json:"why" desc:"One line: what you read and what it showed, or what could not be read."`
	Read    []string `json:"read" desc:"The addresses and record ids you read."`
}

func VerdictDef() model.ToolDef {
	return model.ToolDef{Name: VerdictTool,
		Description: "Give the verdict on this watch's conditions. Call it once, after your reads.",
		Parameters:  schema.Shape(VerdictArgs{})}
}

func VerdictSystem() string {
	return "The agent you work for set a watch. A watch is a check made at set " +
		"moments. Its trigger is the condition under which the agent acts. Its stop " +
		"condition, where it has one, is the condition under which the checks end. " +
		"This is one of those moments. `<last>`, where it is given, is what was " +
		"written the last time the trigger held.\n\n" +
		"Read what the conditions are about as it stands now, with the tools you hold. " +
		"Then call `verdict` once. A condition holds only where what you read shows " +
		"that it holds. Where you could not read what the trigger is about, the trigger " +
		"is unreadable, and `why` says what could not be read.\n\n" +
		"Nothing you do here reaches the owner or changes anything."
}

const WatchBlock = "watch"

// VerdictAsk is the verdict step's one item: the watch's conditions, the
// moment of the fire, and what its last watcher wrote.
func VerdictAsk(id, at, watched, trigger, stop, lastID, lastTitle, lastBody string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "<%s id=%q at=%q>\n", WatchBlock, id, at)
	fmt.Fprintf(&b, "<watched>\n%s\n</watched>\n", strings.TrimSpace(watched))
	fmt.Fprintf(&b, "<trigger>\n%s\n</trigger>\n", strings.TrimSpace(trigger))
	if stop = strings.TrimSpace(stop); stop != "" {
		fmt.Fprintf(&b, "<stop>\n%s\n</stop>\n", stop)
	}
	if lastID != "" {
		fmt.Fprintf(&b, "<last id=%q title=%q>\n%s\n</last>\n", lastID, oneLine(lastTitle),
			clip(strings.TrimSpace(lastBody), LastDeliverableChars))
	}
	fmt.Fprintf(&b, "</%s>\n", WatchBlock)
	return b.String()
}

const LastDeliverableChars = 4000

// Earlier is one artifact an earlier watcher on the same watch wrote.
type Earlier struct {
	ID, Title, At string
}

// WatcherBrief is the brief of the worker a true verdict starts.
func WatcherBrief(id, fired, watched, trigger, why, deliverable, stop string,
	earlier []Earlier) string {

	var b strings.Builder
	b.WriteString("The agent you work for set a watch. A watch is a check made at set " +
		"moments. At the moment below, a check found that the watch's trigger holds, and " +
		"you were started to do the work that follows from it.\n")
	fmt.Fprintf(&b, "<%s id=%q fired=%q>\n", WatchBlock, id, fired)
	fmt.Fprintf(&b, "<watched>\n%s\n</watched>\n", strings.TrimSpace(watched))
	fmt.Fprintf(&b, "<trigger>\n%s\n</trigger>\n", strings.TrimSpace(trigger))
	fmt.Fprintf(&b, "<found>\n%s\n</found>\n", strings.TrimSpace(why))
	if deliverable = strings.TrimSpace(deliverable); deliverable != "" {
		fmt.Fprintf(&b, "<deliverable>\n%s\n</deliverable>\n", deliverable)
	}
	if stop = strings.TrimSpace(stop); stop != "" {
		fmt.Fprintf(&b, "<stop>\n%s\n</stop>\n", stop)
	}
	fmt.Fprintf(&b, "</%s>\n", WatchBlock)
	if len(earlier) == 0 {
		b.WriteString("No worker on this watch has written anything before.\n")
	} else {
		b.WriteString("Earlier workers on this watch wrote these, newest first. `read` " +
			"opens one by its id.\n<earlier>\n")
		for _, one := range earlier {
			fmt.Fprintf(&b, "<artifact id=%q title=%q at=%q/>\n", one.ID, oneLine(one.Title),
				one.At)
		}
		b.WriteString("</earlier>\n")
	}
	b.WriteString("What you write, your report included, is listed for the next worker " +
		"on this watch. Your report goes to the agent that set the watch, and that agent " +
		"decides whether the owner hears it.\n")
	return b.String()
}

// WatchSaid is a watcher's report on the loop's window, marked with its watch,
// and the prompt the watch was set with.
func WatchSaid(stepID string, acts int, parked bool, wakeID, text, prompt string) string {
	mark := ""
	if parked {
		mark = " " + WorkerParkedBlock
	}
	return fmt.Sprintf("<%s id=%q%s acts=\"%d\" %s=%q>\n%s\n</%s>\n<prompt %s=%q>\n%s\n</prompt>\n",
		WorkerSaidBlock, stepID, mark, acts, WatchBlock, wakeID, strings.TrimSpace(text),
		WorkerSaidBlock, WatchBlock, wakeID, strings.TrimSpace(prompt))
}

// WatchFire is what a watch's items on the loop's window open with.
type WatchFire struct {
	ID, Kind, At, Every, Prompt string
}

func (f WatchFire) open(b *strings.Builder, mark string) {
	fmt.Fprintf(b, "<%s id=%q kind=%q at=%q", LoopWakeBlock, f.ID, f.Kind, f.At)
	if every := strings.TrimSpace(f.Every); every != "" {
		fmt.Fprintf(b, " every=%q", every)
	}
	fmt.Fprintf(b, " %s=\"yes\">\n", mark)
	fmt.Fprintf(b, "<prompt>\n%s\n</prompt>\n", strings.TrimSpace(f.Prompt))
}

func LoopWatchStopped(fire WatchFire, stop, why string) string {
	var b strings.Builder
	fire.open(&b, "stopped")
	fmt.Fprintf(&b, "<stop>\n%s\n</stop>\n", strings.TrimSpace(stop))
	fmt.Fprintf(&b, "<why>\n%s\n</why>\n", strings.TrimSpace(why))
	b.WriteString("The stop condition held at this fire, and the watch is off the clock.\n")
	fmt.Fprintf(&b, "</%s>\n", LoopWakeBlock)
	return b.String()
}

// LoopWatchUnreadable says a fire's trigger could not be settled. next is the
// watch's next fire, or empty where this was its one fire.
func LoopWatchUnreadable(fire WatchFire, trigger, why, next string) string {
	var b strings.Builder
	fire.open(&b, "unreadable")
	fmt.Fprintf(&b, "<trigger>\n%s\n</trigger>\n", strings.TrimSpace(trigger))
	fmt.Fprintf(&b, "<why>\n%s\n</why>\n", strings.TrimSpace(why))
	b.WriteString("The trigger could not be settled at this fire.")
	if next != "" {
		fmt.Fprintf(&b, " The watch stays on the clock, and it fires next at %s.\n", next)
	} else {
		b.WriteString(" This was the watch's one fire.\n")
	}
	fmt.Fprintf(&b, "</%s>\n", LoopWakeBlock)
	return b.String()
}
