package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const (
	EventStandingDeleted = "standing.deleted"

	EventPreferenceFiled = "preferences.filed"

	EventPreferencesHandEdited = "preferences.hand_edited"
)

// DeleteStandingDocument deletes a subject's row, its file and its passages in
// the index. It answers the document, its file as it stood, and its path.
func (s *Store) DeleteStandingDocument(id string) (StandingDocument, string, string, error) {
	// The delete holds the tree and reindexes, so it runs inside one transaction.
	if !s.inTx() {
		var d StandingDocument
		var raw, path string
		err := s.Tx(func(tx *Store) error {
			var err error
			d, raw, path, err = tx.DeleteStandingDocument(id)
			return err
		})
		return d, raw, path, err
	}
	d, err := s.GetStandingDocument(id)
	if err != nil {
		return StandingDocument{}, "", "", err
	}
	if d.ID == OwnerID || !SubjectKind(d.Kind) {
		return d, "", "", fmt.Errorf("%s is not a subject, and only a subject is deleted", id)
	}
	raw, path := RenderDocument(d), ""
	if s.treeOn() {
		held, release := s.holdTree()
		defer release()
		where, err := held.treeIndex()
		if err != nil {
			return d, "", "", err
		}
		path = where[d.ID]
		if path != "" {
			kept := []undoFile{held.keep(path)}
			if kept[0].held {
				raw = string(kept[0].raw)
			}
			err := os.Remove(filepath.Join(held.memoryRoot(), filepath.FromSlash(path)))
			if err != nil && !errors.Is(err, fs.ErrNotExist) {
				return d, "", "", err
			}
			held.dropEmpty(path)
			delete(where, d.ID)
			held.tree.pending[path] = held.apart
			held.onRollback(func() { held.restore(kept, d.ID, path) })
		}
	}
	if _, err := s.q.Exec("DELETE FROM standing_documents WHERE id = ?", d.ID); err != nil {
		return d, "", "", err
	}
	return d, raw, path, s.reindex(d.ID, nil)
}

// recordOverwrite records a hand edit of a document's file before a write
// replaces it, so the owner's words stay in the record.
func (s *Store) recordOverwrite(id string) {
	where, err := s.treeIndex()
	if err != nil || where[id] == "" {
		return
	}
	path := where[id]
	raw, err := os.ReadFile(filepath.Join(s.memoryRoot(), filepath.FromSlash(path)))
	if err != nil {
		return
	}
	file, _, ok := parseDocument(string(raw))
	if !ok || file.ID != id {
		return
	}
	row, err := s.GetStandingDocument(id)
	if err != nil || !Filed(row) {
		return
	}
	fields := contentDiffers(row, file)
	if len(fields) == 0 {
		return
	}
	_ = s.Append(EventStandingHandEdited, EventIDs{StandingID: id}, map[string]any{
		"id": id, "title": row.Title, "path": path, "version": row.Version,
		"fields": fields, "by": "owner", "text": string(raw), "overwritten": true,
	})
}

// readBackPreferenceEdits records each preference file changed in the tree
// and not committed, whose text is not what a pass last filed for it. It
// answers the paths to commit as the owner's.
func (s *Store) readBackPreferenceEdits() []string {
	root := s.memoryRoot()
	if _, err := exec.LookPath("git"); err != nil {
		return nil
	}
	if _, err := os.Stat(filepath.Join(root, ".git")); err != nil {
		return nil
	}
	status, err := git(root, "status", "--porcelain", "--untracked-files=all", "--",
		PreferencesDir)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, line := range strings.Split(status, "\n") {
		if len(line) < 4 {
			continue
		}
		path := strings.Trim(strings.TrimSpace(line[3:]), `"`)
		if !strings.HasSuffix(path, ".md") {
			continue
		}
		if _, pending := s.tree.pending[path]; pending {
			continue
		}
		rel := strings.TrimPrefix(path, PreferencesDir+"/")
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(path)))
		gone := errors.Is(err, fs.ErrNotExist)
		if err != nil && !gone {
			continue
		}
		file := ParsePreferenceFile(string(raw))
		if file.ID == "" {
			file.ID = strings.TrimSuffix(strings.ReplaceAll(rel, "/", "-"), ".md")
		}
		if !gone && s.lastFiled(file.ID) == string(raw) {
			continue
		}
		was, _ := git(root, "show", "HEAD:"+path)
		payload := map[string]any{"id": file.ID, "path": path, "text": string(raw),
			"was": was, "by": "owner"}
		if gone {
			payload["deleted"] = true
		}
		if err := s.Append(EventPreferencesHandEdited, EventIDs{}, payload); err != nil {
			continue
		}
		if gone {
			_ = s.reindex(file.ID, nil)
		} else {
			file.Path = rel
			_ = s.indexPreference(file)
		}
		out = append(out, path)
	}
	return out
}

func (s *Store) lastFiled(id string) string {
	var payload string
	if err := s.q.QueryRow(`SELECT payload FROM events WHERE type = ?
		 AND json_extract(payload, '$.id') = ? ORDER BY id DESC LIMIT 1`,
		EventPreferenceFiled, id).Scan(&payload); err != nil {
		return ""
	}
	var filed struct {
		Text string `json:"text"`
	}
	_ = json.Unmarshal([]byte(payload), &filed)
	return filed.Text
}
