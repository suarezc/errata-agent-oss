package turnlog

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestALogOnlyGrows(t *testing.T) {
	dir := t.TempDir()
	path := StepPath("t1", "s3")
	for _, reply := range []string{"first", "second", "third"} {
		if err := Append(dir, path, Turn{Kind: KindModel, Seat: SeatWorker, RawReply: reply}); err != nil {
			t.Fatal(err)
		}
	}
	turns, err := Read(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 3 {
		t.Fatalf("turns = %d", len(turns))
	}
	for i, turn := range turns {
		if turn.N != i+1 {
			t.Errorf("turn %d is numbered %d", i, turn.N)
		}
		if turn.At == "" {
			t.Errorf("turn %d has no timestamp", turn.N)
		}
	}
	if turns[2].RawReply != "third" {
		t.Errorf("last reply = %q", turns[2].RawReply)
	}
}

func TestTheNumberingSurvivesARestart(t *testing.T) {
	dir := t.TempDir()
	path := TaskPath("t9")
	if err := Append(dir, path, Turn{Kind: KindModel, Seat: SeatAgent}); err != nil {
		t.Fatal(err)
	}

	if err := Append(dir, path, Turn{Kind: KindModel, Seat: SeatAgent}); err != nil {
		t.Fatal(err)
	}
	turns, err := Read(dir, path)
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 2 || turns[1].N != 2 {
		t.Fatalf("turns = %+v", turns)
	}
}

func TestALogThatIsNotThereIsNoTurns(t *testing.T) {
	turns, err := Read(t.TempDir(), StepPath("t1", "s1"))
	if err != nil {
		t.Fatal(err)
	}
	if len(turns) != 0 {
		t.Fatalf("turns = %+v", turns)
	}
	var out bytes.Buffer
	if err := CopyTo(&out, t.TempDir(), StepPath("t1", "s1")); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("wrote %q", out.String())
	}
}

func TestCopyToStreamsTheBytesThatWereWritten(t *testing.T) {
	dir := t.TempDir()
	path := StepPath("t1", "s1")
	if err := Append(dir, path, Turn{Kind: KindTool, Seat: SeatWorker,
		ToolName: "search", ToolInput: "roas", ToolOutput: "4.1x"}); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := CopyTo(&out, dir, path); err != nil {
		t.Fatal(err)
	}
	onDisk, err := os.ReadFile(filepath.Join(dir, path))
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != string(onDisk) {
		t.Error("the stream and the file disagree")
	}
	if !strings.HasSuffix(out.String(), "\n") {
		t.Error("a line was written without its newline")
	}

	if strings.Contains(out.String(), `"prompt"`) {
		t.Errorf("a tool line carries model fields: %s", out.String())
	}
}

var rewrites = regexp.MustCompile(`(?i)(O_TRUNC|os\.Truncate|os\.Remove|os\.WriteFile|f\.Truncate)`)

func TestNothingHereRewritesALog(t *testing.T) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		t.Fatal("cannot locate the package source")
	}
	entries, err := os.ReadDir(filepath.Dir(file))
	if err != nil {
		t.Fatal(err)
	}
	checked := 0
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		source, err := os.ReadFile(filepath.Join(filepath.Dir(file), name))
		if err != nil {
			t.Fatal(err)
		}
		checked++
		if match := rewrites.Find(source); match != nil {
			t.Errorf("%s uses %q — a turn log is only ever appended to", name, match)
		}
	}
	if checked == 0 {
		t.Fatal("no source files were checked, so this test proves nothing")
	}
}

func TestTheNextNumberComesFromTheLastLine(t *testing.T) {
	big := strings.Repeat("x", 150<<10)
	cases := map[string]string{
		"empty":           "",
		"one line":        `{"n":1}` + "\n",
		"several":         `{"n":1}` + "\n" + `{"n":2}` + "\n" + `{"n":3}` + "\n",
		"partial last":    `{"n":1}` + "\n" + `{"n":2}` + "\n" + `{"n":3,"to`,
		"no newline":      `{"n":1}`,
		"long lines":      `{"n":1,"p":"` + big + `"}` + "\n" + `{"n":2,"p":"` + big + `"}` + "\n",
		"long partial":    `{"n":1,"p":"` + big + `"}` + "\n" + `{"n":2,"p":"` + big,
		"last has no n":   `{"n":1}` + "\n" + `{"at":"x"}` + "\n",
		"last is garbage": `{"n":1}` + "\n" + "not json\n",
	}
	for name, body := range cases {
		path := filepath.Join(t.TempDir(), "log.jsonl")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		want, err := count(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := lastN(path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if got != want {
			t.Errorf("%s: lastN %d, count %d", name, got, want)
		}
	}
	if n, err := lastN(filepath.Join(t.TempDir(), "missing.jsonl")); n != 0 || err != nil {
		t.Errorf("missing file: %d, %v", n, err)
	}
}

// A reader that stopped at an offset reads on from it, and a file is kept once.
func TestALogIsReadOnFromAnOffsetAndAFileIsKeptOnce(t *testing.T) {
	dir := t.TempDir()
	path := ChannelPath("loop")
	for _, said := range []string{"one", "two", "three"} {
		if err := Append(dir, path, Turn{Kind: KindItem, Seat: SeatAgent, ToolOutput: said}); err != nil {
			t.Fatal(err)
		}
	}
	whole, size, err := ReadFrom(dir, path, 0)
	if err != nil || int64(len(whole)) != size || strings.Count(string(whole), "\n") != 3 {
		t.Fatalf("the whole log is %d bytes of %d: %v", len(whole), size, err)
	}
	second := int64(strings.Index(string(whole), "\n") + 1)
	rest, _, err := ReadFrom(dir, path, second)
	if err != nil || string(rest) != string(whole[second:]) {
		t.Fatalf("from %d the log reads %q: %v", second, rest, err)
	}
	turns, err := Read(dir, path)
	if err != nil || len(turns) != 3 || turns[2].N != 3 || turns[2].ToolOutput != "three" {
		t.Fatalf("turns = %+v, %v", turns, err)
	}
	shot := ShotPath("t1", "s1", 2)
	if err := WriteShot(dir, shot, []byte("png")); err != nil {
		t.Fatal(err)
	}
	if err := WriteShot(dir, shot, []byte("again")); err == nil {
		t.Error("a kept file was written a second time")
	}
	if body, err := ReadFile(dir, shot); err != nil || string(body) != "png" {
		t.Errorf("the file reads %q, %v", body, err)
	}
	if rel, n := LastShot(dir, "t1", "s1"); rel != shot || n != 2 {
		t.Errorf("the last shot is %q, %d", rel, n)
	}
}
