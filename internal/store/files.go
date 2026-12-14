package store

import "strings"

// FindFiles lists artifacts that hold a file, newest first. Every word must appear in
// the file's name, title, description or body.
func (s *Store) FindFiles(words []string, limit int) ([]Artifact, error) {
	if limit <= 0 {
		limit = 20
	}
	query := "SELECT " + artifactColumns + " FROM artifacts WHERE " + metaText("path") + " != ''"
	args := []any{}
	for _, word := range words {
		word = strings.TrimSpace(word)
		if word == "" {
			continue
		}
		like := "%" + escapeLike(strings.ToLower(word)) + "%"
		query += ` AND (lower(title) LIKE ? ESCAPE '\' OR lower(body) LIKE ? ESCAPE '\'
			OR lower(` + metaText("name") + `) LIKE ? ESCAPE '\'
			OR lower(` + metaText("description") + `) LIKE ? ESCAPE '\')`
		args = append(args, like, like, like, like)
	}
	query += " ORDER BY created_at DESC, id DESC LIMIT ?"
	args = append(args, limit)
	return collectArtifacts(s.q.Query(query, args...))
}

func metaText(field string) string {
	return "COALESCE(CASE WHEN json_valid(meta) THEN json_extract(meta, '$." + field +
		"') END, '')"
}

func escapeLike(word string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(word)
}
