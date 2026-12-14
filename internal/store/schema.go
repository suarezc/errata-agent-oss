package store

import (
	"database/sql"
	"strings"
)

const schemaSQL = `
CREATE TABLE IF NOT EXISTS seq (
  name TEXT PRIMARY KEY,
  n INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS standing_documents (
  id TEXT PRIMARY KEY,
  title TEXT NOT NULL,
  brief TEXT NOT NULL DEFAULT '',
  notes TEXT NOT NULL DEFAULT '',
  sources TEXT NOT NULL DEFAULT '[]',
  version INTEGER NOT NULL DEFAULT 0,
  archived INTEGER NOT NULL DEFAULT 0,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS environments (
  id TEXT PRIMARY KEY,
  name TEXT NOT NULL,
  brief TEXT NOT NULL DEFAULT '',
  summary TEXT NOT NULL DEFAULT '',
  summary_version INTEGER NOT NULL DEFAULT 0,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS tasks (
  id TEXT PRIMARY KEY,
  environment_id TEXT REFERENCES environments(id),
  goal TEXT NOT NULL,
  constraints TEXT NOT NULL DEFAULT '{}',
  status TEXT NOT NULL,
  -- replans is no longer read or written; existing databases keep the column.
  replans INTEGER NOT NULL DEFAULT 0,
  not_before TEXT,
  -- after_task_id is the task this one waits on: nothing of this task starts
  -- until that one is over.
  after_task_id TEXT,
  created_at TEXT NOT NULL,
  closed_at TEXT
);
CREATE TABLE IF NOT EXISTS steps (
  id TEXT PRIMARY KEY,
  task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  kind TEXT NOT NULL,
  title TEXT NOT NULL,
  brief TEXT NOT NULL,
  inputs TEXT NOT NULL DEFAULT '[]',
  depends TEXT NOT NULL DEFAULT '[]',
  consequential INTEGER NOT NULL DEFAULT 0,
  -- moment is the time this step is for, RFC3339 in UTC. New rows write NULL;
  -- the clock still fires an older row that holds one (2026-09-20).
  moment TEXT,
  status TEXT NOT NULL,
  summary TEXT NOT NULL DEFAULT '',
  result_detail TEXT NOT NULL DEFAULT '',
  proposal_id TEXT,
  log_path TEXT NOT NULL DEFAULT '',
  meta TEXT NOT NULL DEFAULT '{}',
  model_calls INTEGER NOT NULL DEFAULT 0,
  tool_calls INTEGER NOT NULL DEFAULT 0,
  actions INTEGER NOT NULL DEFAULT 0,
  input_tokens INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  cache_read_tokens INTEGER NOT NULL DEFAULT 0,
  wall_ms INTEGER NOT NULL DEFAULT 0,
  claimed_at TEXT,
  finished_at TEXT,
  created_at TEXT NOT NULL,
  -- entry_id is the ledger entry this step's work was started under, written
  -- once. Empty is valid: before 2026-09-19, no entry yet, or several open.
  entry_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS steps_task ON steps(task_id, created_at);
CREATE TABLE IF NOT EXISTS artifacts (
  id TEXT PRIMARY KEY,
  task_id TEXT,
  step_id TEXT,
  kind TEXT NOT NULL,
  title TEXT NOT NULL,
  body TEXT NOT NULL,
  meta TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  -- entry_id is the ledger entry open for the span when this was written,
  -- written once. Empty is valid: before 2026-09-19, no span, no entry yet,
  -- or several open.
  entry_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS artifacts_task ON artifacts(task_id, id);
CREATE TABLE IF NOT EXISTS proposals (
  id TEXT PRIMARY KEY,
  task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
  step_id TEXT NOT NULL,
  artifact_id TEXT NOT NULL,
  action_kind TEXT NOT NULL,
  amount_cents INTEGER,
  price_cents INTEGER,
  evidence TEXT NOT NULL DEFAULT '[]',
  status TEXT NOT NULL,
  reason TEXT NOT NULL DEFAULT '',
  reidentifies TEXT,
  reidentify_wanted INTEGER NOT NULL DEFAULT 0,
  notified_at TEXT,
  pressed_at TEXT,
  created_at TEXT NOT NULL,
  decided_at TEXT
);
CREATE INDEX IF NOT EXISTS proposals_task ON proposals(task_id, id);
CREATE TABLE IF NOT EXISTS credentials (
  id TEXT PRIMARY KEY,
  integration TEXT NOT NULL,
  label TEXT NOT NULL,
  secret BLOB NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS credentials_integration ON credentials(integration);
CREATE TABLE IF NOT EXISTS accounts (
  id TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  username TEXT NOT NULL,
  secret BLOB NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS accounts_host ON accounts(host);
CREATE TABLE IF NOT EXISTS provider_keys (
  id TEXT PRIMARY KEY,
  provider TEXT NOT NULL,
  label TEXT NOT NULL,
  secret BLOB NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS provider_keys_provider ON provider_keys(provider);
CREATE TABLE IF NOT EXISTS vault_items (
  id TEXT PRIMARY KEY,
  kind TEXT NOT NULL,
  name TEXT NOT NULL,
  fields TEXT NOT NULL DEFAULT '{}',
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX IF NOT EXISTS vault_items_kind_name ON vault_items(kind, name);
-- Remote MCP servers the owner signed this agent in to, with their tokens
-- (remote.go). No read view and no vault list reads these tables.
CREATE TABLE IF NOT EXISTS remote_servers (
  url TEXT PRIMARY KEY,
  name TEXT NOT NULL DEFAULT '',
  resource TEXT NOT NULL DEFAULT '',
  issuer TEXT NOT NULL DEFAULT '',
  token_url TEXT NOT NULL DEFAULT '',
  client_id TEXT NOT NULL DEFAULT '',
  scopes TEXT NOT NULL DEFAULT '',
  access_token TEXT NOT NULL DEFAULT '',
  refresh_token TEXT NOT NULL DEFAULT '',
  expires_at TEXT NOT NULL DEFAULT '',
  signed_in_at TEXT NOT NULL DEFAULT '',
  signed_out_at TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS remote_signins (
  state TEXT PRIMARY KEY,
  server TEXT NOT NULL,
  verifier TEXT NOT NULL,
  issuer TEXT NOT NULL,
  iss_required INTEGER NOT NULL DEFAULT 0,
  token_url TEXT NOT NULL,
  resource TEXT NOT NULL,
  client_id TEXT NOT NULL,
  redirect TEXT NOT NULL,
  name TEXT NOT NULL DEFAULT '',
  task_id TEXT NOT NULL DEFAULT '',
  step_id TEXT NOT NULL DEFAULT '',
  expires_at TEXT NOT NULL
);
-- A call a server answered with input_required, kept so the same call made
-- again echoes the server's requestState.
CREATE TABLE IF NOT EXISTS remote_inputs (
  server TEXT NOT NULL,
  call TEXT NOT NULL,
  keys TEXT NOT NULL,
  state TEXT NOT NULL,
  created_at TEXT NOT NULL,
  PRIMARY KEY (server, call)
);
CREATE TABLE IF NOT EXISTS shares (
  id TEXT PRIMARY KEY,
  artifact_id TEXT NOT NULL,
  key TEXT NOT NULL,
  created_at TEXT NOT NULL,
  expires_at TEXT,
  revoked_at TEXT,
  -- A once share stops opening when it is taken; taken_at is when.
  once INTEGER NOT NULL DEFAULT 0,
  taken_at TEXT,
  -- owner, public or carrier (shares.go). Rows written before 2026-09-25
  -- opened for anybody, so the default is public.
  scope TEXT NOT NULL DEFAULT 'public'
);
CREATE UNIQUE INDEX IF NOT EXISTS shares_key ON shares(key);
CREATE INDEX IF NOT EXISTS shares_artifact ON shares(artifact_id, id);
CREATE TABLE IF NOT EXISTS windows (
  channel TEXT PRIMARY KEY,
  items TEXT NOT NULL,
  memo TEXT NOT NULL DEFAULT '',
  generation INTEGER NOT NULL DEFAULT 0,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS settings (
  key TEXT PRIMARY KEY,
  value TEXT NOT NULL,
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS owner (
  id INTEGER PRIMARY KEY CHECK (id = 1),
  name TEXT NOT NULL DEFAULT '',
  email TEXT NOT NULL DEFAULT '',
  phone TEXT NOT NULL DEFAULT '',
  address TEXT NOT NULL DEFAULT '',
  city TEXT NOT NULL DEFAULT '',
  region TEXT NOT NULL DEFAULT '',
  postal_code TEXT NOT NULL DEFAULT '',
  country TEXT NOT NULL DEFAULT '',
  timezone TEXT NOT NULL DEFAULT '',
  home_zip TEXT NOT NULL DEFAULT '',
  notes TEXT NOT NULL DEFAULT '',
  updated_at TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS memories (
  id TEXT PRIMARY KEY,
  body TEXT NOT NULL,
  source TEXT NOT NULL,
  environment_id TEXT,
  task_id TEXT,
  status TEXT NOT NULL,
  created_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS memories_status ON memories(status, created_at);
CREATE TABLE IF NOT EXISTS events (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  environment_id TEXT,
  standing_id TEXT,
  task_id TEXT,
  step_id TEXT,
  artifact_id TEXT,
  type TEXT NOT NULL,
  payload TEXT NOT NULL DEFAULT '{}',
  at TEXT NOT NULL,
  -- entry_id is the ledger entry open for the span when this happened.
  -- Empty is valid: before 2026-09-19, no span, no entry yet, or several open.
  entry_id TEXT NOT NULL DEFAULT '',
  -- observation_id is the messages row of a channel.inbound or
  -- channel.outbound event, written in the same transaction. NULL on other
  -- events and on an older message event that matched no single row.
  observation_id INTEGER
);
CREATE TABLE IF NOT EXISTS ledger (
  id TEXT PRIMARY KEY,
  title TEXT NOT NULL,
  description TEXT NOT NULL,
  status TEXT NOT NULL,
  carrier TEXT NOT NULL,
  blocked_by TEXT NOT NULL,
  anchor TEXT NOT NULL,
  created_at TEXT NOT NULL,
  updated_at TEXT NOT NULL,
  closed_at TEXT NOT NULL,
  closed_how TEXT NOT NULL,
  -- task_id is the span the turn that wrote this entry ran in. Empty before
  -- 2026-09-19 and outside any span.
  task_id TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS wakes (
  -- One row per wake this agent set for itself (wakes.go). A wake outlives
  -- any task, unlike a step's moment.
  id TEXT PRIMARY KEY,
  -- kind is the schedule style: cadence, clock or exact.
  kind TEXT NOT NULL,
  -- at is the next fire as a Stamp (UTC, milliseconds, Z), because this
  -- column is compared as text.
  at TEXT NOT NULL,
  -- every is the interval a recurring wake re-arms by, as it was written.
  -- Empty is a one-shot.
  every TEXT NOT NULL DEFAULT '',
  -- threshold_min is minutes of lateness that cannot change the outcome.
  threshold_min INTEGER NOT NULL DEFAULT 0,
  -- prompt is what the woken turn is for. trigger is the condition: the woken
  -- turn checks it on a plain wake, and the verdict step on a watch.
  prompt TEXT NOT NULL,
  trigger TEXT NOT NULL DEFAULT '',
  -- task_id is the task a wake was set on. Wakes set since 2026-10-16 leave it
  -- empty and name what they are for in entry_id.
  task_id TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  last_fired TEXT NOT NULL DEFAULT '',
  -- ended is the unwake stamp, or when a one-shot fired. Rows are never
  -- deleted; the read surface shows only ended rows.
  ended TEXT NOT NULL DEFAULT '',
  -- watch is the thing a watch reads; empty is a plain wake. A watch's fire
  -- goes to the verdict step, which settles trigger and stop.
  watch TEXT NOT NULL DEFAULT '',
  deliverable TEXT NOT NULL DEFAULT '',
  stop TEXT NOT NULL DEFAULT '',
  -- verdict and judged_at are the last verdict on trigger and when it was
  -- reached; falses counts false verdicts since the last other one.
  verdict TEXT NOT NULL DEFAULT '',
  judged_at TEXT NOT NULL DEFAULT '',
  falses INTEGER NOT NULL DEFAULT 0,
  -- held is a true verdict, as JSON, waiting for a worker slot.
  held TEXT NOT NULL DEFAULT '',
  -- entry_id is the ledger entry the model set this wake for. Empty is none.
  entry_id TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS wakes_due ON wakes(ended, at);
CREATE TABLE IF NOT EXISTS boxes (
  -- One row per worker VM, from clone to destroy (docs/BOX.md §9). A vmid is
  -- reused after a destroy, so the row is the box; boxes_live allows one live
  -- box per vmid.
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  vmid INTEGER NOT NULL,
  -- name is errata-box-<vmid>-<nonce>: the guest's hostname, what the box
  -- announces itself with, and its bootstrap credential.
  name TEXT NOT NULL,
  nonce TEXT NOT NULL,
  state TEXT NOT NULL,
  address TEXT NOT NULL DEFAULT '',
  task_id TEXT,
  step_id TEXT,
  -- channel holds the conversation's shell lease, which lasts across turns and
  -- spans. Empty for a box leased to a step alone.
  channel TEXT NOT NULL DEFAULT '',
  -- The exec token is a credentials row (integration 'box', labelled with the
  -- box's name), because a seat can read this table's columns (docs/BOX.md §12).
  born TEXT NOT NULL,
  ready_at TEXT,
  leased_at TEXT,
  died TEXT,
  note TEXT NOT NULL DEFAULT ''
);
CREATE TABLE IF NOT EXISTS notes (
  id TEXT PRIMARY KEY,
  host TEXT NOT NULL,
  task_type TEXT NOT NULL,
  outcome TEXT NOT NULL,
  body TEXT NOT NULL,
  by_who TEXT NOT NULL,
  seen INTEGER NOT NULL DEFAULT 1,
  task_id TEXT,
  step_id TEXT,
  artifact_id TEXT,
  created_at TEXT NOT NULL,
  at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS notes_host ON notes(host, at);
CREATE TABLE IF NOT EXISTS outbox (
  id TEXT PRIMARY KEY,
  envelope_id TEXT NOT NULL,
  task_id TEXT,
  kind TEXT NOT NULL,
  part INTEGER NOT NULL,
  parts INTEGER NOT NULL,
  body TEXT NOT NULL,
  media TEXT NOT NULL DEFAULT '',
  status TEXT NOT NULL,
  attempts INTEGER NOT NULL DEFAULT 0,
  error TEXT NOT NULL DEFAULT '',
  created_at TEXT NOT NULL,
  sent_at TEXT,
  next_at TEXT
);
CREATE INDEX IF NOT EXISTS outbox_pending ON outbox(status, created_at);
CREATE INDEX IF NOT EXISTS outbox_envelope ON outbox(envelope_id, part);
CREATE TABLE IF NOT EXISTS transcript_lines (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  log TEXT NOT NULL,
  n INTEGER NOT NULL,
  task_id TEXT NOT NULL DEFAULT '',
  step_id TEXT NOT NULL DEFAULT '',
  at TEXT NOT NULL DEFAULT '',
  kind TEXT NOT NULL DEFAULT '',
  role TEXT NOT NULL DEFAULT '',
  tool TEXT NOT NULL DEFAULT '',
  text TEXT NOT NULL DEFAULT ''
);
CREATE UNIQUE INDEX IF NOT EXISTS transcript_lines_line ON transcript_lines(log, n);
CREATE INDEX IF NOT EXISTS transcript_lines_step ON transcript_lines(step_id, n);
CREATE INDEX IF NOT EXISTS transcript_lines_task ON transcript_lines(task_id, id);
CREATE TABLE IF NOT EXISTS observations (
  -- One row per thing observed; a typed table per kind holds the rest.
  -- messages is the only kind.
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  kind TEXT NOT NULL,
  at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS observations_kind ON observations(kind, id);
CREATE TABLE IF NOT EXISTS messages (
  -- One message from the owner or from the agent. Its id is its
  -- observations row's id.
  observation_id INTEGER PRIMARY KEY REFERENCES observations(id) ON DELETE CASCADE,
  -- channel is the door, such as whatsapp or owner-page. Empty on backfilled
  -- rows, since a turn log does not say.
  channel TEXT NOT NULL DEFAULT '',
  -- author is owner or agent.
  author TEXT NOT NULL,
  body TEXT NOT NULL,
  -- pictures is the space-joined artifact ids of the pictures the message
  -- carried; the bytes are in the artifacts. A message with neither words nor
  -- pictures is refused (internal/server/channel.go).
  pictures TEXT NOT NULL DEFAULT '',
  at TEXT NOT NULL,
  task_id TEXT NOT NULL DEFAULT '',
  -- origin is live, or backfill for a row read out of a turn log, which has
  -- no channel and no pictures.
  origin TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS messages_at ON messages(at, observation_id);
CREATE INDEX IF NOT EXISTS messages_task ON messages(task_id, observation_id);
CREATE INDEX IF NOT EXISTS messages_origin ON messages(origin, observation_id);
CREATE VIRTUAL TABLE IF NOT EXISTS messages_fts USING fts5(
  body,
  content = 'messages',
  content_rowid = 'observation_id',
  tokenize = 'unicode61 remove_diacritics 2'
);
CREATE VIRTUAL TABLE IF NOT EXISTS transcript_fts USING fts5(
  text,
  content = 'transcript_lines',
  content_rowid = 'id',
  tokenize = 'unicode61 remove_diacritics 2'
);
CREATE TABLE IF NOT EXISTS record_pieces (
  seq INTEGER PRIMARY KEY,
  title TEXT NOT NULL DEFAULT '',
  heading TEXT NOT NULL DEFAULT '',
  body TEXT NOT NULL DEFAULT '',
  hit TEXT NOT NULL,
  id TEXT NOT NULL,
  kind TEXT NOT NULL,
  task TEXT NOT NULL,
  at TEXT NOT NULL,
  retrieved TEXT NOT NULL
);
-- hitsAt, fillHeads and reindex look rows up by hit (2026-09-27).
CREATE INDEX IF NOT EXISTS record_pieces_hit ON record_pieces(hit);
CREATE VIRTUAL TABLE IF NOT EXISTS record_fts USING fts5(
  title,
  heading,
  body,
  hit UNINDEXED,
  id UNINDEXED,
  kind UNINDEXED,
  task UNINDEXED,
  at UNINDEXED,
  retrieved UNINDEXED,
  content = 'record_pieces',
  content_rowid = 'seq',
  tokenize = 'unicode61 remove_diacritics 2'
);
` + pagesSQL + `
CREATE TABLE IF NOT EXISTS id_aliases (
  -- Each id the backfill rewrote, old and new (idbackfill.go). It is on the
  -- read surface, so a seat can resolve an old id it meets in a turn log.
  old TEXT PRIMARY KEY,
  new TEXT NOT NULL
);
CREATE TABLE IF NOT EXISTS record_vectors (
  hash TEXT NOT NULL,
  model TEXT NOT NULL,
  vec BLOB NOT NULL,
  at TEXT NOT NULL,
  PRIMARY KEY (model, hash)
);
-- The read views: the rows a model seat may read in SQL, which are the rows
-- whose work is over. Each is dropped and made
-- again on open. tasks_read lists its columns, so a new tasks column is added
-- there too; boxes_read lists only the columns a seat may read.
DROP VIEW IF EXISTS tasks_read;
-- A span is over when it has a step or a word to the owner and no step is
-- pending, claimed, waiting or parked; this matches internal/core/open.go,
-- except that an expired park stays parked here until the clock lands it.
CREATE VIEW tasks_read AS
  SELECT t.id, t.environment_id, t.goal, t.constraints,
    CASE WHEN t.status IN ('cancelling', 'cancelled') THEN t.status
         ELSE 'closed' END AS status,
    t.replans, t.not_before, t.after_task_id, t.created_at,
    COALESCE(t.closed_at, (SELECT MAX(a.created_at) FROM artifacts a
      WHERE a.task_id = t.id AND a.kind IN ('answer', 'message'))) AS closed_at
  FROM tasks t
  WHERE t.status IN ('closed', 'cancelled')
     OR (t.status = 'open'
         AND NOT EXISTS (SELECT 1 FROM steps s WHERE s.task_id = t.id
               AND s.status IN ('pending', 'claimed', 'waiting', 'parked'))
         AND (EXISTS (SELECT 1 FROM steps s WHERE s.task_id = t.id)
              OR EXISTS (SELECT 1 FROM artifacts a WHERE a.task_id = t.id
                    AND a.kind IN ('answer', 'message'))));
DROP VIEW IF EXISTS steps_read;
-- A parked step is one a steer starts again, so it is still going on. A
-- skipped step never ran and never will.
CREATE VIEW steps_read AS
  SELECT * FROM steps WHERE status IN ('done', 'failed', 'skipped');
DROP VIEW IF EXISTS proposals_read;
-- An expired proposal was never decided and is not here; its events are.
CREATE VIEW proposals_read AS
  SELECT * FROM proposals WHERE decided_at IS NOT NULL;
DROP VIEW IF EXISTS outbox_read;
CREATE VIEW outbox_read AS
  SELECT * FROM outbox WHERE status = 'sent';
DROP VIEW IF EXISTS shares_read;
-- The key of a live share opens the artifact, so only a dead share is readable.
-- A stamp julianday cannot parse leaves the row unreadable.
CREATE VIEW shares_read AS
  SELECT * FROM shares
   WHERE revoked_at IS NOT NULL
      OR (once != 0 AND taken_at IS NOT NULL)
      OR (expires_at IS NOT NULL AND julianday(expires_at) <= julianday('now'));
DROP VIEW IF EXISTS boxes_read;
-- name and nonce are left out: they are the box's bootstrap credential
-- (docs/BOX.md §12).
CREATE VIEW boxes_read AS
  SELECT id, vmid, state, address, task_id, step_id, channel,
         born, ready_at, leased_at, died, note
  FROM boxes WHERE state = 'gone';
`

