package store

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const IDBackfillDone = "id_backfill_done"

const IDBackfillVersion = "1"

func oldToNewID(kind, oldID string, at time.Time) string {
	sum := sha256.Sum256([]byte(kind + "\x00" + oldID))
	var tail [10]byte
	copy(tail[:], sum[:])
	return kind + "-" + ulidText(at.UTC().UnixMilli(), tail)
}

func stampedAt(text string) time.Time {
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(text))
	if err != nil {
		return time.UnixMilli(0).UTC()
	}
	return at
}

var idTables = []struct{ table, prefix string }{
	{"standing_documents", seqStanding},
	{"environments", seqEnvironment},
	{"tasks", seqTask},
	{"steps", seqStep},
	{"artifacts", seqArtifact},
	{"proposals", seqProposal},
	{"credentials", seqCredential},
	{"accounts", seqCredential},
	{"provider_keys", seqCredential},
	{"vault_items", seqVaultItem},
	{"memories", seqMemory},
	{"notes", seqNote},
	{"shares", seqShare},
	{"ledger", seqLedger},
}

var idColumns = []struct{ table, column string }{
	{"standing_documents", "id"},
	{"environments", "id"},
	{"tasks", "id"}, {"tasks", "environment_id"}, {"tasks", "after_task_id"},
	{"steps", "id"}, {"steps", "task_id"}, {"steps", "proposal_id"},
	{"artifacts", "id"}, {"artifacts", "task_id"}, {"artifacts", "step_id"},
	{"proposals", "id"}, {"proposals", "task_id"}, {"proposals", "step_id"},
	{"proposals", "artifact_id"}, {"proposals", "reidentifies"},
	{"credentials", "id"}, {"accounts", "id"}, {"provider_keys", "id"},
	{"vault_items", "id"},
	{"memories", "id"}, {"memories", "environment_id"}, {"memories", "task_id"},
	{"notes", "id"}, {"notes", "task_id"}, {"notes", "step_id"},
	{"notes", "artifact_id"},
	{"shares", "id"}, {"shares", "artifact_id"},
	{"ledger", "id"}, {"ledger", "anchor"}, {"ledger", "task_id"},
	{"events", "environment_id"}, {"events", "standing_id"}, {"events", "task_id"},
	{"events", "step_id"}, {"events", "artifact_id"},
	{"boxes", "task_id"}, {"boxes", "step_id"},
	{"outbox", "task_id"},
	{"transcript_lines", "task_id"}, {"transcript_lines", "step_id"},
	{"messages", "task_id"},
}

var idListColumns = []struct{ table, key, column, sep string }{
	{"steps", "id", "inputs", ""},
	{"steps", "id", "depends", ""},
	{"proposals", "id", "evidence", ""},
	{"standing_documents", "id", "sources", ""},
	{"ledger", "id", "blocked_by", ""},
	{"messages", "observation_id", "pictures", " "},
}

var idJSONColumns = []struct{ table, key, column string }{
	{"events", "id", "payload"},
	{"steps", "id", "meta"},
	{"artifacts", "id", "meta"},
}

var idFields = map[string]bool{
	"id": true, "taskId": true, "stepId": true, "artifactId": true,
	"standingId": true, "environmentId": true, "proposalId": true,
	"artifact": true, "share": true, "proposal": true, "entry": true,
	"step": true, "media": true, "from": true, "printedFrom": true,
	"after": true, "anchor": true, "blockedBy": true, "evidence": true,
	"sources": true, "sourceIds": true, "inputs": true, "depends": true,
}

func (s *Store) backfillIDs() error {
	done, _, err := s.Setting(IDBackfillDone)
	if err != nil {
		return err
	}
	if version, _, found := strings.Cut(strings.TrimSpace(done), " "); found &&
		version == IDBackfillVersion {
		return nil
	}
	return s.Tx(func(tx *Store) error { return tx.rewriteIDs() })
}

func (s *Store) rewriteIDs() error {

	if _, err := s.q.Exec("PRAGMA defer_foreign_keys = 1"); err != nil {
		return err
	}
	alias, err := s.aliasOldIDs()
	if err != nil {
		return err
	}
	if len(alias) == 0 {
		return s.SetSetting(IDBackfillDone, IDBackfillVersion+" "+now())
	}
	for _, c := range idColumns {
		if _, err := s.q.Exec(fmt.Sprintf(
			`UPDATE %s SET %s = (SELECT new FROM id_aliases WHERE old = %s.%s)
			  WHERE %s IN (SELECT old FROM id_aliases)`,
			c.table, c.column, c.table, c.column, c.column)); err != nil {
			return fmt.Errorf("backfill %s.%s: %w", c.table, c.column, err)
		}
	}
	if err := s.rewriteIDLists(alias); err != nil {
		return err
	}
	if err := s.rewriteIDJSON(alias); err != nil {
		return err
	}

	if err := s.SetSetting(RecordIndexBuilt, ""); err != nil {
		return err
	}
	return s.SetSetting(IDBackfillDone, IDBackfillVersion+" "+now())
}

