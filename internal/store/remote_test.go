package store

import (
	"testing"
	"time"
)

func TestARemoteSignInIsTakenOnceAndNotAfterItExpires(t *testing.T) {
	s := openTestStore(t)
	at := time.Now().UTC()
	for _, state := range []string{"fresh", "stale"} {
		expires := at.Add(time.Minute)
		if state == "stale" {
			expires = at.Add(-time.Minute)
		}
		if err := s.KeepRemoteSignin(RemoteSignin{State: state, Server: "https://acme.example/mcp",
			Verifier: "v", ExpiresAt: Stamp(expires)}); err != nil {
			t.Fatal(err)
		}
	}
	if got, found, err := s.TakeRemoteSignin("fresh", at); err != nil || !found || got.Verifier != "v" {
		t.Fatalf("the first take = %+v, %v, %v", got, found, err)
	}
	if _, found, _ := s.TakeRemoteSignin("fresh", at); found {
		t.Error("a sign-in was taken twice")
	}
	if _, found, _ := s.TakeRemoteSignin("stale", at); found {
		t.Error("an expired sign-in was taken")
	}
	if _, found, _ := s.TakeRemoteSignin("", at); found {
		t.Error("an empty state took a sign-in")
	}
}

func TestASignedOutServerKeepsNoToken(t *testing.T) {
	s := openTestStore(t)
	if err := s.SignInRemote(RemoteServer{URL: "https://acme.example/mcp", Access: "a", Refresh: "r",
		Scopes: []string{"person_rows"}}); err != nil {
		t.Fatal(err)
	}
	held, found, err := s.RemoteServerAt("https://acme.example/mcp")
	if err != nil || !found || !held.SignedIn() || held.Access != "a" {
		t.Fatalf("held = %+v, %v, %v", held, found, err)
	}
	if err := s.SignOutRemote(held.URL); err != nil {
		t.Fatal(err)
	}
	held, _, _ = s.RemoteServerAt(held.URL)
	if held.SignedIn() || held.Access != "" || held.Refresh != "" || len(held.Scopes) != 1 {
		t.Errorf("after the sign-out = %+v", held)
	}
}
