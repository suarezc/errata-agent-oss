package schema

const Bash = "bash"

type BashArgs struct {
	Command        string `json:"command" desc:"The script to run. It is handed to bash whole, so pipes, redirections, loops and heredocs all work."`
	TimeoutSeconds int    `json:"timeout_seconds" null:"" desc:"How long the command may run, in seconds. Null is two minutes, and ten minutes is the most."`
}

var BashTool = Def{
	Name: Bash,
	Text: "Run one command on your own box. The box is a Linux machine that " +
		"belongs to you and to nothing else: the owner's seat has one, and each worker " +
		"has its own. The command is handed " +
		"to bash whole and runs in /work, so pipes, redirections, loops and heredocs " +
		"all work. Each call is a new shell: a variable set in one call is gone by the " +
		"next, and a file written in one call is still there. /work lasts as long as " +
		"the box does. A worker's box is destroyed when the worker ends, and a worker " +
		"that is parked keeps its box. A box can be replaced between calls, and then " +
		"/work is empty again. Only the box's own files are lost then: the record and everything else " +
		"this agent keeps live on the server and outlive every box. Put what is worth " +
		"keeping on the record before the call ends. /memory holds a read-only copy " +
		"of this agent's memory: one Markdown file for each standing document and each " +
		"preference file, and README.md, which says where each kind of file is. The copy " +
		"has the files and not their git history. Before a command runs, /memory is " +
		"brought up to date when the memory on the server has changed. " +
		"Only the server writes memory, and it writes it from the record. " +
		"Read files with the shell " +
		"rather than whole: `wc -l` and `head` say what a file is, `grep -n` says " +
		"which lines a thing is on, and `sed -n '120,180p'` reads those lines. The " +
		"answer comes back cut where the output was past the box's own limit: run the " +
		"command again over less, or write the whole of it to a file in /work and read " +
		"that in slices. A command that runs past its timeout is stopped and comes back " +
		"with exit code 124. The `errata` command on the box is the way back to this agent's " +
		"server; run `errata --help` there to read what it carries. `errata files` puts " +
		"files on the record in /work, stores files from the box on the record, prints " +
		"HTML to PDF, and reads a file. In the owner's seat it also sends a file to " +
		"the owner. Nothing secret is " +
		"on the box. There is no vault, no password and no sign-in there, and a " +
		"command that would need one is work for another tool. This changes things, so " +
		"it runs on its own and not beside other calls.",
	Args:   BashArgs{},
	Result: BashResult{},
	Seats:  Agent | Worker,
}

type BashResult struct {
	Status   string `json:"status" enum:"ok|refused|error" desc:"ok: the command ran; exit gives its code. refused: the call gave no command, or this server has no box. error: the tool could not reach the box."`
	Reason   string `json:"reason,omitempty" enum:"nothing_given|not_on_this_server|box_unreachable" desc:"The cause of the refusal or the failure."`
	Exit     int    `json:"exit,omitempty" desc:"The exit code. Missing means 0. 124 means the command hit its timeout."`
	Stdout   string `json:"stdout,omitempty" desc:"What the command wrote to stdout."`
	Stderr   string `json:"stderr,omitempty" desc:"What the command wrote to stderr."`
	TimedOut bool   `json:"timed_out,omitempty" desc:"True when the command hit its timeout and was stopped."`
	Cut      bool   `json:"cut,omitempty" desc:"True when the box cut the output at its limit. Then stdout and stderr hold the start of the output."`
	Detail   string `json:"detail,omitempty" desc:"The exact error text from the box."`
}