func (s *Store) aliasOldIDs() (map[string]string, error) {
	alias := map[string]string{}
	for _, t := range idTables {
		kind, ok := word[t.prefix]
		if !ok {
			return nil, fmt.Errorf("store: no kind word for id prefix %q", t.prefix)
		}
		shape := regexp.MustCompile(`^` + t.prefix + `[0-9]+$`)
		rows, err := s.q.Query("SELECT id, created_at FROM " + t.table)
		if err != nil {
			return nil, err
		}
		found := map[string]string{}
		for rows.Next() {
			var id, at string
			if err := rows.Scan(&id, &at); err != nil {
				rows.Close()
				return nil, err
			}
			if shape.MatchString(id) {
				found[id] = oldToNewID(kind, id, stampedAt(at))
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
		for old, id := range found {
			if _, err := s.q.Exec(
				"INSERT INTO id_aliases (old, new) VALUES (?, ?) ON CONFLICT DO NOTHING", old, id); err != nil {
				return nil, err
			}
			alias[old] = id
		}
	}
	return alias, nil
}

func (s *Store) rewriteIDLists(alias map[string]string) error {
	for _, c := range idListColumns {
		rows, err := s.q.Query(fmt.Sprintf("SELECT %s, %s FROM %s", c.key, c.column, c.table))
		if err != nil {
			return err
		}
		moved := map[any]string{}
		for rows.Next() {
			var key any
			var text string
			if err := rows.Scan(&key, &text); err != nil {
				rows.Close()
				return err
			}
			if to, changed := rewrittenList(text, c.sep, alias); changed {
				moved[key] = to
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for key, text := range moved {
			if _, err := s.q.Exec(fmt.Sprintf("UPDATE %s SET %s = ? WHERE %s = ?",
				c.table, c.column, c.key), text, key); err != nil {
				return err
			}
		}
	}
	return nil
}

func rewrittenList(text, sep string, alias map[string]string) (string, bool) {
	held, changed := []string{}, false
	if sep == "" {
		held = parseList(text)
	} else if strings.TrimSpace(text) != "" {
		held = strings.Split(text, sep)
	}
	for i, id := range held {
		if to, ok := alias[id]; ok {
			held[i], changed = to, true
		}
	}
	if !changed {
		return text, false
	}
	if sep == "" {
		return jsonList(held), true
	}
	return strings.Join(held, sep), true
}

func (s *Store) rewriteIDJSON(alias map[string]string) error {
	for _, c := range idJSONColumns {
		rows, err := s.q.Query(fmt.Sprintf("SELECT %s, %s FROM %s", c.key, c.column, c.table))
		if err != nil {
			return err
		}
		moved := map[any]string{}
		for rows.Next() {
			var key any
			var text string
			if err := rows.Scan(&key, &text); err != nil {
				rows.Close()
				return err
			}
			if to, changed := rewrittenJSON(text, alias); changed {
				moved[key] = to
			}
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}
		for key, text := range moved {
			if _, err := s.q.Exec(fmt.Sprintf("UPDATE %s SET %s = ? WHERE %s = ?",
				c.table, c.column, c.key), text, key); err != nil {
				return err
			}
		}
	}
	return nil
}

func rewrittenJSON(text string, alias map[string]string) (string, bool) {
	decoder := json.NewDecoder(strings.NewReader(text))
	decoder.UseNumber()
	var held any
	if err := decoder.Decode(&held); err != nil {
		return text, false
	}
	walked, changed := walkIDs(held, "", alias)
	if !changed {
		return text, false
	}
	encoded, err := json.Marshal(walked)
	if err != nil {
		return text, false
	}
	return string(encoded), true
}

func walkIDs(node any, field string, alias map[string]string) (any, bool) {
	switch held := node.(type) {
	case map[string]any:
		changed := false
		for key, item := range held {
			next, moved := walkIDs(item, key, alias)
			if moved {
				held[key], changed = next, true
			}
		}
		return held, changed
	case []any:
		changed := false
		for i, item := range held {
			next, moved := walkIDs(item, field, alias)
			if moved {
				held[i], changed = next, true
			}
		}
		return held, changed
	case string:
		if to, ok := alias[held]; ok && idFields[field] {
			return to, true
		}
	}
	return node, false
}

func (s *Store) ResolveID(id string) string {
	id = strings.TrimSpace(id)
	var to string
	if err := s.q.QueryRow(
		"SELECT new FROM id_aliases WHERE old = ?", id).Scan(&to); err != nil {
		return id
	}
	return to
}
