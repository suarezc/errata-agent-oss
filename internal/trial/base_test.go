package trial_test

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/home"
	"errata-agent/internal/model"
	"errata-agent/internal/owner"
	"errata-agent/internal/store"
	"errata-agent/internal/testsite"
	"errata-agent/internal/trial"
)

func TestTheBaseRecordIsBuiltByTheCommand(t *testing.T) {
	t.Setenv(trial.EnvBasePhone, "+15550100777")
	t.Setenv(trial.EnvBaseTimezone, "America/Chicago")
	path := filepath.Join(t.TempDir(), "gate", store.DBFile)

	built, err := trial.BuildBase(path, "")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if built.Path != path || built.Timezone != "America/Chicago" ||
		built.Owner != trial.BaseOwnerName {
		t.Fatalf("built %+v", built)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("no record at %s: %v", path, err)
	}

	db, err := store.Open(filepath.Dir(path))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()

	site, found, err := db.NamedLogin(store.AccountName(testsite.Host, testsite.TestEmail))
	if err != nil || !found {
		t.Fatalf("no %s account: %v", testsite.Host, err)
	}
	if site.Username != testsite.TestEmail || site.Password != testsite.TestPassword {
		t.Fatalf("the site login is not the one the fixture site knows")
	}
	mine, found, err := db.NamedLogin(trial.BaseOwnerLoginName)
	if err != nil || !found {
		t.Fatalf("no login named %q: %v", trial.BaseOwnerLoginName, err)
	}
	if mine.Host != testsite.Host || mine.Username != trial.BaseOwnerEmail ||
		mine.Password != trial.BaseOwnerLoginPassword {
		t.Fatalf("the owner's own login = %+v", mine)
	}
	twilio, found, err := db.NamedLogin(whatsapp.IntegrationTwilio)
	if err != nil || !found {
		t.Fatalf("no %s account: %v", whatsapp.IntegrationTwilio, err)
	}
	if twilio.Username != trial.BaseTwilioSID || twilio.Password != trial.BaseTwilioToken {
		t.Fatalf("the Twilio account is not the placeholder pair")
	}

	profile, err := db.GetOwner()
	if err != nil {
		t.Fatalf("owner: %v", err)
	}
	if profile.Phone != "+15550100777" {
		t.Fatalf("owner phone %q", profile.Phone)
	}
	if profile.Timezone != "America/Chicago" {
		t.Fatalf("owner timezone %q", profile.Timezone)
	}

	if profile.Name != trial.BaseOwnerName || profile.Email != trial.BaseOwnerEmail {
		t.Fatalf("owner %q <%q>, want the defaults", profile.Name, profile.Email)
	}
	if line := built.Line(); !strings.Contains(line, "owner "+trial.BaseOwnerName) {
		t.Fatalf("the line does not say who the owner is: %q", line)
	}

	for _, key := range []string{
		home.SettingKey, owner.SettingKey,
	} {
		value, found, err := db.Setting(key)
		if err != nil || !found || value == "" {
			t.Fatalf("%s is not set on a fresh base record (%v)", key, err)
		}
	}
}

func TestTheBaseRecordTakesTheOwnerItWasGiven(t *testing.T) {
	t.Setenv(trial.EnvBaseOwnerName, "Dana Okonkwo")
	t.Setenv(trial.EnvBaseOwnerEmail, "dana@example.test")
	path := filepath.Join(t.TempDir(), "gate", store.DBFile)

	built, err := trial.BuildBase(path, "")
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if built.Owner != "Dana Okonkwo" {
		t.Fatalf("built owner %q", built.Owner)
	}

	db, err := store.Open(filepath.Dir(path))
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	defer db.Close()
	profile, err := db.GetOwner()
	if err != nil {
		t.Fatalf("owner: %v", err)
	}
	if profile.Name != "Dana Okonkwo" || profile.Email != "dana@example.test" {
		t.Fatalf("owner %q <%q>", profile.Name, profile.Email)
	}
}

func TestASecondBaseRecordWillNotOverwriteTheFirst(t *testing.T) {
	path := filepath.Join(t.TempDir(), store.DBFile)
	if _, err := trial.BuildBase(path, ""); err != nil {
		t.Fatalf("build: %v", err)
	}
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := trial.BuildBase(path, ""); err == nil {
		t.Fatalf("a second build overwrote the record")
	}
	after, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !after.ModTime().Equal(before.ModTime()) {
		t.Fatalf("the record was touched by the refused build")
	}
}

