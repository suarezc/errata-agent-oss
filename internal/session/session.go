package session

import (
	"crypto/hkdf"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/owner"
	"errata-agent/internal/store"
)

const CookieName = "errata_owner"

const EventRevoked = "session.revoked"

const SettingEpoch = "owner.session_epoch"

const Life = 30 * 24 * time.Hour

const Restamp = time.Hour

func Secret(db *store.Store) ([]byte, error) {
	key, err := owner.Key(db)
	if err != nil || key == "" {
		return nil, fmt.Errorf("no owner key to key sessions off: %w", err)
	}
	return hkdf.Key(sha256.New, []byte(key), nil, "errata-agent owner session v1", 32)
}

func Epoch(db *store.Store) string {
	if db == nil {
		return "0"
	}
	value, found, err := db.Setting(SettingEpoch)
	if err != nil || !found || strings.TrimSpace(value) == "" {
		return "0"
	}
	return strings.TrimSpace(value)
}

func Revoke(db *store.Store) (string, error) {
	if db == nil {
		return "", fmt.Errorf("no store to keep the epoch in")
	}
	next := "1"
	if n, err := strconv.ParseInt(Epoch(db), 10, 64); err == nil {
		next = strconv.FormatInt(n+1, 10)
	}
	if err := db.SetSetting(SettingEpoch, next); err != nil {
		return "", err
	}
	return next, nil
}

func Mint(db *store.Store) (*http.Cookie, error) { return MintAt(db, time.Now()) }

func MintAt(db *store.Store, now time.Time) (*http.Cookie, error) {
	secret, err := Secret(db)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, 16)
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	value := strconv.FormatInt(now.Unix(), 10) + "." + hex.EncodeToString(nonce)
	return &http.Cookie{
		Name:  CookieName,
		Value: value + "." + sign(secret, value, Epoch(db)),
		Path:  "/",

		Expires:  now.Add(Life),
		MaxAge:   int(Life / time.Second),
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   Secure(db),
	}, nil
}

func Secure(db *store.Store) bool {
	return strings.HasPrefix(strings.ToLower(owner.Base(db)), "https://")
}

func Set(db *store.Store, w http.ResponseWriter) error {
	cookie, err := Mint(db)
	if err != nil {
		return err
	}
	http.SetCookie(w, cookie)
	return nil
}

func Check(db *store.Store, r *http.Request) bool {
	_, ok := issued(db, r, time.Now())
	return ok
}

func Renew(db *store.Store, w http.ResponseWriter, r *http.Request) {
	RenewAt(db, w, r, time.Now())
}

func RenewAt(db *store.Store, w http.ResponseWriter, r *http.Request, now time.Time) {
	at, ok := issued(db, r, now)
	if !ok || now.Sub(at) < Restamp {
		return
	}
	cookie, err := MintAt(db, now)
	if err != nil {
		return
	}
	http.SetCookie(w, cookie)
}

func issued(db *store.Store, r *http.Request, now time.Time) (time.Time, bool) {
	if r == nil {
		return time.Time{}, false
	}
	cookie, err := r.Cookie(CookieName)
	if err != nil {
		return time.Time{}, false
	}
	return Verify(db, cookie.Value, now)
}

func Verify(db *store.Store, value string, now time.Time) (time.Time, bool) {
	parts := strings.Split(strings.TrimSpace(value), ".")
	if len(parts) != 3 {
		return time.Time{}, false
	}
	secret, err := Secret(db)
	if err != nil {
		return time.Time{}, false
	}
	signed := parts[0] + "." + parts[1]
	if !hmac.Equal([]byte(sign(secret, signed, Epoch(db))), []byte(parts[2])) {
		return time.Time{}, false
	}
	seconds, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil {
		return time.Time{}, false
	}
	at := time.Unix(seconds, 0)
	if now.Before(at.Add(-time.Minute)) || now.After(at.Add(Life)) {

		return time.Time{}, false
	}
	return at, true
}

func sign(secret []byte, value, epoch string) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(value + "|" + epoch))
	return hex.EncodeToString(mac.Sum(nil))
}
