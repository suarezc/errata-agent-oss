# Architecture

This document describes how errata-agent works, for someone who wants to read
or change the code. It describes the tree as it is. Paths are relative to the
repository root. The README covers how to run the server.

## The shape in one page

errata-agent is one Go process. The owner sends it a message. A model, called
the main agent in this document, reads the message with the conversation so
far and answers by calling tools. One of its tools starts a worker: a second
model conversation with its own tools, including a browser. Workers report to
the main agent. Only the main agent can send a message to the owner.

Everything the process does is written down as it happens:

- an append-only `events` table in the database,
- a turn log with one line per model call, tool call and item added to a
  conversation,
- artifacts: pages read, screenshots, files, answers.

A second kind of model run, the writer, reads each finished day and week of
that record and writes the agent's memory as Markdown files in a git
repository. The main agent reads one page of that memory at the start of each
run and can search the rest.

```mermaid
flowchart LR
  owner([Owner]) -- message --> channel[Channel<br/>HTTP, WhatsApp, iMessage]
  channel --> main[Main agent]
  main -- tell --> channel
  main -- spawn, steer --> worker[Workers, up to 4]
  worker -- report, ask --> main
  worker --> browser[Browser]
  main --> record[(Record<br/>events, turn logs, artifacts)]
  worker --> record
  record --> writer[Writer<br/>after each day and week]
  writer --> memory[(Memory tree<br/>git, Markdown)]
  memory -- one page each run --> main
  clock[Clock tick, 15 s] -- wakes --> main
  clock -- a watch that came true --> worker
```

## Terms

| Term | Meaning | Where |
|---|---|---|
| Main agent | The model conversation that talks to the owner. One per server. | `internal/core/oneloop.go` |
| Worker | A model conversation started for one piece of work, by the main agent or by a watch that came true. It can open a browser. | `internal/core/worker.go` |
| Writer | Model runs that write memory and the window memo. The owner never talks to it. | `internal/core/desk.go`, `internal/core/memo.go` |
| Seat | Which of these roles a model call is made for: `agent`, `worker`, `writer` or `verdict`. A seat decides the tools and the model settings. | `internal/model/registry.go` |
| Run | One execution of the loop in `internal/runner/conversation.go`: model call, tool calls, repeat. It ends when the model replies with text and no call, when a call fails, or when a tool result stops it to wait for the owner. | |
| Window | The main agent's conversation: a list of items stored in the `windows` table. | `internal/store/window.go` |
| Task | A row in `tasks`. The code also calls it a span. The main agent works inside one task at a time. | `internal/store/tasks.go` |
| Step | A row in `steps`. Each task has one step of kind `loop` for the main agent and one step of kind `worker` per worker. | `internal/store/steps.go` |
| Ledger | The list of things the agent owes the owner, written with the `owe` and `settle` tools. | `ledger` table |
| Wake | A stored time, with a prompt, at which the main agent runs again. | `wakes` table, `internal/core/wake.go` |
| Record | The events, turn logs and artifacts together. | |

## Process layout

`errata-agent serve` (`cmd/errata-agent/main.go`) builds one context
(`internal/server/server.go`, `NewContext`) in this order:

1. Open the store: SQLite at `<data>/errata-agent.db`.
2. Build the model registry and check the configured model name.
3. Pick the browser provider from `ERRATA_AGENT_BROWSER`.
4. Build the core (`core.New`) and register the channels. A channel without
   credentials is registered and skipped when a message is sent.
