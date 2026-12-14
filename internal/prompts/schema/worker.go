package schema

import (
	"encoding/json"
	"strings"
)

const (
	SpawnTool = "spawn"

	DismissTool = "dismiss"

	WorkerList = "worker_list"
)

type SpawnArgs struct {
	Title string `json:"title" desc:"What this worker is doing, in a few words."`
	Brief string `json:"brief" desc:"Everything the worker needs and nothing it does not: what to do, where, and what counts as done. It cannot see this conversation."`
	Entry string `json:"entry" null:"" desc:"The open entry this work is for, by its id. The worker is listed under that entry. Null where nothing is owed after the work."`
}

var Spawn = Def{
	Name: SpawnTool,
	Text: "Put a piece of work to a worker of your own, and carry on. The worker " +
		"has its own browser and works on its own. It reads nothing of this " +
		"conversation, so the brief must hold everything it needs. Where a worker of " +
		"yours is already on this piece of work, use `steer` and do not spawn a " +
		"second. This call answers as soon as the worker starts. It does not answer " +
		"with the work, and nothing you call brings that report sooner. What the " +
		"worker says and what it asks reach you later, as items on your own window, in " +
		"the words it wrote. What the owner hears is your words and never the " +
		"worker's, so relay anything they will act on exactly as it was written. A " +
		"worker cannot reach the owner at all. Four workers run at once, and a fifth " +
		"spawn is refused rather than queued.",
	Args:   SpawnArgs{},
	Result: SpawnResult{},
	Seats:  Agent,
	Flags:  OwnWriting,
}

type DismissArgs struct {
	Worker string `json:"worker" desc:"The worker to stop, by its id."`
}

var Dismiss = Def{
	Name: DismissTool,
	Text: "Stop a worker. Running or parked, it stops where it is. Everything it " +
		"did stays in the record — its report so far, its files and its screenshots " +
		"— and its browser is given up. It cannot be undone: a `steer` under this id " +
		"reaches nothing, and more work is a new `spawn`.",
	Args:   DismissArgs{},
	Result: DismissResult{},
	Seats:  Agent,
	Flags:  OwnWriting,
}

type WorkerListArgs struct{}

var WorkerListTool = Def{
	Name: WorkerList,
	Text: "List the workers of yours that are running or parked. Each line is the " +
		"worker's id, what it is doing, where it stands, the task it is under, and " +
		"the entry its work is for where it has one. " +
		"A parked worker has stopped and still holds its page; its line says when it " +
		"parked and when it is retired. What each one says and what it asks reach you " +
		"later as items on your own window, in the words it wrote. A `steer` under the " +
		"id on a line reaches that worker, running or parked, and a `dismiss` under it " +
		"stops it for good. A spawn is refused while the most that may run at once are " +
		"running, and parked workers do not count toward that. It costs nothing and it " +
		"changes nothing.",
	Args:   WorkerListArgs{},
	Result: WorkerListResult{},
	Seats:  Agent,
	Flags:  Reads | OwnWriting,
}

func SpawnCall(args json.RawMessage) SpawnArgs {
	var in SpawnArgs
	_ = json.Unmarshal(args, &in)
	return SpawnArgs{Title: strings.TrimSpace(in.Title), Brief: strings.TrimSpace(in.Brief),
		Entry: strings.TrimSpace(in.Entry)}
}

func DismissCall(args json.RawMessage) string {
	var in DismissArgs
	_ = json.Unmarshal(args, &in)
	return strings.TrimSpace(in.Worker)
}

type SpawnResult struct {
	Status string `json:"status" enum:"ok|refused|error" desc:"ok: the worker is running. refused: this server cannot spawn workers, the call gave no brief, or the entry it named is not open. error: the worker did not start."`
	Reason string `json:"reason,omitempty" enum:"not_on_this_server|nothing_given|entry_not_open" desc:"The cause of the refusal."`
	Worker string `json:"worker,omitempty" desc:"The id of the running worker. Its reports and questions arrive later as items on your window."`
	Detail string `json:"detail,omitempty" desc:"The exact error text from the failed start."`
}

type DismissResult struct {
	Status string `json:"status" enum:"ok|refused|error" desc:"ok: the worker is stopped. refused: no worker of yours is running or parked under that id. error: the record did not take the stop."`
	Reason string `json:"reason,omitempty" enum:"no_such_worker|store_error" desc:"The cause."`
	Worker string `json:"worker,omitempty" desc:"The id of the worker."`
	Detail string `json:"detail,omitempty" desc:"The exact error text."`
}

type WorkerRow struct {
	Worker   string `json:"worker" desc:"The id of the worker. Hand it something with steer, under this id."`
	Title    string `json:"title" desc:"What it is doing, on one line and clipped."`
	Status   string `json:"status" desc:"Where its step stands: claimed is running, parked has stopped and holds its page."`
	Task     string `json:"task,omitempty" desc:"The task it is under. Read that task with read, under this id."`
	Entry    string `json:"entry,omitempty" desc:"The entry its work is for. Absent where it was spawned for none."`
	ParkedAt string `json:"parkedAt,omitempty" desc:"When it parked, in the owner's time. Only on a parked worker."`
	Retires  string `json:"retires,omitempty" desc:"When the park is retired if nothing reaches it first, in the owner's time. Only on a parked worker."`
	Browser  string `json:"browser,omitempty" enum:"writable|read_copy" desc:"The browser it holds. writable: the browser on the stored profile, which keeps the sign-ins and cookies made in it. read_copy: a browser on a copy of that profile, which does not keep them."`
	// BrowserWait and the fields after it are set only while the worker waits
	// for a browser or is parked because none came free.
	BrowserWait string          `json:"browserWait,omitempty" enum:"waiting|none" desc:"waiting: its browser_open is waiting for a browser to come free. none: it is parked because no browser came free, and a steer to it runs its browser_open again."`
	WaitSince   string          `json:"waitSince,omitempty" desc:"When the wait started, or when it parked without a browser, in the owner's time."`
	HeldBy      []BrowserHolder `json:"heldBy,omitempty" desc:"The workers that held the browsers when it waited."`
	Misses      int             `json:"misses,omitempty" desc:"How many times its browser_open has found no browser free."`
}

type BrowserHolder struct {
	Worker  string `json:"worker" desc:"The id of the worker holding the browser."`
	Browser string `json:"browser" enum:"writable|read_copy" desc:"Which browser it holds."`
	Since   string `json:"since" desc:"When it opened that browser, in the owner's time."`
}

type WorkerListResult struct {
	Status  string      `json:"status" enum:"ok|error" desc:"ok: every running or parked worker is in workers. error: the record did not answer."`
	Reason  string      `json:"reason,omitempty" enum:"store_error" desc:"The cause of the failure."`
	Running int         `json:"running,omitempty" desc:"How many workers are running."`
	Parked  int         `json:"parked,omitempty" desc:"How many workers are parked."`
	Workers []WorkerRow `json:"workers,omitempty" desc:"The workers, the one that started first before the rest."`
	Detail  string      `json:"detail,omitempty" desc:"The exact error text."`
}
