package owner

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"strings"
	"sync"
	"time"

	"errata-agent/internal/store"
)

const SettingCode = "owner.login_code"

const CodeWindow = 5 * time.Minute

const CodeDigits = 8

// CodeTries wrong tries spend the live code.
const CodeTries = 5

const (
	EventCodeMinted = "owner.code_minted"
	EventCodeUsed   = "owner.code_used"
	EventSignedIn   = "owner.session_started"
)

var codeLock sync.Mutex

type oneCode struct {
	Hash string `json:"hash"`

	Expires string `json:"expires"`

	Wrong int `json:"wrong,omitempty"`
}

func NewCode() (string, error) {
	digits := make([]byte, CodeDigits)
	for i := range digits {
		n, err := rand.Int(rand.Reader, big.NewInt(10))
		if err != nil {
			return "", err
		}
		digits[i] = byte('0' + n.Int64())
	}
	return string(digits), nil
}

func MintCode(db *store.Store) (string, time.Time, error) { return MintCodeAt(db, time.Now()) }

func MintCodeAt(db *store.Store, now time.Time) (string, time.Time, error) {
	if db == nil {
		return "", time.Time{}, fmt.Errorf("no store to keep the code in")
	}
	code, err := NewCode()
	if err != nil {
		return "", time.Time{}, err
	}
	expires := now.Add(CodeWindow)
	raw, err := json.Marshal(oneCode{
		Hash: hashCode(code), Expires: expires.Format(time.RFC3339),
	})
	if err != nil {
		return "", time.Time{}, err
	}
	codeLock.Lock()
	defer codeLock.Unlock()
	if err := db.Tx(func(tx *store.Store) error {
		if err := tx.SetSetting(SettingCode, string(raw)); err != nil {
			return err
		}
		return tx.Append(EventCodeMinted, store.EventIDs{}, map[string]any{
			"at": now.UTC().Format(time.RFC3339), "expires": expires.UTC().Format(time.RFC3339),
		})
	}); err != nil {
		return "", time.Time{}, err
	}
	return code, expires, nil
}

func SpendCode(db *store.Store, given string) bool { return SpendCodeAt(db, given, time.Now()) }

func SpendCodeAt(db *store.Store, given string, now time.Time) bool {
	typed := TypedCode(given)
	codeLock.Lock()
	defer codeLock.Unlock()
	one, found := readCode(db)
	if !found {
		return false
	}
	live := liveCode(one, now)
	matched := subtle.ConstantTimeCompare([]byte(one.Hash), []byte(hashCode(typed))) == 1
	if !live {
		_ = db.SetSetting(SettingCode, "")
		return false
	}
	if !matched {
		one.Wrong++
		raw, err := json.Marshal(one)
		if one.Wrong >= CodeTries || err != nil {
			raw = nil
		}
		_ = db.SetSetting(SettingCode, string(raw))
		return false
	}
	return db.Tx(func(tx *store.Store) error {
		if err := tx.SetSetting(SettingCode, ""); err != nil {
			return err
		}
		return tx.Append(EventCodeUsed, store.EventIDs{},
			map[string]any{"at": now.UTC().Format(time.RFC3339)})
	}) == nil
}

func TypedCode(given string) string {
	var kept strings.Builder
	for _, r := range given {
		if r >= '0' && r <= '9' {
			kept.WriteRune(r)
		}
	}
	return kept.String()
}

func readCode(db *store.Store) (oneCode, bool) {
	if db == nil {
		return oneCode{}, false
	}
	value, found, err := db.Setting(SettingCode)
	if err != nil || !found || strings.TrimSpace(value) == "" {
		return oneCode{}, false
	}
	var one oneCode
	if json.Unmarshal([]byte(value), &one) != nil {
		return oneCode{}, false
	}
	return one, true
}

func liveCode(one oneCode, now time.Time) bool {
	expires, err := time.Parse(time.RFC3339, one.Expires)
	return err == nil && now.Before(expires)
}

func hashCode(code string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(code)))
	return hex.EncodeToString(sum[:])
}
