package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/server"
	"errata-agent/internal/testsite"
	"errata-agent/internal/trips"
)

func captured(t *testing.T, dataDir string) trips.Trip {
	t.Helper()
	trip, err := trips.Write(trips.Capture{
		DataDir: dataDir, TaskID: "t60", StepID: "s164", Kind: trips.KindNotOnPage,
		Rule:     "element_missing",
		Call:     &trips.Call{Name: "click", Arguments: `{"role":"button","name":"Continue with Email"}`},
		Reason:   `nothing on this page or in any of its frames is "Continue with Email" button`,
		Snapshot: "- Page URL: https://hostelworld.example/login",
		Page: trips.Page{
			URL: "https://hostelworld.example/login", Title: "Sign in",
			HTML:   `<html><body><h1>Sign in</h1><iframe src="/f"></iframe></body></html>`,
			Frames: []trips.Frame{{URL: "https://id.hostelworld.example/f", HTML: `<html><body><button>Continue with Email</button></body></html>`}},
			Text:   "Sign in",
		},
		Screenshot: []byte("\x89PNG\r\n\x1a\nnot really"),
		At:         time.Date(2026, 9, 4, 21, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}
	return trip
}

func TestTripToFixtureCopiesTheBundleIn(t *testing.T) {
	data, fixtures := t.TempDir(), t.TempDir()
	trip := captured(t, data)
	t.Setenv(server.EnvData, data)
	t.Setenv(testsite.EnvFixtures, fixtures)

	if err := tripToFixtureCommand([]string{trip.ID, "login-in-frame"}); err != nil {
		t.Fatal(err)
	}

	dir := filepath.Join(fixtures, "login-in-frame")
	page, err := os.ReadFile(filepath.Join(dir, testsite.FilePage))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(page), "<h1>Sign in</h1>") {
		t.Errorf("page.html = %s", page)
	}
	frame, err := os.ReadFile(filepath.Join(dir, testsite.FramesDir, "0.html"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(frame), "Continue with Email") {
		t.Errorf("frames/0.html = %s", frame)
	}

	raw, err := os.ReadFile(filepath.Join(dir, testsite.FileMeta))
	if err != nil {
		t.Fatal(err)
	}
	var meta testsite.Meta
	if err := json.Unmarshal(raw, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Trip != trip.ID || meta.OriginalURL != "https://hostelworld.example/login" {
		t.Errorf("meta = %+v", meta)
	}
	if !strings.Contains(meta.Tried, "Continue with Email") {
		t.Errorf("meta does not say what the model tried: %+v", meta)
	}
	if meta.CapturedAt != "2026-09-04T21:00:00Z" {
		t.Errorf("capturedAt = %q", meta.CapturedAt)
	}

	listed := testsite.Fixtures(fixtures)
	if len(listed) != 1 || listed[0].Name != "login-in-frame" {
		t.Errorf("the site does not see it: %+v", listed)
	}
}

func TestTripToFixtureRefusesWhatItCannotDo(t *testing.T) {
	data, fixtures := t.TempDir(), t.TempDir()
	trip := captured(t, data)
	t.Setenv(server.EnvData, data)
	t.Setenv(testsite.EnvFixtures, fixtures)

	if err := tripToFixtureCommand([]string{trip.ID}); err == nil {
		t.Error("a name was not required")
	}
	if err := tripToFixtureCommand([]string{"no-such-trip", "x"}); err == nil {
		t.Error("a trip that is not there was copied anyway")
	}
	if err := tripToFixtureCommand([]string{trip.ID, "../escape"}); err == nil {
		t.Error("a fixture name climbed out of the fixtures directory")
	}
}
