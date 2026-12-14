package main

import (
	"encoding/base64"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/trial"
)

func TestTrialBaseWillNotBuildARecordWithNoSignInUnlessAsked(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gate", store.DBFile)
	err := trialCommand([]string{"base", "--out", path})
	if !errors.Is(err, trial.ErrNoSignIn) {
		t.Fatalf("err = %v, want %v", err, trial.ErrNoSignIn)
	}
	if _, err := os.Stat(path); err == nil {
		t.Fatalf("%s was written by the refused build", path)
	}
	if err := trialCommand([]string{"base", "--out", path, "--mock"}); err != nil {
		t.Fatalf("--mock: %v", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("--mock built nothing: %v", err)
	}
}

func TestTrialSignedInAnswersForTheRecordItIsGiven(t *testing.T) {

	path := filepath.Join(t.TempDir(), "base.db")
	db, err := store.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := trialCommand([]string{"signed-in", "--db", path}); err == nil {
		t.Fatal("a record with no sign-in answered as signed in")
	}

	db, err = store.OpenFile(path)
	if err != nil {
		t.Fatal(err)
	}
	claims := base64.RawURLEncoding.EncodeToString([]byte(`{"chatgpt_account_id":"acct-trial"}`))
	if _, err := db.SetProviderKey(model.ProviderCodexOAuth, model.CodexOAuthLabel,
		`{"access_token":"header.`+claims+`.sig"}`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := trialCommand([]string{"signed-in", "--db", path}); err != nil {
		t.Fatalf("a signed-in record answered %v", err)
	}
}
