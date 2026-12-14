package trial

import (
	"context"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/testsite"
)

func memoryCondition(t *testing.T, name string) Trial {
	t.Helper()
	loaded, err := Load(filepath.Join(testsite.RepoRoot(), MemoryFile))
	if err != nil {
		t.Fatal(err)
	}
	only, err := Only(loaded, []string{name})
	if err != nil {
		t.Fatal(err)
	}
	return only[0]
}

// writerWrites is a writer that writes files at the desk, which needs bwrap.
func writerWrites(t *testing.T, files map[string]string) *model.Registry {
	t.Helper()
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("bwrap is not installed")
	}
	t.Setenv(model.EnvProvider, model.ProviderMock)
	models := model.NewRegistry(nil)
	models.MockRules = []model.MockRule{model.DeskWrites(files)}
	return models
}

func passedAll(t *testing.T, records []Record) {
	t.Helper()
	if len(records) != 1 || records[0].Road == nil {
		t.Fatalf("records = %+v", records)
	}
	if len(records[0].Infra) > 0 {
		t.Fatalf("infra = %v", records[0].Infra)
	}
	for _, check := range records[0].Road.Checks {
		if !check.Passed {
			t.Errorf("%s: want %s, got %s", check.Name, check.Want, check.Got)
		}
	}
}

func TestAPersonConditionPassesOnAWriterThatWritesHerFile(t *testing.T) {
	root := t.TempDir()
	const name = "a-person-named-twice-gets-a-file"
	models := writerWrites(t, map[string]string{
		"$DOC": "09:12 [[user]] named [[mika-tanaka]] at the ryokan.",
		"entities/people/mika-tanaka.md": "---\ntitle: Mika Tanaka\ntype: front desk\n" +
			"status: active\naliases: [mika]\n---\n\n[[user]] said on 2026-09-10, \"My contact " +
			"at the ryokan is Mika Tanaka.\"\n\nMika runs the front desk and writes back in English.",
	})
	records, err := RunMemory(context.Background(), filepath.Join(root, name),
		filepath.Join(root, name+"-out"), "test", models, []Trial{memoryCondition(t, name)})
	if err != nil {
		t.Fatal(err)
	}
	passedAll(t, records)
	loaded, err := LoadRecords(filepath.Join(root, name+"-out"))
	if err != nil || len(loaded) != 1 || len(checksOf(loaded[0])) == 0 {
		t.Errorf("the gate reads %d records (%v)", len(loaded), err)
	}
}

func TestAMemoryConditionFailsOnAWriterThatDoesNothing(t *testing.T) {
	root := t.TempDir()
	records, err := RunMemory(context.Background(), filepath.Join(root, "data"),
		filepath.Join(root, "out"), "test", writerWrites(t, map[string]string{"$DOC": "Nothing moved."}),
		[]Trial{memoryCondition(t, "an-outdated-rule-is-removed")})
	if err != nil {
		t.Fatal(err)
	}
	failed := []string{}
	for _, check := range records[0].Road.Checks {
		if !check.Passed {
			failed = append(failed, check.Name)
		}
	}
	if strings.Join(failed, "|") != "the aisle rule is gone|the file holds the window rule|"+
		"the file no longer holds the aisle rule" {
		t.Errorf("failed = %v, want the removal, the window rule and the file's text", failed)
	}
}
