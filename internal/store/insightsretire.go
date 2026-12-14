package store

import (
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

const RetiredInsightsKind = "task-insights"

const EventInsightsRetired = "record.insights_retired"

const InsightsRetiredMessage = "The insights index retires"

func (s *Store) retiredInsightsRow() (StandingDocument, bool, error) {
	d, err := scanStanding(s.q.QueryRow(
		"SELECT "+standingColumns+" FROM standing_documents WHERE kind = ?"+
			" ORDER BY id ASC LIMIT 1", RetiredInsightsKind))
	if errors.Is(err, sql.ErrNoRows) {
		return StandingDocument{}, false, nil
	}
	return d, err == nil, err
}

func (s *Store) retiredInsightsFiles() []string {
	if !s.treeOn() {
		return nil
	}
	files, err := s.scanTree()
	if err != nil {
		return nil
	}
	out := []string{}
	for _, file := range files {
		if file.doc.Kind == RetiredInsightsKind {
			out = append(out, file.path)
		}
	}
	return out
}

func (s *Store) retireInsights() {
	held, release := s.holdTree()
	defer release()
	row, found, err := held.retiredInsightsRow()
	if err != nil {
		return
	}
	paths := held.retiredInsightsFiles()
	if !found && len(paths) == 0 {
		return
	}
	if found {
		if err := held.Tx(func(tx *Store) error {
			if err := tx.Append(EventInsightsRetired, EventIDs{}, map[string]any{
				"id": row.ID, "title": row.Title, "version": row.Version,
				"chars": len([]rune(row.Notes)), "text": row.Notes,
			}); err != nil {
				return err
			}
			if _, err := tx.q.Exec("DELETE FROM standing_documents WHERE id = ?",
				row.ID); err != nil {
				return err
			}
			return tx.reindex(row.ID, nil)
		}); err != nil {
			return
		}
	}
	if len(paths) == 0 {
		return
	}
	root := held.memoryRoot()
	for _, path := range paths {
		if err := os.Remove(filepath.Join(root, filepath.FromSlash(path))); err != nil &&
			!errors.Is(err, fs.ErrNotExist) {
			return
		}
		held.dropEmpty(path)
	}
	held.tree.where = nil
	held.commitNoting(InsightsRetiredMessage, paths)
}
