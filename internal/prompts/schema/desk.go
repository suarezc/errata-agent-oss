package schema

const (
	DeskBash = "bash"
	DeskDone = "done"
)

var DeskBashTool = Def{
	Name: DeskBash,
	Text: "Run one command in /desk. The command is handed to bash whole and starts " +
		"in /desk/memory, so pipes, redirections, loops and heredocs all work. Each " +
		"call is a new shell: a variable set in one call is gone by the next, and a " +
		"file written in one call is still there. /desk/memory is a git clone of the " +
		"memory tree, and what you change there is what this pass writes. /desk/record.md " +
		"is the record of the occasion. Read files with the shell rather than whole: `wc -w` " +
		"and `head` say what a file is, `grep -n` says which lines a thing is on, and " +
		"`sed -n '120,180p'` reads those lines. git, sed, awk, grep and the other " +
		"standard tools are there. The machine has no network. Output past 64 KB is " +
		"cut. A command that runs past its timeout is stopped and comes back with exit " +
		"code 124.",
	Args:   BashArgs{},
	Result: DeskBashResult{},
	Seats:  Writer,
}

type DeskBashResult struct {
	Exit     int    `json:"exit,omitempty" desc:"The exit code. Missing means 0. 124 means the command hit its timeout."`
	Stdout   string `json:"stdout,omitempty" desc:"What the command wrote to stdout."`
	Stderr   string `json:"stderr,omitempty" desc:"What the command wrote to stderr."`
	TimedOut bool   `json:"timed_out,omitempty" desc:"True when the command hit its timeout and was stopped."`
	Cut      bool   `json:"cut,omitempty" desc:"True when the output was cut at 64 KB."`
}

type DeskDoneArgs struct{}

var DeskDoneTool = Def{
	Name: DeskDone,
	Text: "End the pass. Every file changed in /desk/memory, committed or not, is " +
		"written to the memory tree. The answer lists what was written and any file " +
		"that could not be. This is the last call of the pass.",
	Args:  DeskDoneArgs{},
	Seats: Writer,
}