func TestTheBaseRecordCarriesTheSignInItWasCopiedFrom(t *testing.T) {
	source := aRecordSignedIn(t)
	path := filepath.Join(t.TempDir(), "gate", store.DBFile)

	built, err := trial.BuildBase(path, source)
	if err != nil {
		t.Fatalf("build: %v", err)
	}
	if built.SignInFrom != source {
		t.Fatalf("built from %q, want %q", built.SignInFrom, source)
	}
	if line := built.SignInLine(); !strings.Contains(line, model.ProviderCodexOAuth) ||
		!strings.Contains(line, source) {
		t.Fatalf("sign-in line %q", line)
	}

	db, err := store.Open(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	secret, found, err := db.ProviderKeySecret(model.ProviderCodexOAuth)
	if err != nil || !found {
		t.Fatalf("no %s row on the base record: %v", model.ProviderCodexOAuth, err)
	}
	if secret != testSignIn {
		t.Fatalf("the base record carries a different credential")
	}
	keys, err := db.ListProviderKeys()
	if err != nil || len(keys) != 1 || keys[0].Label != model.CodexOAuthLabel {
		t.Fatalf("provider keys %+v (%v)", keys, err)
	}
}

func TestABaseRecordIsRefusedWhenItWouldCarryNoSignIn(t *testing.T) {
	empty := filepath.Join(t.TempDir(), store.DBFile)
	db, err := store.Open(filepath.Dir(empty))
	if err != nil {
		t.Fatal(err)
	}
	db.Close()

	path := filepath.Join(t.TempDir(), "gate", store.DBFile)
	_, err = trial.BuildBase(path, empty)
	if err == nil {
		t.Fatalf("a record with no sign-in was taken as one")
	}
	if !strings.Contains(err.Error(), empty) || !strings.Contains(err.Error(), "errata-agent login") {
		t.Fatalf("the refusal names neither the record nor the way out: %v", err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatalf("%s was written by the refused build", path)
	}
}

func TestASignedInRecordIsOneWhoseCredentialParses(t *testing.T) {
	for name, tc := range map[string]struct {
		secret string
		want   bool
	}{
		"a credential the server could use": {testSignIn, true},
		"a blob that will not parse":        {"test-secret", false},
		"no row at all":                     {"", false},
	} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), store.DBFile)
			db, err := store.Open(filepath.Dir(path))
			if err != nil {
				t.Fatal(err)
			}
			if tc.secret != "" {
				if _, err := db.SetProviderKey(model.ProviderCodexOAuth,
					model.CodexOAuthLabel, tc.secret); err != nil {
					t.Fatal(err)
				}
			}
			db.Close()

			signedIn, err := trial.SignedIn(path)
			if err != nil {
				t.Fatal(err)
			}
			if signedIn != tc.want {
				t.Fatalf("signed in = %v, want %v", signedIn, tc.want)
			}
		})
	}
}

var testSignIn = `{"access_token":"header.` +
	base64.RawURLEncoding.EncodeToString([]byte(`{"chatgpt_account_id":"acct-trial"}`)) +
	`.sig","refresh_token":"test-refresh"}`

func aRecordSignedIn(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), store.DBFile)
	db, err := store.Open(filepath.Dir(path))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.SetProviderKey(model.ProviderCodexOAuth,
		model.CodexOAuthLabel, testSignIn); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTheSignInIsReadWithoutMigratingTheRecordItComesFrom(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skipf("the memory tree needs git: %v", err)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, store.DBFile)
	// An older record, held open by a writer the way a running server holds it.
	live, err := sql.Open("sqlite", path+"?_pragma=journal_mode(WAL)")
	if err != nil {
		t.Fatal(err)
	}
	defer live.Close()
	live.SetMaxOpenConns(1)
	for _, statement := range []string{
		`CREATE TABLE provider_keys (id TEXT PRIMARY KEY, provider TEXT NOT NULL,
		 label TEXT NOT NULL, secret BLOB NOT NULL, created_at TEXT NOT NULL)`,
		`INSERT INTO provider_keys VALUES ('k1', '` + model.ProviderCodexOAuth + `', 'ChatGPT', '` +
			testSignIn + `', '2026-09-01T00:00:00.000Z')`,
	} {
		if _, err := live.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	memory := filepath.Join(dir, store.MemoryDir)
	writeFile(t, filepath.Join(memory, "people", "mika-tanaka.md"), "# Mika Tanaka\n", 0o644)
	for _, args := range [][]string{
		{"init", "-q"}, {"add", "-A"},
		{"-c", "user.name=t", "-c", "user.email=t@example.test", "commit", "-q", "-m", "seed"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = memory
		if said, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, said)
		}
	}

	before := recordState(t, dir)
	if signedIn, err := trial.SignedIn(path); err != nil || !signedIn {
		t.Fatalf("signed in = %v (%v)", signedIn, err)
	}
	if _, err := trial.BuildBase(filepath.Join(t.TempDir(), store.DBFile), path); err != nil {
		t.Fatalf("build: %v", err)
	}
	if after := recordState(t, dir); after != before {
		t.Fatalf("reading the sign-in changed the record:\nbefore %s\nafter  %s", before, after)
	}

	live.Close()
	opened, err := store.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	opened.Close()
	if recordState(t, dir) == before {
		t.Fatalf("the store's open left this record as it was, so the test proves nothing")
	}
}

// recordState returns the record's tables, the hashes of its files, and the
// memory tree's HEAD and file names.
func recordState(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, store.DBFile)
	parts := []string{}
	for _, name := range []string{path, path + "-wal"} {
		body, err := os.ReadFile(name)
		if err != nil && !os.IsNotExist(err) {
			t.Fatal(err)
		}
		parts = append(parts, fmt.Sprintf("%s:%x", filepath.Base(name), sha256.Sum256(body)))
	}
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, err := db.Query("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name")
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		parts = append(parts, name)
	}
	memory := filepath.Join(dir, store.MemoryDir)
	cmd := exec.Command("git", "rev-parse", "HEAD")
	cmd.Dir = memory
	head, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	parts = append(parts, "HEAD:"+strings.TrimSpace(string(head)))
	_ = filepath.WalkDir(memory, func(at string, d os.DirEntry, err error) error {
		if err == nil && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if err == nil && !d.IsDir() {
			rel, _ := filepath.Rel(memory, at)
			parts = append(parts, rel)
		}
		return nil
	})
	return strings.Join(parts, " ")
}
