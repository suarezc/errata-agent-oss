package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func sealedStore(t *testing.T, dir string) *Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

func TestASavedSecretIsNotReadableInTheDatabaseFile(t *testing.T) {
	dir := t.TempDir()
	s := sealedStore(t, dir)
	if _, err := s.SetNamedAccount("shop", "shop.example", "pat@shop.example", "hunter2-plain"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetVaultItem("card", "visa", map[string]string{"number": "4242424242424242"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetProviderKey("anthropic", "main", "sk-plain-provider-key"); err != nil {
		t.Fatal(err)
	}
	for _, c := range sealedColumns {
		rows, err := s.db.Query("SELECT " + c.column + " FROM " + c.table)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			var stored string
			if err := rows.Scan(&stored); err != nil {
				t.Fatal(err)
			}
			if stored != "" && !strings.HasPrefix(stored, sealedPrefix) {
				t.Errorf("%s.%s holds %q, which is not sealed", c.table, c.column, stored)
			}
		}
		rows.Close()
	}
	login, found, err := s.NamedLogin("shop")
	if err != nil || !found || login.Password != "hunter2-plain" {
		t.Fatalf("the login read back as %q (found %v, err %v)", login.Password, found, err)
	}
	fields, _, err := s.VaultFields("card", "visa")
	if err != nil || fields["number"] != "4242424242424242" {
		t.Fatalf("the card read back as %v (err %v)", fields, err)
	}
	if key, _, err := s.ProviderKeySecret("anthropic"); err != nil || key != "sk-plain-provider-key" {
		t.Fatalf("the provider key read back as %q (err %v)", key, err)
	}
	if key, _, err := ReadProviderKeySecret(filepath.Join(dir, DBFile), "anthropic"); err != nil || key != "sk-plain-provider-key" {
		t.Fatalf("the read-only reader gave %q (err %v)", key, err)
	}
}

func TestTheKeyFileIsMadeOnceAndReadableByItsOwnerAlone(t *testing.T) {
	dir := t.TempDir()
	s := sealedStore(t, dir)
	path := filepath.Join(dir, VaultKeyFile)
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Errorf("the key file has mode %o, want 600", mode)
	}
	if s.VaultKeyFrom() != path {
		t.Errorf("the key is reported as read from %q", s.VaultKeyFrom())
	}
	first, _ := os.ReadFile(path)
	s.Close()
	sealedStore(t, dir)
	if second, _ := os.ReadFile(path); string(first) != string(second) {
		t.Error("opening the record again changed the key file")
	}
}

func TestARecordSealedWithOneKeyRefusesAnother(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(EnvVaultKey, strings.Repeat("11", 32))
	s := sealedStore(t, dir)
	if _, err := s.SetNamedAccount("shop", "shop.example", "pat", "hunter2-plain"); err != nil {
		t.Fatal(err)
	}
	if s.VaultKeyFrom() != EnvVaultKey {
		t.Errorf("the key is reported as read from %q", s.VaultKeyFrom())
	}
	if _, err := os.Stat(filepath.Join(dir, VaultKeyFile)); !os.IsNotExist(err) {
		t.Error("a key file was written though the environment gave the key")
	}
	s.Close()

	t.Setenv(EnvVaultKey, strings.Repeat("22", 32))
	if _, err := Open(dir); !errors.Is(err, ErrVaultKey) {
		t.Fatalf("opening with another key gave %v, want ErrVaultKey", err)
	}
	t.Setenv(EnvVaultKey, "short")
	if _, err := Open(dir); err == nil || !strings.Contains(err.Error(), "64 hex") {
		t.Fatalf("a malformed key gave %v", err)
	}
}

func TestSecretsStoredBeforeSealingAreSealedWhenTheRecordOpens(t *testing.T) {
	dir := t.TempDir()
	s := sealedStore(t, dir)
	if _, err := s.SetNamedAccount("shop", "shop.example", "pat", "placeholder"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE accounts SET secret = 'old-plain-password'`); err != nil {
		t.Fatal(err)
	}
	s.Close()

	s = sealedStore(t, dir)
	var stored string
	if err := s.db.QueryRow(`SELECT secret FROM accounts`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, sealedPrefix) {
		t.Errorf("the old row still holds %q", stored)
	}
	if login, _, err := s.NamedLogin("shop"); err != nil || login.Password != "old-plain-password" {
		t.Fatalf("the old password read back as %q (err %v)", login.Password, err)
	}
}

func TestASealedValueDoesNotOpenInAnotherRowOrTable(t *testing.T) {
	s := sealedStore(t, t.TempDir())
	sealed, err := s.seal("accounts", "credential-1", "hunter2-plain")
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := s.unseal("accounts", "credential-1", sealed); err != nil || plain != "hunter2-plain" {
		t.Fatalf("the value did not open in its own row: %q, %v", plain, err)
	}
	if _, err := s.unseal("provider_keys", "credential-1", sealed); !errors.Is(err, ErrVaultKey) {
		t.Errorf("a value sealed for accounts opened for provider_keys: %v", err)
	}
	if _, err := s.unseal("accounts", "credential-2", sealed); !errors.Is(err, ErrVaultKey) {
		t.Errorf("a value sealed for one row opened for another: %v", err)
	}
}

func TestASecretPutInTheDatabaseInTheClearIsNotUsed(t *testing.T) {
	s := sealedStore(t, t.TempDir())
	if _, err := s.SetNamedAccount("shop", "shop.example", "pat", "hunter2-plain"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.db.Exec(`UPDATE accounts SET secret = 'swapped-in-the-clear'`); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.NamedLogin("shop"); !errors.Is(err, ErrUnsealed) {
		t.Fatalf("a password swapped in the clear was read: %v", err)
	}
}

func TestTheSessionKeysAreSealed(t *testing.T) {
	s := sealedStore(t, t.TempDir())
	if err := s.SetSetting("owner.key", "the-signing-key"); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := s.db.QueryRow(`SELECT value FROM settings WHERE key = 'owner.key'`).Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(stored, sealedPrefix) {
		t.Errorf("the session key is stored as %q", stored)
	}
	if value, _, err := s.Setting("owner.key"); err != nil || value != "the-signing-key" {
		t.Fatalf("the session key read back as %q (err %v)", value, err)
	}
}
