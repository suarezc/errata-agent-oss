package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const providerKeyColumns = "id, provider, label, created_at"

type ProviderKey struct {
	ID        string `json:"id"`
	Provider  string `json:"provider"`
	Label     string `json:"label"`
	CreatedAt string `json:"createdAt"`
}

func scanProviderKey(sc interface{ Scan(...any) error }) (ProviderKey, error) {
	var k ProviderKey
	err := sc.Scan(&k.ID, &k.Provider, &k.Label, &k.CreatedAt)
	return k, err
}

func (s *Store) SetProviderKey(provider, label, secret string) (ProviderKey, error) {
	if strings.TrimSpace(provider) == "" {
		return ProviderKey{}, errors.New("a provider key needs a provider")
	}
	if strings.TrimSpace(secret) == "" {
		return ProviderKey{}, errors.New("a provider key needs a secret")
	}
	var id string
	err := s.q.QueryRow(
		`SELECT id FROM provider_keys WHERE provider = ?
		 ORDER BY created_at DESC, id DESC LIMIT 1`, provider).Scan(&id)
	switch {
	case err == sql.ErrNoRows:
		id, err = s.nextID(seqCredential)
		if err != nil {
			return ProviderKey{}, err
		}
		if secret, err = s.seal("provider_keys", id, secret); err != nil {
			return ProviderKey{}, err
		}
		k := ProviderKey{ID: id, Provider: provider, Label: label, CreatedAt: now()}
		_, err = s.q.Exec(
			`INSERT INTO provider_keys (id, provider, label, secret, created_at)
			 VALUES (?, ?, ?, ?, ?)`, k.ID, k.Provider, k.Label, secret, k.CreatedAt)
		return k, err
	case err != nil:
		return ProviderKey{}, err
	}
	if secret, err = s.seal("provider_keys", id, secret); err != nil {
		return ProviderKey{}, err
	}
	k := ProviderKey{ID: id, Provider: provider, Label: label, CreatedAt: now()}
	_, err = s.q.Exec(
		"UPDATE provider_keys SET label = ?, secret = ?, created_at = ? WHERE id = ?",
		k.Label, secret, k.CreatedAt, id)
	return k, err
}

func (s *Store) ProviderKeySecret(provider string) (string, bool, error) {
	var id, secret string
	err := s.q.QueryRow(
		`SELECT id, secret FROM provider_keys WHERE provider = ?
		 ORDER BY created_at DESC, id DESC LIMIT 1`, provider).Scan(&id, &secret)
	if err == sql.ErrNoRows {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	secret, err = s.unseal("provider_keys", id, secret)
	return secret, err == nil, err
}

// ReadProviderKeySecret reads the newest secret for provider from the record at
// path without opening a Store: the file is opened read-only, no migration runs
// and the memory tree is not touched. A record with no provider_keys table has none.
func ReadProviderKeySecret(path, provider string) (string, bool, error) {
	if _, err := os.Stat(path); err != nil {
		return "", false, err
	}
	db, err := sql.Open("sqlite", readOnlyDSN(path))
	if err != nil {
		return "", false, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	var id, secret string
	err = db.QueryRow(
		`SELECT id, secret FROM provider_keys WHERE provider = ?
		 ORDER BY created_at DESC, id DESC LIMIT 1`, provider).Scan(&id, &secret)
	switch {
	case err == sql.ErrNoRows:
		return "", false, nil
	case err != nil && strings.Contains(err.Error(), "no such table"):
		return "", false, nil
	case err != nil:
		return "", false, err
	}
	key, err := vaultSealer(filepath.Dir(path), false)
	if err != nil {
		return "", false, err
	}
	// A record no server has opened since sealing existed holds the key in the clear.
	secret, err = key.open("provider_keys", id, secret, true)
	return secret, err == nil, err
}

func (s *Store) ListProviderKeys() ([]ProviderKey, error) {
	rows, err := s.q.Query("SELECT " + providerKeyColumns +
		" FROM provider_keys ORDER BY created_at ASC, id ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ProviderKey{}
	for rows.Next() {
		k, err := scanProviderKey(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, k)
	}
	return out, rows.Err()
}

func (s *Store) DeleteProviderKeys(provider string) (int, error) {
	if strings.TrimSpace(provider) == "" {
		return 0, errors.New("logout needs a provider to forget")
	}
	result, err := s.q.Exec("DELETE FROM provider_keys WHERE provider = ?", provider)
	if err != nil {
		return 0, err
	}
	removed, err := result.RowsAffected()
	return int(removed), err
}
