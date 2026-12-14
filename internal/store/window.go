package store

import "database/sql"

type Window struct {
	Items      string
	Memo       string
	Generation int
}

func (s *Store) LoadWindow(channel string) (Window, bool, error) {
	var w Window
	err := s.q.QueryRow(
		"SELECT items, memo, generation FROM windows WHERE channel = ?",
		channel).Scan(&w.Items, &w.Memo, &w.Generation)
	if err == sql.ErrNoRows {
		return Window{}, false, nil
	}
	if err != nil {
		return Window{}, false, err
	}
	return w, true, nil
}

func (s *Store) SaveWindow(channel string, w Window) error {
	_, err := s.q.Exec(
		`INSERT INTO windows (channel, items, memo, generation, updated_at)
		 VALUES (?, ?, ?, ?, ?)
		 ON CONFLICT(channel) DO UPDATE SET
		   items = excluded.items, memo = excluded.memo,
		   generation = excluded.generation, updated_at = excluded.updated_at`,
		channel, w.Items, w.Memo, w.Generation,
		now())
	return err
}
