package store

import (
	"path"
)

const (
	EventStandingNormalized = "standing.normalized"

	EventMemoryTaxonomy = "memory.taxonomy"

	EventMemoryTaxonomyFailed = "memory.taxonomy_failed"
)

const TaxonomyMessage = "The taxonomy"

type taxonomyRow struct {
	doc      StandingDocument
	archived bool
}

func (s *Store) settleTaxonomy() {
	_, _ = s.ReadBackEdits()
	held, release := s.holdTree()
	defer release()
	rows, files, err := held.taxonomy()
	if err != nil {
		_ = held.Append(EventMemoryTaxonomyFailed, EventIDs{}, map[string]any{
			"rows": rows, "files": len(files), "why": err.Error(),
		})
	}
	if rows == 0 && len(files) == 0 {
		return
	}
	_ = held.Append(EventMemoryTaxonomy, EventIDs{}, map[string]any{
		"rows": rows, "files": len(files), "paths": files,
	})
	if held.treeOn() {
		held.commitNoting(TaxonomyMessage, files)
	}
}

func (s *Store) taxonomy() (int, []string, error) {
	rows, err := s.taxonomyRows()
	if err != nil {
		return 0, nil, err
	}
	tree := s.treeOn()
	filed := map[string]treeFile{}
	if tree {
		s.tree.where = nil
		where, err := s.treeIndex()
		if err != nil {
			return 0, nil, err
		}
		scanned, err := s.scanTree()
		if err != nil {
			return 0, nil, err
		}
		for _, file := range scanned {
			if where[file.doc.ID] == file.path {
				filed[file.doc.ID] = file
			}
		}
	}
	normalized := 0
	for _, row := range rows {
		target := row.doc
		kind, typ := NormalKind(row.doc.Kind)
		target.Kind = kind
		if !ValidStatus(target.Status) {
			target.Status = StatusActive
		}
		if row.archived {
			target.Status = StatusCompleted
		}
		if row.doc.ID == OwnerID {
			target.Kind, target.Status = KindPerson, StatusActive
		}
		file, present := filed[row.doc.ID]
		if typ == "" && SubjectKind(kind) {
			typ = row.doc.Type
		}
		if typ == "" && present && !file.legacy && SubjectKind(kind) {
			typ = file.doc.Type
		}
		target.Type = typ
		rowMoved := row.archived || target.Kind != row.doc.Kind || target.Status != row.doc.Status
		fileMoved := tree && Filed(target) && present && (file.legacy ||
			path.Dir(file.path) != path.Dir(placeJoin(documentPlace(target))))
		if !rowMoved && !fileMoved {
			continue
		}
		if err := s.Tx(func(tx *Store) error {
			placed, err := tx.throughFile(target, tx.foldRow)
			if err != nil {
				return err
			}
			if !rowMoved {
				return nil
			}
			return tx.Append(EventStandingNormalized, EventIDs{StandingID: placed.ID},
				map[string]any{
					"id": placed.ID, "title": placed.Title, "was": row.doc.Kind,
					"archived": row.archived, "kind": placed.Kind, "type": placed.Type,
					"status": placed.Status,
				})
		}); err != nil {
			if !tree {
				return normalized, nil, err
			}
			return normalized, s.takePending(), err
		}
		if rowMoved {
			normalized++
		}
	}
	if !tree {
		return normalized, nil, nil
	}
	return normalized, s.takePending(), nil
}

func (s *Store) taxonomyRows() ([]taxonomyRow, error) {
	rows, err := s.q.Query("SELECT " + standingColumns + ", archived FROM standing_documents" +
		" ORDER BY created_at ASC, id ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []taxonomyRow{}
	for rows.Next() {
		var d StandingDocument
		var aliases string
		var archived int
		if err := rows.Scan(&d.ID, &d.Title, &d.Brief, &d.Notes, &d.Version,
			&d.Status, &d.CreatedAt, &d.UpdatedAt, &d.Kind, &aliases, &d.Type,
			&archived); err != nil {
			return nil, err
		}
		d.Aliases = parseList(aliases)
		out = append(out, taxonomyRow{doc: d, archived: archived != 0})
	}
	return out, rows.Err()
}

func (s *Store) foldRow(d StandingDocument) error {
	_, err := s.q.Exec(
		`UPDATE standing_documents SET kind = ?, status = ?, type = ?, archived = 0 WHERE id = ?`,
		d.Kind, d.Status, d.Type, d.ID)
	return err
}
