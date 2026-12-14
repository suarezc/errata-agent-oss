package store

import (
	"database/sql"
	"strings"
)

const (
	KindPerson = "person"

	KindOrganization = "organization"

	KindProject = "project"

	KindPreferences = "preferences"

	KindWorkstream = "workstream"

	KindFact = "fact"

	KindDay  = "day"
	KindWeek = "week"
)

const (
	StatusActive = "active"

	StatusCompleted = "completed"
)

const StandingWindowSize = 30

const TypeChars = 60

const OwnerID = "owner"

var subjectKinds = []string{KindPerson, KindOrganization, KindProject, KindWorkstream, KindFact}

func SubjectKinds() []string { return append([]string{}, subjectKinds...) }

func SubjectKind(kind string) bool {
	for _, known := range subjectKinds {
		if kind == known {
			return true
		}
	}
	return false
}

func knownKind(kind string) bool {
	switch kind {
	case KindOnePager, KindDay, KindWeek, KindPreferences:
		return true
	}
	return SubjectKind(kind)
}

func NormalKind(word string) (string, string) {
	word = strings.TrimSpace(word)
	if knownKind(word) {
		return word, ""
	}
	if lower := strings.ToLower(word); SubjectKind(lower) {
		return lower, ""
	}
	if word == "" {
		return KindWorkstream, ""
	}
	return KindWorkstream, cleanType(word)
}

func cleanType(word string) string {
	word = strings.Join(strings.Fields(word), " ")
	if runes := []rune(word); len(runes) > TypeChars {
		word = strings.TrimSpace(string(runes[:TypeChars]))
	}
	return word
}

func ValidStatus(status string) bool {
	return status == StatusActive || status == StatusCompleted
}

const PreferencesTitle = "How the owner wants things done"

const notListed = "kind NOT IN ('" + KindOnePager + "', '" + KindDay + "', '" +
	KindWeek + "', '" + KindPreferences + "')"

func IsRollup(kind string) bool {
	return kind == KindDay || kind == KindWeek
}

func (s *Store) StandingOfKind(kind string) ([]StandingDocument, error) {
	return s.standingKind(kind, 0)
}

func (s *Store) LatestStanding(kind string, n int) ([]StandingDocument, error) {
	return s.standingKind(kind, n)
}

func (s *Store) standingKind(kind string, limit int) ([]StandingDocument, error) {
	query := "SELECT " + standingColumns + " FROM standing_documents WHERE kind = ?" +
		" ORDER BY title DESC, id DESC"
	args := []any{strings.TrimSpace(kind)}
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []StandingDocument{}
	for rows.Next() {
		d, err := scanStanding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

func (s *Store) StandingByTitle(kind, title string) (StandingDocument, error) {
	d, err := scanStanding(s.q.QueryRow(
		"SELECT "+standingColumns+" FROM standing_documents WHERE kind = ? AND title = ?"+
			" ORDER BY id ASC LIMIT 1", strings.TrimSpace(kind), strings.TrimSpace(title)))
	if err == sql.ErrNoRows {
		return StandingDocument{}, notFound("no %s document titled %s", kind, title)
	}
	return d, err
}