var addedColumns = []string{
	`ALTER TABLE steps ADD COLUMN meta TEXT NOT NULL DEFAULT '{}'`,
	`ALTER TABLE tasks ADD COLUMN environment_id TEXT`,
	`ALTER TABLE memories ADD COLUMN environment_id TEXT`,
	`ALTER TABLE events ADD COLUMN environment_id TEXT`,
	`ALTER TABLE tasks ADD COLUMN not_before TEXT`,
	`ALTER TABLE events ADD COLUMN standing_id TEXT`,
	`ALTER TABLE proposals ADD COLUMN price_cents INTEGER`,
	`ALTER TABLE steps ADD COLUMN model_calls INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE steps ADD COLUMN tool_calls INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE steps ADD COLUMN actions INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE steps ADD COLUMN input_tokens INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE steps ADD COLUMN output_tokens INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE steps ADD COLUMN cache_read_tokens INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE steps ADD COLUMN wall_ms INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE proposals ADD COLUMN reidentifies TEXT`,
	`ALTER TABLE proposals ADD COLUMN reidentify_wanted INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE proposals ADD COLUMN notified_at TEXT`,
	`ALTER TABLE proposals ADD COLUMN pressed_at TEXT`,
	`ALTER TABLE tasks ADD COLUMN after_task_id TEXT`,
	`ALTER TABLE steps ADD COLUMN moment TEXT`,
	`ALTER TABLE standing_documents ADD COLUMN kind TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE standing_documents ADD COLUMN aliases TEXT NOT NULL DEFAULT '[]'`,
	`ALTER TABLE shares ADD COLUMN once INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE shares ADD COLUMN taken_at TEXT`,
	`ALTER TABLE shares ADD COLUMN scope TEXT NOT NULL DEFAULT 'public'`,
	`ALTER TABLE outbox ADD COLUMN next_at TEXT`,
	`ALTER TABLE boxes ADD COLUMN channel TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE ledger ADD COLUMN task_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE steps ADD COLUMN entry_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE artifacts ADD COLUMN entry_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE events ADD COLUMN entry_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE standing_documents ADD COLUMN status TEXT NOT NULL DEFAULT 'active'`,
	`ALTER TABLE standing_documents ADD COLUMN type TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE wakes ADD COLUMN watch TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE wakes ADD COLUMN deliverable TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE wakes ADD COLUMN stop TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE wakes ADD COLUMN verdict TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE wakes ADD COLUMN judged_at TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE wakes ADD COLUMN falses INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE wakes ADD COLUMN held TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE wakes ADD COLUMN entry_id TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE accounts ADD COLUMN name TEXT NOT NULL DEFAULT ''`,
	`ALTER TABLE accounts ADD COLUMN also TEXT NOT NULL DEFAULT ''`,
}