5. Build the box pool, when Proxmox credentials are set.
6. Start the embedding sidecar, when a model file and `llama-server` exist.
7. `Core.Strand`: settle whatever a previous process left unfinished (see
   [Restart](#restart)).

It then listens for HTTP and starts three background loops:

| Loop | Interval | What it does |
|---|---|---|
| `Core.TickEvery` | 15 s | Fires wakes and watches, starts scheduled tasks, retires old parks, runs the writer when a day has ended |
| `Core.ReapKeptBrowsers` | 1 min | Closes browsers kept past their time |
| `Boxes.ReconcileEvery` | 15 s | Keeps the box pool at its target size; only when boxes are on |

On SIGINT or SIGTERM the server gives open HTTP requests up to 30 seconds,
cancels running workers and watch verdicts, waits for the goroutines to end,
closes browsers and closes the store.

There is no queue service and no scheduler outside these loops. The only
other processes are children the server starts: the browser, the browser
driver and the embedding sidecar. Model calls and tool calls run in
goroutines started by an incoming message or by the tick.

## From a message to a reply

This is the path of one owner message. The functions are in
`internal/core/oneloop.go` unless another file is named.

1. A channel handler checks the sender (see [Channels](#channels)) and calls
   `Core.InboundFrom`.
2. `enqueue` keeps any files the owner sent as artifacts, writes a
   `channel.inbound` event and a `messages` row, and appends the message to
   the window's pending list as a `<message at="…">` block.
3. If a run is already going, the code writes `loop.queued` and returns. The
   running run reads pending items before its next model call, so the message
   is read mid-run.
4. Otherwise `runs` takes the window lock and starts a run.
5. Before the first model call the run appends the pending items, rebuilds
   the system prompt (see [Context](#what-the-model-is-given)), sets the tool
   list for the seat, and checks whether the window must be squashed.
6. `runner.Caller` calls the model, appends a line to the turn log, and
   writes `request.completed` or `request.failed`.
7. If the reply holds tool calls, the run executes them and appends each call
   and its result to the window. Calls to read-only tools that sit next to
   each other in the reply run at the same time. Other calls run one at a
   time, in order.
8. The first tool call of a run opens a task, or joins the open task the
   conversation was already in.
9. What the agent says to the owner goes through the `tell` tool
   (`internal/runner/tell.go`). `tell` scrubs secrets from the text, stores
   the text as an `answer` artifact, and hands it to `notify.Fan`, which
   splits it into parts of at most 1,600 bytes and sends each part. Each
   part sent is one `channel.outbound` event. The code itself sends four
   other things: a one-time link the agent asked for (a vault page or a
   sign-in), a notice that a run failed, a notice that a task was
   cancelled, and a notice that a task reached a spending limit.
10. The run ends when the model replies with text and no tool call. That
    text is not sent. It is stored as a `digest` artifact with the event
    `loop.said`.
11. If messages arrived while the run was ending, the same goroutine runs
    again, up to 8 runs in a row.

When a model call fails, the provider code has already retried it (pauses of
1, 4 and 10 seconds). The loop does not retry. The main agent's run stops and
the owner is told "I could not get that far" with the error.

### What bounds a run

A run ends when the model stops calling tools, when a model call fails, or
when the owner cancels the task (`POST /tasks/{id}/cancel`), which stops
every step of the task and closes its browsers. These limits also apply:

| Limit | Value | Where |
|---|---|---|
| Workers running at once | 4 | `internal/core/worker.go` |
| Runs in a row on one lock hold | 8 | `internal/core/oneloop.go` |
| Window size before a squash | 100,000 tokens (`ERRATA_AGENT_WINDOW_TOKENS`) | `internal/runner/compact.go` |
| One model call, retries included | 15 minutes (`ERRATA_AGENT_CALL_DEADLINE`); the OpenAI-compatible provider sets none | `internal/model` |
| Writer desk turns | 120 | `internal/core/desk.go` |
| Model calls for one watch verdict | 8 | `internal/core/verdict.go` |
| Tokens one task may use | unset (`ERRATA_AGENT_TASK_TOKENS`) | `internal/core/limit.go` |
| Model calls one task may make | unset (`ERRATA_AGENT_TASK_MODEL_CALLS`) | `internal/core/limit.go` |

The two task limits count every step of the task, the main agent's and its
workers'. They are checked before each model call. A task that has reached
one is stopped: the event `task.over_limit` is written, whatever the task
still has running is cancelled, and the owner is told. With both unset a task
has no total limit.

## Seats

| Role | Seat | System prompt | Tools |
|---|---|---|---|
| Main agent | `agent` | `prompts/agent.md` plus the head block | Reading, search, `tell`, `spawn`, ledger, wakes, mail and calendar; no browser tools |
| Worker | `worker` | `prompts/agent.md` | Reading, search, browser tools, vault fill, `ask`; no `tell` |
| Watcher | `worker` | `prompts/agent.md`, with a watch brief | As a worker |
| Writer desk | `writer` | `prompts/writer-desk.md` | `bash` in a sandbox, `done` |
| Memo writer | `writer` | `prompts/memo.md` | `compose` |
| Watch verdict | `verdict` | A short prompt in `internal/prompts/watch.go` | `read`, `search_record`, `sql`, `web`, `open`, `verdict` |
| Shadow writer | `writer` | `prompts/shadow-desk.md` | `bash` in a sandbox, `done`; off unless `ERRATA_AGENT_SHADOW_MEMORY=1` |

The main agent and the workers read the same prompt file. A heading in
`agent.md` marks where the worker's part begins.

All seats use one provider. The verdict seat has its own model setting
(`ERRATA_AGENT_VERDICT_MODEL`); the writer has its own effort setting.

## Workers

The main agent starts a worker with `spawn(title, brief, entry)`. The brief
is free text the main agent writes. `Core.Spawn` refuses when four workers
are already running. Otherwise it adds a step of kind `worker`, writes
`worker.spawned`, starts a goroutine and returns the worker's id.

A worker's first items are:

1. the brief, with the task's goal and id;
2. up to 30 standing documents and the same head block the main agent gets;
3. up to 5 memory files (32,000 characters at most) that best match the goal
   and the brief;
4. notes the agent has kept about any site the brief names.

A worker ends a run by replying with text. The text is stored as a `digest`
artifact and put in the main agent's window as a `<worker id="…">` block, and
the main agent runs. A worker has no tool that reaches the owner.

**Parking.** A worker whose task is still open does not finish. Its step
moves to `parked`, and its window is kept in memory. The main agent can
`steer(worker, text)`: a running worker reads the text before its next model
call, and a parked worker resumes with its old window plus the text. The main
agent ends a worker with `dismiss`. A park older than
`ERRATA_AGENT_PARK_EXPIRY` (24 hours by default) is retired by the tick.

**Asking.** A worker that needs something from the owner calls `ask`. The
call blocks. The main agent receives the question, decides what to send the
owner, and passes the answer back with `steer`.

**Task state.** No code closes a task. `core.Openness` (`internal/core/open.go`)
computes whether a task is open from its steps and from whether its last
answer was delivered. Cancelling is the one stored end state: it stops every
step of the task, closes its browsers and ends its wakes.

### Restart

The record, the ledger, the wakes and the main agent's window are on disk,
so a restart loses no task, promise or timer. A worker's window, the count of
live workers and the table of who holds a browser exist only in memory, so
work a worker had in hand is handed back to the main agent. `Core.Strand`
runs at start and:

1. destroys boxes leased to workers,
2. retires every parked step and tells the main agent,
3. marks every step that was running as failed, and runs each affected task
   so the main agent can decide what to do.

The main agent's own window is stored in the `windows` table and is read back
the first time it is needed after a restart.

## What the model is given

### The main agent

The system prompt is `prompts/agent.md` followed by the head block
(`internal/prompts/build.go`, `WriteHead`). The head block holds the owner's
profile, the index of preference files, and the one-pager: a page of at most
1,400 words that the writer keeps about the owner and the state of things.
It is rebuilt at the start of each run and after each squash.

The items after it are the window: earlier messages, tool calls and their
results, worker reports, and wake prompts, each wrapped in a block such as
`<message>`, `<worker>`, `<wake>` or `<answer at="…">`. The prompt files have
no template variables. All context reaches the model as these blocks.

Nothing is replayed from the event log into the window. What the model
remembers of the conversation is the window. Everything older is reached by
tools: `read`, `search_record`, `search_transcripts` and `sql`.

### The squash

Messages, calls and results leave a window only in a squash
(`internal/runner/compact.go`, `internal/core/memo.go`).

1. Each turn the run measures the window, using the provider's token count
   for the last request plus an estimate of what was added since.
2. Over the budget, the run freezes a prefix of the window. The prefix ends
   where no tool call is separated from its result. A tail of at most 5,000
   tokens is left out of it.
3. A background goroutine asks the memo writer for a memo of at most 2,500
   tokens covering the frozen items. The run keeps going meanwhile.
4. On a later turn the run replaces the frozen prefix with one item holding
   the memo. For the main agent it then rebuilds the system prompt and writes
   a `<state>` block listing the open ledger entries with their wakes and
   workers.

Events `window.freezing`, `window.memo_composed` and `window.squashed` record
each stage. If the memo call fails the squash is abandoned and tried again
later. Workers squash their own windows the same way.

The ledger is why a squash can be lossy. What the agent owes is in the
`ledger` table, not in the conversation, and it is written back into the
window after every squash.

## Tools

The tool table is one Go slice in `internal/prompts/schema/table.go`. Each
entry has a name, the description the model reads, an arguments struct, a
result struct, and the seats that hold it. The JSON schema is built from the
struct by reflection (`shape.go`); the pass-through browser driver tools
carry a hand-written schema instead. Every property is required and optional
ones are nullable, so the same schema works with providers that enforce
strict schemas.

| Group | Tools | Seat |
|---|---|---|
| Read and search | `read`, `open`, `web`, `search_record`, `search_transcripts`, `sql` | Both |
| Talk to the owner | `tell`, `react` | Main agent |
| Workers | `spawn`, `steer`, `dismiss`, `worker_list` | Main agent |
| Ledger | `owe`, `settle`, `ledger_list` | Main agent |
| Time | `wake`, `unwake`, `wake_list` | Main agent |
| Browser | `browser_open`, `look`, `click`, `fill`, `type`, `select`, `check`, `press`, `close_tab`, and seven pass-through driver tools | Worker |
| Vault | `vault_list`, `request_from_owner` (both); `vault_fill`, `credentials_store`, `credentials_delete` (worker) | |
| Files | `write`, `print`, `share_artifact` | Both |
| Google | `calendar_events`, `mail_search`, `mail_read`, `google_connect` (both); `calendar_add`, `mail_send`, `mail_draft` (main agent) | |
| Remote MCP servers | `mcp_connect`, `mcp_tools`, `mcp_call` | Main agent |
| Shell | `bash` | Both, only when boxes are on |
| Other | `ask` (worker); `feedback`, `standing_list`, `make_login_code` (main agent); `revoke_session` (both) | |

A tool is offered only when what it needs exists. `web` appears when
`BRAVE_API_KEY` is set. With no key, the OpenAI Responses and Codex
providers use their own hosted search instead and no `web` tool is listed;
the other providers then have no web search. The mail and calendar tools appear after a Google sign-in. `bash`
appears when boxes are configured. The list is rebuilt before every model
call, so a sign-in during a run adds the tools on the next call.

**Results.** Every result is a JSON object with a `status`: `ok`, `partial`,
`refused`, `not_found`, `cut` or `error`, or a status of the tool's own.
The description of a tool with a structured result ends with a generated
list of the result's fields. A
result says what happened. Code never adds an instruction to a result
because of what a page or a message said.

**The pinned table.** `internal/contract` holds a golden copy of the exact
JSON the model receives for each seat, and four hashes. A test fails when
either moves. Every word of a description is model input, so the test makes
a change to one visible in a diff. Each model-call line in a turn log
carries the hash of the tool list it ran with.

## The browser

`internal/browser` defines `Provider`, `Session` and `Toolbox`. There are
three providers and a fake for tests:

| `ERRATA_AGENT_BROWSER` | Provider |
|---|---|
| unset | None. The fake is loaded, and `browser_open` answers that no browser is configured. |
| `local` | Chromium on a virtual display on this machine, with noVNC so the owner can watch and take over |
| `kernel` | A hosted browser from Kernel; needs `KERNEL_API_KEY` |
| `fake` | A scripted browser with canned pages, for tests |

The page is driven through the Playwright MCP server, which the code starts
with `npx` as a child process and attaches to the browser over CDP.

**Profile.** The agent has one browser profile, so its sign-ins persist. Only
one browser can have the profile open for writing. When it is busy, the
local provider gives a second worker a read copy: a browser on a copy of the
profile, with the same cookies, whose changes are thrown away. At most 3
copies are open (`ERRATA_AGENT_BROWSER_COPIES`). The hosted provider has no
read copies. A worker that gets no browser waits (30 seconds by default,
`ERRATA_AGENT_BROWSER_WAIT_SECONDS`), then parks and reports that none was
free.

**Keeping a browser.** When a worker parks, its browser is kept for up to 30
minutes (`ERRATA_AGENT_BROWSER_KEEP_SECONDS`) so the owner can clear a
CAPTCHA or sign in through the live view, and the resumed worker reattaches
to the same page. A parked worker's browser is given up when live work needs
the profile. A browser that a finished worker leaves is kept warm for 10
minutes for the next one.

**What the model sees of a page.** After each action the code reads an
accessibility snapshot and takes a screenshot of the window and of the whole
page. The screenshots are kept as artifacts. The model gets a compact form
of the snapshot: only what changed when the change is small, otherwise the
tree folded down to the controls, headings, dialogs, landmarks, figures and
the nodes near the element just acted on. The turn log keeps the text the
model was given. The screenshot is shown to the model
only when the snapshot is nearly empty or the model asks. The worker acts on
elements by role and name (`click`, `fill`, …), and the code resolves them on
the page.

The browser path has no CAPTCHA or login-wall detector. The prompt tells a
worker to read what the page says and `ask`. The `open` tool, which reads a
page over plain HTTP, does label a page that blocks it or asks for a
password.

## The record

### Database

`internal/store` owns the schema (`schema.go`). The record is one SQLite
file. All writes go through one connection.

| Table | Holds |
|---|---|
| `events` | The append-only log |
| `tasks`, `steps`, `artifacts` | Work and what it produced |
| `messages`, `observations` | Every message in and out |
| `windows` | The main agent's conversation |
| `ledger`, `wakes` | What is owed, and when to run again |
| `standing_documents`, `owner`, `notes` | Memory rows, the owner's profile, per-site notes |
| `accounts`, `vault_items`, `provider_keys`, `credentials` | Secrets |
| `record_pieces`, `record_vectors`, `pages`, `transcript_lines` | Search indexes |
| `boxes`, `shares`, `settings`, `remote_*` | Boxes, share links, settings, remote MCP sign-ins |

The schema also declares a few tables that no code writes today
(`proposals`, `outbox`, `memories`, `environments`).

Only `events` is append-only. Triggers refuse any update or delete, and a
test fails if store code contains one. One migration is exempt: it drops the
triggers, fills a column on old rows, and puts them back. Every other table is ordinary mutable
state. An event has an autoincrement id, which is its order, the ids of the
task, step and artifact it concerns, a type such as `channel.inbound` or
`tool.called`, a JSON payload and a time.

Ids are a word and a ULID, for example `task-01J…`.

### Turn logs

`internal/turnlog` writes one JSON line per model call, tool call, window
item and squash:
the system prompt, the full input, the raw reply, reasoning, tool input and
output, token usage, timings, the commit, and hashes of the prompt and the
tool list. Files are under the data directory:

- `channel/loop.jsonl`: the main agent
- `channel/librarian.jsonl`: the writer
- `tasks/<task>/steps/<step>.jsonl`: each worker, with its screenshots in
  `tasks/<task>/steps/<step>/`
- `watches/<wake>.jsonl`: watch verdicts

No code deletes a turn log.

Before a line is written, every secret value a worker typed from the vault
is replaced with `(secret, not recorded)` in the prompt, the reply and the
tool input and output. Values shorter than 4 characters and login usernames
are left as they are. The same scrub is applied to artifacts, to messages to
the owner and to the input recorded in `tool.called` events.

### Search

`search_record` merges a word ranking (SQLite FTS5) and a vector ranking
with reciprocal-rank fusion (`internal/store/search.go`). Vectors come from `internal/embed`: a
`llama-server` child process with a local embedding model, or a remote
endpoint. With neither, search uses words only. The `sql` tool runs one
read-only `SELECT` against a fixed list of tables and views, with a
3-second limit and a 10,000-row cap. The vault tables are not on the list.

## Memory

The memory tree is `<data>/memory`, a git repository of Markdown files
(`internal/store/tree.go`):

```
README.md
one-pager.md
entities/people/  entities/orgs/  entities/projects/
workstreams/
knowledge/facts/  knowledge/preferences/
timeline/daily/   timeline/weekly/
```

Each file except the preference files and the generated `README.md` is also
a row in `standing_documents`. Git is the history.

**Who writes it.** The main agent has no tool that writes memory. After a
day ends, the tick starts the writer desk (`internal/core/consolidate.go`,
`internal/core/desk.go`). The desk is a directory holding a clone of the
tree, the agent's per-site notes, the owner's profile, and `record.md`: the
day's record rendered as text with the plumbing events left out. The writer works there with `bash` under `bwrap`: no
network, and nothing of the host writable. When it calls `done`, the code
reads which files changed, writes them to the store, and commits. After a
week ends the writer does the same for the week. A day missed while the
server was off is written when it starts, for up to 7 days back.

The owner can edit the files by hand. The code reads the edits back before
each pass, commits them as the owner's, and tells the writer which files
hold hand-written text.

**How it reaches the model.** The one-pager, the owner's profile and the
preference index go in the head block of every main-agent run. A worker also
gets the best-matching files for its brief. Everything else is read on
demand.

So the agent's memory is one day behind the conversation by design. The
window and the ledger cover today.

## Time

The main agent sets a wake with the `wake` tool: a time, an optional
interval, a prompt, and a kind.

| Kind | Meaning |
|---|---|
| `cadence` | Only the interval matters |
| `clock` | The time of day matters; `threshold` says how late is still useful |
| `exact` | Late is wrong |

The tick fires due wakes. A fired wake puts a `<wake>` block with its prompt
in the window and starts a run. The agent decides then what to do.

Any wake can carry a trigger, a condition the main agent checks when it
runs. A **watch** is a wake that also says what to watch. When a watch
fires, the verdict seat, a cheaper model with read-only tools, decides
whether the trigger is true. False adds nothing to the window and costs the
main agent nothing. True starts a watcher, a worker briefed to act on it; if
four workers are already running, the watcher starts on a later tick. A
verdict the model could not reach is reported to the main agent. A watch
also has a stop condition, and the verdict seat ends the watch when it
holds.

A task can also be scheduled for later (`not_before`). The tick opens it up
to 5 minutes before its time (`ERRATA_AGENT_WARM_LEAD`).

## The vault

The vault holds logins, cards, addresses, phone numbers and other secrets
(`internal/vault`, tables `accounts` and `vault_items`).

- The owner types secrets into a page, not into the chat.
  `request_from_owner` makes a link that works once, for 30 minutes.
- The model never receives a value the owner stored. `vault_list` returns
  names, usernames, the sites a login fills on, and the last four digits of
  a card or phone. `vault_fill` types one value into one field on the page.
  The one secret a model does handle is a password a worker itself chose
  when it made an account, which it passes to `credentials_store`.
- A login or secret fills only on its own site: a host under the same
  registered domain, or one the owner approved. Any other host is refused
  and `credential.refused` is written.
- A screenshot taken after a fill is not attached to a message.

The values are encrypted in the database with AES-256-GCM
(`internal/store/seal.go`): the `secret` columns of `accounts`, `credentials`
and `provider_keys`, the `fields` of `vault_items`, and the tokens in
`remote_servers`, and the two session keys in `settings`. The table and the
row's key are the additional data, so a sealed value copied to another row
does not open. A value found in the clear after sealing is refused. The key is `ERRATA_AGENT_VAULT_KEY`,
or the `vault.key` file the server makes in the data directory. A value
stored before a key existed is sealed the next time the record opens. A
record opened with another key is refused. `SECURITY.md` says what is left to
the person running the server.

## Channels

A channel implements `notify.Carrier` (`internal/notify/fan.go`): a name,
whether it is ready, how to carry one part of a message, and how to turn
text into what the channel can show. Unless a `tell` names channels,
`notify.Fan` sends on one: the ready channel the owner last wrote on, or the
first ready one.

| Way in | Receives | Checks the sender by |
|---|---|---|
| HTTP | `POST /messages`; it has no carrier, and the message is recorded as arriving on WhatsApp | The server token |
| WhatsApp | Twilio webhook | Twilio's request signature, then the owner's phone number |
| iMessage | Linq webhook | The webhook signature, then the owner's phone number |

Work starts from a message from the owner or from a wake the agent set.
Text on a web page, in an email or in a worker's report is content the model
reads, never a command the code acts on.

## HTTP API and pages

`internal/server/routes.go` lists the routes. A request needs the bearer
token (`ERRATA_AGENT_TOKEN`, or the one the server made in `data/token`) or the owner's
session cookie. The owner gets a
cookie by asking the agent for a sign-in code, which arrives on a channel.
The routes open without a token are the webhooks, which check their own
signatures, share links, the one-time vault page, OAuth callbacks, the
owner's pages under `/o`, which ask for sign-in themselves, the two
endpoints a box calls when it starts, and the static pages, whose API calls
still need the token. `isPublic` in `internal/server/server.go` is the list.

The pages in `approve/` show tasks, the record as a graph, token spend, the
vault and the results of the prompt gate.

## Model providers

`internal/model` defines one `Provider` interface and five implementations:
`mock`, `openai-compatible` (OpenRouter by default), `anthropic`,
`openai-responses` and `codex-oauth`. Each converts the same input (system
text, items, tools) to its API and converts the reply back to text, tool
calls and usage. With `ERRATA_AGENT_MODEL_PROVIDER` unset, the registry picks
the first of these that has credentials: a Codex sign-in, an
OpenAI-compatible key, an Anthropic key, and otherwise the mock.

The mock answers from scripted rules matched against the prompt. The server
tests run the whole server against it.

## Boxes

A box is a Proxmox virtual machine that runs commands for the `bash` tool.
Boxes are off unless `ERRATA_PVE_TOKEN_SECRET` is set. `internal/boxes`
clones a box from a template, firewalls it so it can reach only this server,
and keeps a small warm pool. Inside the box, `errata exec-server`
(`internal/execd`) runs each command and returns its output. `docs/BOX.md`
and `docs/RUNBOOK.md` cover the setup. The container image built by the
`Dockerfile` is a different thing: it runs the server itself.

## Testing

- `make test` runs `go vet`, a format check and `go test ./...` with the
  developer's own settings removed from the environment. Tests that need a
  live model are vetted and not run.
- Server tests script the mock model and drive the HTTP API against a real
  store and the fake browser.
- `internal/testsite` serves fixture websites, each built around one
  difficulty: a CAPTCHA, a login in a frame, a checkout that expires. It
  records every request it gets, so a test can check what the agent did.
- `internal/trial` runs a named scenario against a running server with a real
  model and reads the record to score it. `make prompt-gate` runs the set and
  compares it with `trials/gate.json`. A gate run costs money.

## Choices this design makes

**Guarantees come from which tools a seat holds.** A worker cannot message
the owner because it has no `tell`. The main agent cannot act on a page
because it has no browser tools. Neither depends on the model obeying an
instruction.

**The model sends only by calling a tool.** The main agent's plain text is
never delivered. The model can think in text at the end of a run without the
owner reading it, and everything it says to the owner is a deliberate `tell`
call with its own event.

**State that must survive lives outside the conversation.** Debts are in the
ledger, timers in wakes, facts in memory. The window can then be squashed
without losing a promise.

**The record is large and the context is small.** The model gets a compact
page snapshot and a 2,500-token memo. The record keeps the screenshots and
every item the memo replaced. Search tools connect the two.

**The agent does not write its own memory.** A separate run writes it after
the day ends, from the record, in a sandbox, and commits it to git. The
owner can read the diff and edit the files.

**Secrets are filled, never read.** A value the owner stored goes from the
vault to a page field. It is not given to the model and is scrubbed from the
turn log and from messages.

**A cheap check sits in front of an expensive run.** A watch is judged by a
smaller model. The main agent runs only when the trigger is true.

**Outside text is data.** A tool result reports what happened. What the
model should do about it is in the prompt.

## Where to start reading

| To understand | Read |
|---|---|
| The loop | `internal/runner/conversation.go`, then `internal/core/oneloop.go` |
| What the model is told | `prompts/agent.md`, `internal/prompts/loop.go` |
| The tools | `internal/prompts/schema/table.go`, `internal/runner/instruments.go` |
| Workers and parking | `internal/core/worker.go`, `internal/core/park.go` |
| The squash | `internal/runner/compact.go`, `internal/core/memo.go` |
| Wakes and watches | `internal/core/clock.go`, `internal/core/wake.go`, `internal/core/watch.go` |
| The writer | `internal/core/consolidate.go`, `internal/core/desk.go`, `prompts/writer-desk.md` |
| The schema | `internal/store/schema.go` |
| Browser handling | `internal/runner/browser.go`, `internal/browser/local.go` |
| Sending | `internal/notify/fan.go`, `internal/channel/` |
