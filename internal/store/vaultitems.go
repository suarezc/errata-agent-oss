package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"sort"
	"strings"
)

const vaultItemColumns = "id, kind, name, created_at, updated_at"

type VaultItem struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	CreatedAt string `json:"createdAt"`
	UpdatedAt string `json:"updatedAt"`
}

func scanVaultItem(sc interface{ Scan(...any) error }) (VaultItem, error) {
	var v VaultItem
	err := sc.Scan(&v.ID, &v.Kind, &v.Name, &v.CreatedAt, &v.UpdatedAt)
	return v, err
}

func (s *Store) SetVaultItem(kind, name string, fields map[string]string,
	drop ...string) (VaultItem, error) {

	kind, name = strings.TrimSpace(kind), strings.TrimSpace(name)
	if kind == "" {
		return VaultItem{}, errors.New("a vault item needs a kind")
	}
	if name == "" {
		return VaultItem{}, errors.New("a vault item needs a name to be addressed by")
	}
	if len(fields) == 0 {
		return VaultItem{}, errors.New("a vault item needs something in it")
	}
	var item VaultItem
	err := s.Tx(func(tx *Store) error {
		held := map[string]string{}
		var raw string
		err := tx.q.QueryRow(
			`SELECT id, created_at, fields FROM vault_items WHERE kind = ? AND name = ?`,
			kind, name).Scan(&item.ID, &item.CreatedAt, &raw)
		switch {
		case err == sql.ErrNoRows:
			item.ID, err = tx.nextID(seqVaultItem)
			if err != nil {
				return err
			}
			item.CreatedAt = now()
		case err != nil:
			return err
		default:
			if raw, err = tx.unseal("vault_items", item.ID, raw); err != nil {
				return err
			}
			_ = json.Unmarshal([]byte(raw), &held)
		}
		if held == nil {
			held = map[string]string{}
		}
		for key, value := range fields {
			key = strings.TrimSpace(key)
			if key == "" || strings.TrimSpace(value) == "" {
				continue
			}
			held[key] = value
		}
		for _, key := range drop {
			delete(held, strings.TrimSpace(key))
		}
		encoded, err := json.Marshal(held)
		if err != nil {
			return err
		}
		sealed, err := tx.seal("vault_items", item.ID, string(encoded))
		if err != nil {
			return err
		}
		item.Kind, item.Name, item.UpdatedAt = kind, name, now()
		_, err = tx.q.Exec(
			`INSERT INTO vault_items (id, kind, name, fields, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?)
			 ON CONFLICT(id) DO UPDATE SET fields = excluded.fields,
			   updated_at = excluded.updated_at`,
			item.ID, item.Kind, item.Name, sealed, item.CreatedAt, item.UpdatedAt)
		return err
	})
	if err != nil {
		return VaultItem{}, err
	}
	return item, nil
}

func (s *Store) ListVaultItems() ([]VaultItem, error) {
	rows, err := s.q.Query("SELECT " + vaultItemColumns +
		" FROM vault_items ORDER BY created_at ASC, id ASC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []VaultItem{}
	for rows.Next() {
		item, err := scanVaultItem(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

func (s *Store) GetVaultItem(id string) (VaultItem, error) {
	item, err := scanVaultItem(s.q.QueryRow(
		"SELECT "+vaultItemColumns+" FROM vault_items WHERE id = ?", strings.TrimSpace(id)))
	if err == sql.ErrNoRows {
		return VaultItem{}, notFound("vault item not found: %s", id)
	}
	return item, err
}

func (s *Store) VaultFields(kind, name string) (map[string]string, bool, error) {
	var id, raw string
	err := s.q.QueryRow(
		`SELECT id, fields FROM vault_items WHERE kind = ? AND name = ?`,
		strings.TrimSpace(kind), strings.TrimSpace(name)).Scan(&id, &raw)
	if err == sql.ErrNoRows {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if raw, err = s.unseal("vault_items", id, raw); err != nil {
		return nil, false, err
	}
	fields := map[string]string{}
	if err := json.Unmarshal([]byte(raw), &fields); err != nil {
		return nil, false, err
	}
	return fields, true, nil
}

func (s *Store) VaultFieldNames(kind, name string) ([]string, bool, error) {
	fields, found, err := s.VaultFields(kind, name)
	if err != nil || !found {
		return nil, found, err
	}
	names := make([]string, 0, len(fields))
	for key := range fields {
		names = append(names, key)
	}
	sort.Strings(names)
	return names, true, nil
}

func (s *Store) DeleteVaultItem(id string) (VaultItem, error) {
	item, err := s.GetVaultItem(id)
	if err != nil {
		return VaultItem{}, err
	}
	if _, err := s.q.Exec("DELETE FROM vault_items WHERE id = ?", item.ID); err != nil {
		return VaultItem{}, err
	}
	return item, nil
}
