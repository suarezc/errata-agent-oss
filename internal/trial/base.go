package trial

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/home"
	"errata-agent/internal/model"
	"errata-agent/internal/owner"
	"errata-agent/internal/store"
	"errata-agent/internal/testsite"
	"errata-agent/internal/turnlog"
)

const (
	EnvBaseTwilioSID   = "GATE_TWILIO_SID"
	EnvBaseTwilioToken = "GATE_TWILIO_TOKEN"

	EnvBasePhone = "GATE_OWNER_PHONE"

	EnvBaseTimezone = "GATE_TZ"

	EnvBaseOwnerName  = "GATE_OWNER_NAME"
	EnvBaseOwnerEmail = "GATE_OWNER_EMAIL"
)

const (
	BaseTwilioSID   = "ACtrial00000000000000000000000000"
	BaseTwilioToken = "trial"
	BasePhone       = "+15550100000"
	BaseTimezone    = "America/New_York"
	BaseOwnerName   = "Alex Rivera"

	BaseOwnerEmail = "alex@errata.example"

	// The owner's own login on the test site, beside the agent's test account.
	BaseOwnerLoginName     = testsite.Host + " (Alex)"
	BaseOwnerLoginPassword = "lantern-quartz-harbor"
)

var RecordInstant = time.Date(2026, time.September, 8, 14, 32, 0, 0,
	time.FixedZone("EDT", -4*3600))

func pinRecordClock() func() {
	was, wasLog, since := store.Now, turnlog.Now, time.Now()
	pinned := func() time.Time { return RecordInstant.Add(time.Since(since)) }

	store.Now, turnlog.Now = pinned, pinned
	return func() { store.Now, turnlog.Now = was, wasLog }
}

var ErrNoSignIn = errors.New("a base record with no sign-in runs every lane on the mock")

type BaseRecord struct {
	Path     string
	Hosts    []string
	Timezone string

	Owner string

	SignInFrom string
}

func (b BaseRecord) Line() string {
	return fmt.Sprintf("base record %s · accounts %s · %s · owner %s · owner phone set",
		b.Path, strings.Join(b.Hosts, ", "), b.Timezone, b.Owner)
}

func (b BaseRecord) SignInLine() string {
	if b.SignInFrom == "" {
		return "sign-in: none — lanes will run on the mock"
	}
	return fmt.Sprintf("sign-in: %s (from %s)", model.ProviderCodexOAuth, b.SignInFrom)
}

func SignedIn(path string) (bool, error) {
	_, usable, err := signInSecret(path)
	return usable, err
}

func signInSecret(path string) (string, bool, error) {
	record, err := recordPath(path)
	if err != nil {
		return "", false, err
	}
	secret, found, err := store.ReadProviderKeySecret(record, model.ProviderCodexOAuth)
	if err != nil || !found || strings.TrimSpace(secret) == "" {
		return "", false, err
	}
	if _, err := model.ParseCodexCredentials(secret); err != nil {
		return "", false, nil
	}
	return secret, true, nil
}

func recordPath(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		path = filepath.Join(path, store.DBFile)
		if _, err := os.Stat(path); err != nil {
			return "", err
		}
	}
	return path, nil
}

func BuildBase(path, signInFrom string) (BaseRecord, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return BaseRecord{}, fmt.Errorf("no path to write the base record to")
	}
	signInFrom = strings.TrimSpace(signInFrom)
	secret := ""
	if signInFrom != "" {
		found, usable, err := signInSecret(signInFrom)
		if err != nil {
			return BaseRecord{}, err
		}
		if !usable {
			return BaseRecord{}, fmt.Errorf(
				"%s carries no usable ChatGPT sign-in: sign in on that record with "+
					"`errata-agent login`, or build the base with --mock", signInFrom)
		}
		secret = found
	}
	if _, err := os.Stat(path); err == nil {
		return BaseRecord{}, fmt.Errorf("%s is already there, and a record is never "+
			"written over: delete it or name another path", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return BaseRecord{}, err
	}

	dir, err := os.MkdirTemp(filepath.Dir(path), ".base-")
	if err != nil {
		return BaseRecord{}, err
	}
	defer os.RemoveAll(dir)

	// The record is sealed with the key that stands beside where it will be.
	key, builtKey := filepath.Join(filepath.Dir(path), store.VaultKeyFile), filepath.Join(dir, store.VaultKeyFile)
	if raw, err := os.ReadFile(key); err == nil {
		if err := os.WriteFile(builtKey, raw, 0o600); err != nil {
			return BaseRecord{}, err
		}
	}
	built, err := writeBase(dir, path, secret)
	if err != nil {
		return BaseRecord{}, err
	}
	if err := os.Rename(filepath.Join(dir, store.DBFile), path); err != nil {
		return BaseRecord{}, err
	}
	if _, err := os.Stat(key); os.IsNotExist(err) {
		if err := os.Rename(builtKey, key); err != nil && !os.IsNotExist(err) {
			return BaseRecord{}, err
		}
	}
	built.SignInFrom = signInFrom
	return built, nil
}

func writeBase(dir, path, signIn string) (BaseRecord, error) {
	defer pinRecordClock()()
	db, err := store.Open(dir)
	if err != nil {
		return BaseRecord{}, err
	}
	defer db.Close()

	if _, err := home.Key(db); err != nil {
		return BaseRecord{}, err
	}
	if _, err := owner.Key(db); err != nil {
		return BaseRecord{}, err
	}

	hosts := []string{testsite.Host, whatsapp.IntegrationTwilio}
	if _, err := db.SetNamedAccount(BaseOwnerLoginName, testsite.Host, BaseOwnerEmail,
		BaseOwnerLoginPassword); err != nil {
		return BaseRecord{}, err
	}
	if _, err := db.SetNamedAccount(store.AccountName(testsite.Host, testsite.TestEmail),
		testsite.Host, testsite.TestEmail, testsite.TestPassword); err != nil {
		return BaseRecord{}, err
	}
	if _, err := db.SetNamedAccount(whatsapp.IntegrationTwilio, whatsapp.IntegrationTwilio,
		setting(EnvBaseTwilioSID, BaseTwilioSID),
		setting(EnvBaseTwilioToken, BaseTwilioToken)); err != nil {
		return BaseRecord{}, err
	}

	if signIn != "" {
		if _, err := db.SetProviderKey(
			model.ProviderCodexOAuth, model.CodexOAuthLabel, signIn); err != nil {
			return BaseRecord{}, err
		}
	}

	phone := setting(EnvBasePhone, BasePhone)
	zone := setting(EnvBaseTimezone, BaseTimezone)
	name := setting(EnvBaseOwnerName, BaseOwnerName)
	email := setting(EnvBaseOwnerEmail, BaseOwnerEmail)
	if _, _, err := db.UpdateOwner(store.OwnerUpdate{
		Name: &name, Email: &email, Phone: &phone, Timezone: &zone,
	}); err != nil {
		return BaseRecord{}, err
	}
	return BaseRecord{Path: path, Hosts: hosts, Timezone: zone, Owner: name}, nil
}

func BaseZone() string { return setting(EnvBaseTimezone, BaseTimezone) }

func setting(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}
