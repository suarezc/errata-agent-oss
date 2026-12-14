package session

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/owner"
	"errata-agent/internal/store"
)

func opened(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func carrying(cookie *http.Cookie) *http.Request {
	req := httptest.NewRequest(http.MethodGet, "/state", nil)
	req.AddCookie(cookie)
	return req
}

func TestASignedCookieIsTheSession(t *testing.T) {
	db := opened(t)
	cookie, err := Mint(db)
	if err != nil {
		t.Fatal(err)
	}
	if cookie.Name != CookieName || !cookie.HttpOnly ||
		cookie.SameSite != http.SameSiteLaxMode || cookie.Path != "/" {
		t.Fatalf("the cookie is %+v", cookie)
	}
	if cookie.MaxAge != int(Life/time.Second) {
		t.Errorf("max-age = %d, want %d", cookie.MaxAge, int(Life/time.Second))
	}
	if !Check(db, carrying(cookie)) {
		t.Fatal("a cookie this server minted did not verify")
	}

	tampered := *cookie
	tampered.Value = strings.TrimSuffix(cookie.Value, "a") + "b"
	if Check(db, carrying(&tampered)) {
		t.Error("a tampered cookie verified")
	}
	if Check(opened(t), carrying(cookie)) {
		t.Error("a cookie verified against another installation's owner key")
	}

	if Check(db, httptest.NewRequest(http.MethodGet, "/state", nil)) {
		t.Error("a request with no cookie was taken for a session")
	}
}

func TestRotatingTheOwnerKeyEndsEverySession(t *testing.T) {
	db := opened(t)
	cookie, err := Mint(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := owner.Rotate(db); err != nil {
		t.Fatal(err)
	}
	if Check(db, carrying(cookie)) {
		t.Error("a cookie survived the owner key it was signed under")
	}
}

func TestTheEpochEndsEveryCookieAtOnce(t *testing.T) {
	db := opened(t)
	first, err := Mint(db)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Mint(db)
	if err != nil {
		t.Fatal(err)
	}
	if Epoch(db) != "0" {
		t.Errorf("a store nobody revoked from is epoch %q", Epoch(db))
	}
	next, err := Revoke(db)
	if err != nil {
		t.Fatal(err)
	}
	if next != "1" || Epoch(db) != "1" {
		t.Fatalf("the epoch went to %q", Epoch(db))
	}
	for _, cookie := range []*http.Cookie{first, second} {
		if Check(db, carrying(cookie)) {
			t.Error("a cookie minted before the revoke still verifies")
		}
	}

	after, err := Mint(db)
	if err != nil {
		t.Fatal(err)
	}
	if !Check(db, carrying(after)) {
		t.Error("a cookie minted after the revoke does not verify")
	}
}

func TestTheWindowIsThirtyDays(t *testing.T) {
	db := opened(t)
	minted := time.Now()
	cookie, err := MintAt(db, minted)
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []struct {
		name string
		when time.Time
		want bool
	}{
		{"the moment it was minted", minted, true},
		{"a day later", minted.Add(24 * time.Hour), true},
		{"a day short of the end", minted.Add(Life - 24*time.Hour), true},
		{"a day past the end", minted.Add(Life + 24*time.Hour), false},
		{"an hour before it was minted", minted.Add(-time.Hour), false},
	} {
		if _, ok := Verify(db, cookie.Value, at.when); ok != at.want {
			t.Errorf("%s: verified = %v, want %v", at.name, ok, at.want)
		}
	}
}

func TestSecureFollowsThePublicAddress(t *testing.T) {
	db := opened(t)
	t.Setenv(whatsapp.EnvPublicURL, "")
	if Secure(db) {
		t.Error("a server with no public address minted a Secure cookie")
	}
	cookie, err := Mint(db)
	if err != nil {
		t.Fatal(err)
	}
	if cookie.Secure {
		t.Errorf("the cookie is Secure over %s", owner.Base(db))
	}

	t.Setenv(whatsapp.EnvPublicURL, "https://agent.example")
	if !Secure(db) {
		t.Error("a server on https did not mint a Secure cookie")
	}
	secure, err := Mint(db)
	if err != nil {
		t.Fatal(err)
	}
	if !secure.Secure {
		t.Error("the cookie is not Secure over https")
	}

	t.Setenv(whatsapp.EnvPublicURL, "http://192.168.1.43:3839")
	if Secure(db) {
		t.Error("a cookie for an http address was marked Secure")
	}
}

func TestUsingACookieRollsTheThirtyDaysForward(t *testing.T) {
	db := opened(t)
	fresh, err := Mint(db)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	Renew(db, rec, carrying(fresh))
	if len(rec.Result().Cookies()) != 0 {
		t.Error("a cookie minted a moment ago was re-minted")
	}

	minted := time.Now().Add(-20 * 24 * time.Hour)
	old, err := MintAt(db, minted)
	if err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	Renew(db, rec, carrying(old))
	given := rec.Result().Cookies()
	if len(given) != 1 || given[0].Name != CookieName || given[0].Value == old.Value {
		t.Fatalf("a cookie in use was not rolled forward: %+v", given)
	}
	if !Check(db, carrying(given[0])) {
		t.Error("the re-minted cookie does not verify")
	}

	past := minted.Add(Life + time.Minute)
	if _, live := Verify(db, old.Value, past); live {
		t.Error("a cookie nobody used is still live past thirty days")
	}
	if _, live := Verify(db, given[0].Value, past); !live {
		t.Error("using a cookie did not move its end out")
	}
}

func TestACookieOlderThanAnHourIsRestampedOnUse(t *testing.T) {
	db := opened(t)
	minted := time.Now().Add(-2 * time.Hour)
	old, err := MintAt(db, minted)
	if err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	RenewAt(db, rec, carrying(old), time.Now())
	if len(rec.Result().Cookies()) != 1 {
		t.Errorf("a cookie two hours old was not restamped: %+v", rec.Result().Cookies())
	}
}