const indexSQL = `
CREATE INDEX IF NOT EXISTS tasks_environment ON tasks(environment_id, created_at);
CREATE INDEX IF NOT EXISTS memories_environment ON memories(environment_id, status);
CREATE INDEX IF NOT EXISTS events_environment ON events(environment_id, id);
CREATE INDEX IF NOT EXISTS events_standing ON events(standing_id, id);
CREATE INDEX IF NOT EXISTS standing_archived ON standing_documents(archived, updated_at);
CREATE INDEX IF NOT EXISTS standing_kind ON standing_documents(kind, updated_at);
CREATE INDEX IF NOT EXISTS standing_status ON standing_documents(status, updated_at);
CREATE INDEX IF NOT EXISTS ledger_status ON ledger(status, created_at);
CREATE INDEX IF NOT EXISTS ledger_task ON ledger(task_id, created_at);
CREATE INDEX IF NOT EXISTS steps_entry ON steps(entry_id, created_at);
CREATE INDEX IF NOT EXISTS artifacts_entry ON artifacts(entry_id, created_at);
-- The log's own indexes go (column, id): an event has no created_at, and its
-- id is the order it happened in.
CREATE INDEX IF NOT EXISTS events_entry ON events(entry_id, id);
CREATE INDEX IF NOT EXISTS events_artifact ON events(artifact_id, id);
CREATE INDEX IF NOT EXISTS boxes_state ON boxes(state, vmid);
CREATE INDEX IF NOT EXISTS accounts_name ON accounts(name);
CREATE UNIQUE INDEX IF NOT EXISTS boxes_name ON boxes(name);
CREATE UNIQUE INDEX IF NOT EXISTS boxes_live ON boxes(vmid) WHERE state != 'gone';
-- One live box per channel.
CREATE UNIQUE INDEX IF NOT EXISTS boxes_channel ON boxes(channel)
  WHERE channel != '' AND state = 'leased';
-- notes_scar overwrote a second note on one site on one day (2026-09-19).
DROP INDEX IF EXISTS notes_scar;
`

