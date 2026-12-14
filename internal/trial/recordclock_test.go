package trial

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/store"
)

func TestEveryStampInABuiltRecordComesBeforeTheEarliestConditionNow(t *testing.T) {
	earliest := earliestConditionNow(t)
	for name, write := range map[string]func(string) error{
		"base": func(dir string) error {
			_, err := writeBase(dir, filepath.Join(dir, "base.db"), "")
			if err != nil && !errors.Is(err, ErrNoSignIn) {
				return err
			}
			return nil
		},
		"seed":      func(dir string) error { _, err := Seed(dir); return err },
		"seed-city": func(dir string) error { _, err := SeedCity(dir); return err },
		"seed-trip": func(dir string) error { _, err := SeedTrip(dir); return err },
	} {
		dir := t.TempDir()
		if err := write(dir); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		db, err := store.Open(dir)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		documents, err := db.ListStandingDocuments()
		if err != nil {
			db.Close()
			t.Fatalf("%s: %v", name, err)
		}
		for _, d := range documents {
			for field, raw := range map[string]string{
				"created_at": d.CreatedAt, "updated_at": d.UpdatedAt,
			} {
				at, err := time.Parse(time.RFC3339, raw)
				if err != nil {
					t.Errorf("%s: document %s %s = %q does not parse: %v",
						name, d.ID, field, raw, err)
					continue
				}
				if !at.Before(earliest) {
					t.Errorf("%s: document %s %s = %s is not before the earliest "+
						"condition now %s — a second clock in a pinned lane's window",
						name, d.ID, field, raw, earliest.Format(time.RFC3339))
				}
			}
		}
		db.Close()
	}
}

func earliestConditionNow(t *testing.T) time.Time {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "trials", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no trial files: %v", err)
	}
	earliest := time.Time{}
	for _, file := range files {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var conditions []struct {
			Now string `json:"now"`
		}
		if err := json.Unmarshal(body, &conditions); err != nil {
			continue
		}
		for _, c := range conditions {
			if strings.TrimSpace(c.Now) == "" {
				continue
			}
			at, err := time.Parse(time.RFC3339, c.Now)
			if err != nil {
				t.Fatalf("%s: now %q does not parse: %v", file, c.Now, err)
			}
			if earliest.IsZero() || at.Before(earliest) {
				earliest = at
			}
		}
	}
	if earliest.IsZero() {
		t.Fatal("no condition pins a now")
	}
	return earliest
}
