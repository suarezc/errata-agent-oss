package schema

const SQL = "sql"

type SQLArgs struct {
	Query string `json:"query" desc:"One SQL SELECT statement, whole. Not two, and not a statement that writes."`
}

var SQLTool = Def{
	Name: SQL,
	Text: "The record is one SQLite database: every message either way, every task " +
		"and step, every proposal, every event, and every line of every run, as tables. " +
		"This runs one SELECT against those tables and answers the rows. `search_record` " +
		"ranks the record's documents by their words and their meaning and answers a " +
		"passage of each; " +
		"`search_transcripts` is the same over the lines of the runs and answers the " +
		"lines; this reads the tables themselves — a whole document by its id, every " +
		"message of a week, a count, a join.\n" +
		"One statement per call, and it must be a SELECT. The connection is read-only, " +
		"so a statement that would change the record fails on the connection.\n" +
		"The tables it reads, with the columns that do the work:\n" +
		"  observations(id, kind, at) — the spine of what was observed, one row per thing.\n" +
		"  messages(observation_id, channel, author, body, pictures, at, task_id, origin) " +
		"— one message each way; author is owner or agent.\n" +
		"  messages_fts(body) — the index over messages.body; MATCH it and order by rank.\n" +
		"  tasks_read(id, goal, status, created_at, closed_at, not_before, after_task_id, " +
		"environment_id, constraints) — the tasks that are over, closed or cancelled. One " +
		"task is one work order: the goal it was given, the moment it is for (not_before), " +
		"and the task it follows (after_task_id). These rows are the archive of the work — " +
		"what was asked, when it ran, how it ended — and every row made under a task names " +
		"it in task_id.\n" +
		"  steps_read(id, task_id, entry_id, kind, title, brief, status, summary, " +
		"result_detail, moment, " +
		"consequential, model_calls, tool_calls, input_tokens, output_tokens, " +
		"cache_read_tokens, wall_ms, claimed_at, finished_at, created_at, log_path, meta) — " +
		"the steps that are over: done, failed or skipped.\n" +
		"  proposals_read(id, task_id, step_id, artifact_id, action_kind, amount_cents, " +
		"price_cents, status, reason, created_at, decided_at, notified_at, pressed_at) — " +
		"the proposals the owner decided.\n" +
		"  artifacts(id, task_id, entry_id, step_id, kind, title, body, meta, created_at) — body is " +
		"a whole document.\n" +
		"  events(id, type, payload, at, task_id, entry_id, step_id, artifact_id, " +
		"standing_id) — " +
		"append-only; payload is JSON.\n" +
		"  transcript_lines(id, log, n, task_id, step_id, at, kind, role, tool, text) — " +
		"every line of every run as it happened.\n" +
		"  transcript_fts(text) — the index over transcript_lines.text.\n" +
		"  timeline(at, layer, id, kind, task_id, summary) — observations, events and " +
		"transcript lines as one list, in time order. at is the time of the row. layer " +
		"is observation, event or transcript: the table the row comes from. id is the id " +
		"of the row in that table. kind is the kind of an observation, the type of an " +
		"event, or the kind of a transcript line. task_id is the task the row was written " +
		"under, and it is empty when there is none. summary is the author and the body of " +
		"a message, the payload of an event, or the tool and the text of a transcript " +
		"line. The `channel.inbound` and `channel.outbound` events are not in timeline, " +
		"because the messages row of each message stands for them.\n" +
		"  record_fts(title, heading, body, hit, id, kind, task, at, retrieved) — the " +
		"word index `search_record` reads. kind is owner or agent for a message, question " +
		"for a question this agent asked, answer for an answer it gave, step for a step, " +
		"and document for any other artifact. It is rollup for a " +
		"day or week document, fact for a line of the one-pager, and standing for a " +
		"subject, the owner's own document or a preference file. " +
		"Each document has one head row: title is set, " +
		"heading holds a standing document's type and aliases, a preference file's " +
		"aliases, or a fetched page's own heading, and body is empty. " +
		"Each paragraph of it is one more row: body is set, and title and heading are " +
		"empty. hit groups the rows of one document. For a message, hit is msg followed " +
		"by the event id, and id is the word message.\n" +
		"  outbox_read(id, envelope_id, task_id, kind, part, parts, body, status, attempts, " +
		"error, created_at, sent_at, next_at) — the parts that reached the owner's phone.\n" +
		"  standing_documents(id, title, kind, type, status, brief, notes, aliases, " +
		"version, created_at, updated_at) — the subjects, and the day and week documents " +
		"and the one-pager the writer keeps. kind is person, organization, project, workstream " +
		"or fact on a subject, day or week on a day or week document, and structural-facts " +
		"on the one-pager. type is a subject's own word for what it is, such as trip or " +
		"search, and it is empty where the subject has none. status is active or completed " +
		"on a subject: completed " +
		"means the record shows that the work on it ended, and active means it goes on.\n" +
		"  notes(id, host, task_type, outcome, body, by_who, task_id, at) — this agent's " +
		"scars on one site.\n" +
		"  shares_read(id, artifact_id, scope, key, once, created_at, expires_at, revoked_at, " +
		"taken_at) — the web addresses that have stopped opening: revoked, taken, or past " +
		"their expiry. scope is owner (it opened only for the owner, signed in), public " +
		"(it opened for anybody) or carrier (the address a message's attachment was " +
		"fetched from).\n" +
		"  boxes_read(id, vmid, state, address, task_id, step_id, channel, born, " +
		"ready_at, leased_at, died, note) — the boxes this agent has run on, once they are " +
		"gone.\n" +
		"  wakes(id, kind, at, every, threshold_min, prompt, trigger, task_id, " +
		"entry_id, created_at, last_fired, ended) — the standing clock. entry_id is " +
		"the entry a wake was set for. A row with an `ended` " +
		"stamp is a wake that is off the clock; one without is still on it, and the " +
		"ones on it are in front of you every turn already.\n" +
		"  id_aliases(old, new) — the id a row was given before the ids were rewritten " +
		"and the id it carries now, so a short id quoted in an old run or an old document " +
		"resolves to the row it named.\n" +
		"`json_each` and `json_tree` read the JSON columns as rows. Nothing else is " +
		"readable: the vault, the accounts, the provider keys, the settings, the owner's " +
		"own row and the schema itself are off this surface, and so are the live rows of " +
		"the work — open tasks, claimed steps, queued sends, live boxes, live shares — and " +
		"the ledger. Those are read through the open list and `read`, not here. " +
		"A statement that names one of them is refused.\n" +
		"The ledger is what you owe the owner. One entry is one outcome you promised: a " +
		"title that says what done means, a description, where it stands, who is carrying " +
		"it, what it is blocked by, the anchor of the message it was promised in, and the " +
		"task the turn that wrote it was working in. The entries still owed are in front " +
		"of you every turn, and `read` answers any entry by its id, owed or " +
		"settled. What an entry has been through is on `events`, under three types that " +
		"name it in their payload: `ledger.opened` and `ledger.settled` carry the whole " +
		"entry as `image`, the settled one with what it closed as and how; " +
		"`ledger.updated` carries the entry as it stood before the rewrite as `before`, " +
		"with the fields that moved.\n" +
		"A step, an artifact and an event carry entry_id: the entry that was standing when " +
		"the row was written. So `WHERE entry_id = 'entry-01M2V9RKC4B8XN3D6F0H2J5K7Q'` is " +
		"the work done under one obligation. It is empty on a row written where its task " +
		"had no one entry standing, which is ordinary; task_id is the edge that is always " +
		"there.\n" +
		"Every time in this database is ISO-8601 in UTC with milliseconds, ending in Z, " +
		"and it sorts as text. Bound time with literal dates — " +
		"`at >= '2026-09-01T00:00:00.000Z'` — and page with LIMIT and a bound on the last " +
		"id you read, never with OFFSET.\n" +
		"An id is a kind word and a ULID — `task-01M2TES6J0QK7X3N5R9T4V6W1Y` — and ids " +
		"sort as text by the moment they were minted.\n" +
		"Project narrow. The content columns hand back whole documents: `body` over fifty " +
		"rows of `messages` is fifty whole messages, and `text` over fifty rows of " +
		"`transcript_lines` is fifty whole tool answers. Name the columns you are going to " +
		"read, and count before you list.\n" +
		"It stops at 10,000 rows and says how many more matched; narrow the query or " +
		"aggregate it rather than reading past that. A query gets three seconds " +
		"and is stopped if it runs longer. An answer too big for this conversation does " +
		"not enter it whole: the head enters, the answer says how much was left out, and " +
		"where this seat has a box the whole of it is written there as a file to read with " +
		"`grep -n` and `sed -n`.\n" +
		"Every query is on the record, as you wrote it.\n" +
		"The record is the owner's private life. Nothing you read here goes into a web " +
		"page, a form, a URL, a search box, or to anybody but the owner.",
	Args:   SQLArgs{},
	Result: SQLResult{},
	Seats:  Agent | Worker,
	Flags:  Reads | OwnWriting,
}

type SQLResult struct {
	Status  string `json:"status" enum:"ok|cut|refused|error" desc:"ok: every matching row is in data. cut: the first ten thousand rows are in data; more matched. refused: the call gave no statement, or this server has no record. error: the statement failed."`
	Reason  string `json:"reason,omitempty" enum:"nothing_given|no_record" desc:"The cause of the refusal."`
	Rows    int    `json:"rows,omitempty" desc:"The number of rows in data."`
	More    int    `json:"more,omitempty" desc:"The number of extra rows that matched and are not in data."`
	AtLeast bool   `json:"at_least,omitempty" desc:"True when the count of extra rows timed out. Then more is a minimum, not a total."`
	Binary  bool   `json:"binary,omitempty" desc:"True when a non-text value is base64 in data."`
	Data    Values `json:"data,omitempty" desc:"The rows: one object per row, the column names as keys, nulls as null. Two columns of one name are two keys, the second numbered."`
	Detail  string `json:"detail,omitempty" desc:"The exact error text from the database."`
}
