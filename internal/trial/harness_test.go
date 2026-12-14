package trial

import (
	"os"
	"path/filepath"
	"testing"
)

func TestTheHarnessPrintMovesWithTheHarnessAndNotWithThePin(t *testing.T) {
	root := t.TempDir()
	put := func(rel, body string) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("internal/trial/run.go", "package trial")
	put("trials/testsite.json", "[]")
	put("trials/gate.json", `{"commit":"a"}`)
	put("internal/trial/run_test.go", "package trial")

	first, err := HarnessPrint(root, "model=terra parallel=12")
	if err != nil {
		t.Fatal(err)
	}
	put("trials/gate.json", `{"commit":"b"}`)
	put("internal/trial/run_test.go", "package trial // changed")
	if again, _ := HarnessPrint(root, "model=terra  parallel=12"); again != first {
		t.Errorf("the pin or a test moved the print: %s, then %s", first, again)
	}
	if other, _ := HarnessPrint(root, "model=terra parallel=6"); other == first {
		t.Error("a lane setting did not move the print")
	}
	put("trials/testsite.json", `[{"name":"x"}]`)
	if moved, _ := HarnessPrint(root, "model=terra parallel=12"); moved == first {
		t.Error("a trials file did not move the print")
	}
	if _, err := HarnessPrint(t.TempDir(), ""); err == nil {
		t.Error("an empty root printed")
	}
}