func (s *Store) migrate() error {
	if _, err := s.db.Exec(schemaSQL); err != nil {
		return err
	}
	typed, err := s.hasColumn("standing_documents", "type")
	if err != nil {
		return err
	}
	for _, statement := range addedColumns {
		if _, err := s.db.Exec(statement); err != nil &&
			!strings.Contains(err.Error(), "duplicate column name") {
			return err
		}
	}
	if _, err := s.db.Exec(indexSQL); err != nil {
		return err
	}
	if !typed {
		if err := s.typesFromTree(); err != nil {
			return err
		}
	}
	if err := s.moveBoxTokens(); err != nil {
		return err
	}
	if err := s.nameAccounts(); err != nil {
		return err
	}

	if err := s.backfillIDs(); err != nil {
		return err
	}

	if err := s.migrateRecordIndex(); err != nil {
		return err
	}
	if err := s.migrateRecordPieces(); err != nil {
		return err
	}
	if err := s.backfillRecordIndex(); err != nil {
		return err
	}
	if err := s.backfillPages(); err != nil {
		return err
	}

	if err := s.backfillTranscripts(); err != nil {
		return err
	}

	if err := s.backfillMessages(); err != nil {
		return err
	}
	return s.joinHistory()
}

func (s *Store) hasColumn(table, column string) (bool, error) {
	var held int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info(?) WHERE name = ?`,
		table, column).Scan(&held)
	return held > 0, err
}

// typesFromTree fills the type column, when it is new, from the frontmatter of
// the files.
func (s *Store) typesFromTree() error {
	if !s.treeOn() {
		return nil
	}
	files, err := s.scanTree()
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for _, file := range files {
		if seen[file.doc.ID] || file.legacy || file.doc.Type == "" {
			continue
		}
		seen[file.doc.ID] = true
		if _, err := s.db.Exec(`UPDATE standing_documents SET type = ? WHERE id = ? AND kind IN (`+
			placeholders(len(subjectKinds))+`)`, append([]any{cleanType(file.doc.Type), file.doc.ID},
			anyStrings(subjectKinds)...)...); err != nil {
			return err
		}
	}
	return nil
}

func anyStrings(list []string) []any {
	out := make([]any, 0, len(list))
	for _, one := range list {
		out = append(out, one)
	}
	return out
}

func (s *Store) moveBoxTokens() error {
	var held int
	if err := s.db.QueryRow(
		`SELECT COUNT(*) FROM pragma_table_info('boxes') WHERE name = 'exec_token'`,
	).Scan(&held); err != nil || held == 0 {
		return err
	}
	rows, err := s.db.Query(`SELECT name, exec_token FROM boxes WHERE exec_token != ''`)
	if err != nil {
		return err
	}
	tokens := map[string]string{}
	for rows.Next() {
		var name, token string
		if err := rows.Scan(&name, &token); err != nil {
			rows.Close()
			return err
		}
		tokens[name] = token
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if err := s.Tx(func(tx *Store) error {
		for name, token := range tokens {
			if err := tx.putBoxExecToken(name, token); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		return err
	}
	_, err = s.db.Exec(`ALTER TABLE boxes DROP COLUMN exec_token`)
	return err
}

var recordIndexColumns = []string{
	"title", "heading", "body", "hit", "id", "kind", "task", "at", "retrieved",
}

func (s *Store) migrateRecordIndex() error {
	rows, err := s.db.Query("PRAGMA table_info(record_fts)")
	if err != nil {
		return err
	}
	held := map[string]bool{}
	for rows.Next() {
		var cid int
		var name, kind string
		var notNull, primary int
		var dflt any
		if err := rows.Scan(&cid, &name, &kind, &notNull, &dflt, &primary); err != nil {
			rows.Close()
			return err
		}
		held[name] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(held) == 0 {
		return nil
	}
	same := len(held) == len(recordIndexColumns)
	for _, column := range recordIndexColumns {
		if !held[column] {
			same = false
		}
	}
	if same {
		return nil
	}
	if _, err := s.db.Exec("DROP TABLE record_fts"); err != nil {
		return err
	}
	if _, err := s.db.Exec(schemaSQL); err != nil {
		return err
	}
	// The recreated index has none of record_pieces' existing rows; a later
	// DELETE FROM record_fts finds it corrupt unless it is rebuilt.
	if _, err := s.db.Exec(`INSERT INTO record_fts(record_fts) VALUES('rebuild')`); err != nil {
		return err
	}

	return s.SetSetting(RecordIndexBuilt, "")
}

// migrateRecordPieces moves the rows of a self-contained record_fts into
// record_pieces and makes record_fts an index over it. It does nothing once
// record_fts reads from record_pieces.
func (s *Store) migrateRecordPieces() error {
	var def string
	err := s.db.QueryRow(
		`SELECT sql FROM sqlite_master WHERE type = 'table' AND name = 'record_fts'`).Scan(&def)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	// schemaSQL writes "content = 'record_pieces'" with spaces.
	if strings.Contains(strings.ReplaceAll(def, " ", ""), "content=") {
		return nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	if err := func() error {
		if _, err := tx.Exec(
			`CREATE TEMP TABLE record_fts_old AS
			 SELECT title, heading, body, hit, id, kind, task, at, retrieved, rowid AS old_rowid
			 FROM record_fts`); err != nil {
			return err
		}
		if _, err := tx.Exec(`DROP TABLE record_fts`); err != nil {
			return err
		}
		if _, err := tx.Exec(schemaSQL); err != nil {
			return err
		}
		if _, err := tx.Exec(
			`INSERT INTO record_pieces (title, heading, body, hit, id, kind, task, at, retrieved)
			 SELECT title, heading, body, hit, id, kind, task, at, retrieved
			 FROM record_fts_old ORDER BY old_rowid`); err != nil {
			return err
		}
		if _, err := tx.Exec(
			`INSERT INTO record_fts (rowid, title, heading, body, hit, id, kind, task, at, retrieved)
			 SELECT seq, title, heading, body, hit, id, kind, task, at, retrieved FROM record_pieces`,
		); err != nil {
			return err
		}
		_, err := tx.Exec(`DROP TABLE record_fts_old`)
		return err
	}(); err != nil {
		tx.Rollback()
		return err
	}
	return tx.Commit()
}
