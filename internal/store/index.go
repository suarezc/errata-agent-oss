package store

import (
	"database/sql"
	"errors"
	"strings"
)

const KindOnePager = "structural-facts"

const OnePagerTitle = "Structural facts about the owner"

func IndexTitle(kind string) string {
	if kind == KindOnePager {
		return OnePagerTitle
	}
	return ""
}

func (s *Store) Index(kind string) (StandingDocument, error) {
	d, err := scanStanding(s.q.QueryRow(
		"SELECT "+standingColumns+" FROM standing_documents WHERE kind = ?"+
			" ORDER BY id ASC LIMIT 1", kind))
	if err == sql.ErrNoRows {
		return StandingDocument{}, notFound("no %s index has been written yet", kind)
	}
	return d, err
}

func (s *Store) WriteIndex(kind, notes string) (StandingDocument, bool, error) {
	notes = strings.TrimSpace(notes)
	existing, err := s.Index(kind)
	if errors.Is(err, ErrNotFound) {
		d, err := s.CreateStandingDocument(StandingInput{
			Title: IndexTitle(kind), Notes: notes, Kind: kind,
		})
		return d, err == nil, err
	}
	if err != nil {
		return StandingDocument{}, false, err
	}
	d, changed, err := s.UpdateStandingDocument(existing.ID, StandingUpdate{Notes: &notes})
	return d, len(changed) > 0, err
}
