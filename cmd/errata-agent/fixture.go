package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"errata-agent/internal/server"
	"errata-agent/internal/testsite"
	"errata-agent/internal/trips"
)

var plainName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9._-]*$`)

const fixtureUsage = `usage: errata-agent trip-to-fixture <tripId> <name>

  Copies a trip bundle's page into the test site's fixtures.

  <tripId>  a directory under <data>/trips, as GET /trips lists them
  <name>    what to call the fixture: testsite/fixtures/<name>/

  ERRATA_AGENT_DATA      where the bundles are (default ./data)
  ERRATA_TESTSITE_FIXTURES  where the fixtures go (default <repo>/testsite/fixtures)
`

func tripToFixtureCommand(args []string) error {
	if len(args) != 2 || strings.HasPrefix(args[0], "-") {
		fmt.Fprint(os.Stderr, fixtureUsage)
		return fmt.Errorf("a trip id and a fixture name")
	}
	id, name := args[0], args[1]
	cfg, err := server.ConfigFromEnv()
	if err != nil {
		return err
	}
	trip, err := trips.Read(cfg.DataDir, id)
	if err != nil {
		return fmt.Errorf("trip %s: %w", id, err)
	}
	page, err := readTripFile(cfg.DataDir, id, trips.FilePage)
	if err != nil {
		return fmt.Errorf("trip %s has no %s to replay: %w", id, trips.FilePage, err)
	}

	if !plainName.MatchString(name) {
		return fmt.Errorf("%q is not a fixture name: a fixture is one directory, named in "+
			"letters, digits, dots, dashes and underscores", name)
	}
	root := testsite.FixturesDir()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, testsite.FilePage), page, 0o644); err != nil {
		return err
	}
	written := []string{testsite.FilePage}
	for _, file := range trip.Files {
		if !strings.HasPrefix(file, trips.FramesDir+"/") {
			continue
		}
		frame, err := readTripFile(cfg.DataDir, id, file)
		if err != nil {
			continue
		}
		if err := os.MkdirAll(filepath.Join(dir, testsite.FramesDir), 0o755); err != nil {
			return err
		}
		out := filepath.Join(dir, filepath.FromSlash(file))
		if err := os.WriteFile(out, frame, 0o644); err != nil {
			return err
		}
		written = append(written, file)
	}

	meta := testsite.Meta{
		Name: name, Title: "Replayed from trip " + trip.ID,
		Trip: trip.ID, OriginalURL: trip.URL, Reason: trip.Reason,
		CapturedAt: trip.At,
	}
	if trip.Call != nil {
		meta.Tried = strings.TrimSpace(trip.Call.Name + " " + trip.Call.Arguments)
	}
	raw, err := json.MarshalIndent(meta, "", "  ")
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, testsite.FileMeta),
		append(raw, '\n'), 0o644); err != nil {
		return err
	}
	written = append(written, testsite.FileMeta)

	fmt.Printf("%s → %s (%s)\n", trip.ID, dir, strings.Join(written, ", "))
	fmt.Printf("serve it with: go run ./cmd/testsite  →  /fixtures/%s/\n", name)
	return nil
}

func readTripFile(dataDir, id, name string) ([]byte, error) {
	path, err := trips.File(dataDir, id, name)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(path)
}
