package store

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// EnvVaultKey holds the vault key as 64 hex characters. Unset, the key is
	// read from VaultKeyFile in the data directory, which is made on first use.
	EnvVaultKey  = "ERRATA_AGENT_VAULT_KEY"
	VaultKeyFile = "vault.key"

	sealedPrefix    = "sealed:v1:"
	settingVaultKey = "vault.key_check"
	vaultKeyCheck   = "errata-agent vault"
)

// ErrVaultKey is returned when the key given does not open what this record's
// vault was sealed with.
var ErrVaultKey = errors.New("the vault key does not match this record: set " + EnvVaultKey +
	" to the key it was sealed with, or put back the " + VaultKeyFile + " file that stood beside it")

// ErrUnsealed is returned for a secret found in the database in the clear
// after the record's secrets were sealed.
var ErrUnsealed = errors.New("a saved secret is stored unsealed, and the server does not use it")

// sealer encrypts the secret columns with AES-256-GCM. The table and the
// row's key are the additional data, so a sealed value moved to another row
// or another table does not open.
type sealer struct {
	aead cipher.AEAD
	from string
}

func newSealer(key []byte, from string) (*sealer, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &sealer{aead: aead, from: from}, nil
}

func bound(table, row string) []byte { return []byte(table + "\x00" + row) }

func (k *sealer) seal(table, row, plain string) (string, error) {
	if plain == "" || k == nil {
		return plain, nil
	}
	nonce := make([]byte, k.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	out := k.aead.Seal(nonce, nonce, []byte(plain), bound(table, row))
	return sealedPrefix + base64.RawStdEncoding.EncodeToString(out), nil
}

// open returns the plain value. With lenient set, a value written before
// sealing existed is returned as it stands; otherwise it is refused, so a
// value put into the database in the clear is not used.
func (k *sealer) open(table, row, stored string, lenient bool) (string, error) {
	if stored == "" {
		return "", nil
	}
	if !strings.HasPrefix(stored, sealedPrefix) {
		if lenient {
			return stored, nil
		}
		return "", ErrUnsealed
	}
	if k == nil {
		return "", ErrVaultKey
	}
	raw, err := base64.RawStdEncoding.DecodeString(strings.TrimPrefix(stored, sealedPrefix))
	if err != nil || len(raw) < k.aead.NonceSize() {
		return "", ErrVaultKey
	}
	size := k.aead.NonceSize()
	plain, err := k.aead.Open(nil, raw[:size], raw[size:], bound(table, row))
	if err != nil {
		return "", ErrVaultKey
	}
	return string(plain), nil
}

// vaultSealer reads the key from the environment, or from the key file in
// dir. With create set it makes that file when neither exists.
func vaultSealer(dir string, create bool) (*sealer, error) {
	if raw := strings.TrimSpace(os.Getenv(EnvVaultKey)); raw != "" {
		key, err := hex.DecodeString(raw)
		if err != nil || len(key) != 32 {
			return nil, fmt.Errorf("%s must be 64 hex characters (openssl rand -hex 32)", EnvVaultKey)
		}
		return newSealer(key, EnvVaultKey)
	}
	path := filepath.Join(dir, VaultKeyFile)
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		if !create {
			return nil, nil
		}
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return nil, err
		}
		f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if err != nil {
			return nil, err
		}
		if _, err := f.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
			f.Close()
			return nil, err
		}
		if err := f.Close(); err != nil {
			return nil, err
		}
		return newSealer(key, path)
	}
	if err != nil {
		return nil, err
	}
	key, err := hex.DecodeString(strings.TrimSpace(string(raw)))
	if err != nil || len(key) != 32 {
		return nil, fmt.Errorf("%s does not hold a vault key", path)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		return nil, err
	}
	return newSealer(key, path)
}

// VaultKeyFrom names where the vault key was read from: the environment
// variable, or the path of the key file.
func (s *Store) VaultKeyFrom() string {
	if s == nil || s.sealer == nil {
		return ""
	}
	return s.sealer.from
}

func (s *Store) seal(table, row, plain string) (string, error) {
	return s.sealer.seal(table, row, plain)
}

func (s *Store) unseal(table, row, stored string) (string, error) {
	return s.sealer.open(table, row, stored, false)
}

// sealedSettings are the settings that hold a key: the one owner sessions
// are signed with and the one the home page opens with.
var sealedSettings = map[string]bool{"owner.key": true, "home.key": true}

// sealedColumns are the columns that hold a secret, each with its row key.
var sealedColumns = []struct{ table, key, column string }{
	{"accounts", "id", "secret"},
	{"credentials", "id", "secret"},
	{"provider_keys", "id", "secret"},
	{"vault_items", "id", "fields"},
	{"remote_servers", "url", "access_token"},
	{"remote_servers", "url", "refresh_token"},
}

// sealVault checks the key against this record and seals every secret that
// was stored before sealing existed.
func (s *Store) sealVault() error {
	check, found, err := s.Setting(settingVaultKey)
	if err != nil {
		return err
	}
	if found {
		if plain, err := s.unseal("settings", settingVaultKey, check); err != nil || plain != vaultKeyCheck {
			return ErrVaultKey
		}
	}
	return s.Tx(func(tx *Store) error {
		for _, c := range sealedColumns {
			if err := tx.sealColumn(c.table, c.key, c.column); err != nil {
				return fmt.Errorf("sealing %s.%s: %w", c.table, c.column, err)
			}
		}
		if err := tx.sealColumn("settings", "key", "value"); err != nil {
			return fmt.Errorf("sealing settings: %w", err)
		}
		if found {
			return nil
		}
		sealed, err := tx.seal("settings", settingVaultKey, vaultKeyCheck)
		if err != nil {
			return err
		}
		return tx.SetSetting(settingVaultKey, sealed)
	})
}

func (s *Store) sealColumn(table, key, column string) error {
	rows, err := s.q.Query(fmt.Sprintf(
		`SELECT %s, %s FROM %s WHERE %s != '' AND substr(%s, 1, %d) != ?`,
		key, column, table, column, column, len(sealedPrefix)), sealedPrefix)
	if err != nil {
		return err
	}
	plain := map[string]string{}
	for rows.Next() {
		var id, value string
		if err := rows.Scan(&id, &value); err != nil {
			rows.Close()
			return err
		}
		plain[id] = value
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for id, value := range plain {
		if table == "settings" && !sealedSettings[id] {
			continue
		}
		sealed, err := s.seal(table, id, value)
		if err != nil {
			return err
		}
		if _, err := s.q.Exec(fmt.Sprintf(`UPDATE %s SET %s = ? WHERE %s = ?`, table, column, key),
			sealed, id); err != nil {
			return err
		}
	}
	return nil
}
