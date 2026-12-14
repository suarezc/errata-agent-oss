package store

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func aSubject() PreferenceFile {
	return PreferenceFile{
		ID:      "errata-communication-style",
		Aliases: []string{"tone", "direct-no-bluffing", `say "I don't know"`, "one, two"},
		Text: "Stated explicitly by [[user]] on 2026-09-05, after this agent dressed up a " +
			"claim:\n\n> \"let's not state things we haven't checked\"\n\n" +
			"**Direct, no bluffing.** Consistent with [[research-and-receipts]].\n\n" +
			"Inferred from how [[user]] answers: short volleys suit them.",
	}
}

func TestAPreferenceFileIsWrittenInTheVaultShapeAndReadBack(t *testing.T) {
	s := openTestStore(t)
	written, raw, err := s.WritePreferenceFile(aSubject())
	if err != nil {
		t.Fatal(err)
	}
	if written.Path != "errata/communication-style.md" {
		t.Errorf("path = %q, want the agent's own subdirectory", written.Path)
	}
	for _, want := range []string{
		"---\nid: errata-communication-style\ntype: preference\n",
		`aliases: [tone, direct-no-bluffing, "say \"I don't know\"", "one, two"]`,
		"\n---\n\nStated explicitly by [[user]] on 2026-09-05",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("the file does not carry %q:\n%s", want, raw)
		}
	}
	if _, body, _ := strings.Cut(raw, "\n---\n\n"); body != aSubject().Text+"\n" {
		t.Errorf("below the frontmatter the file is not its prose and nothing else:\n%s", raw)
	}
	onDisk, err := os.ReadFile(filepath.Join(s.DataDir(), MemoryDir, PreferencesDir,
		"errata", "communication-style.md"))
	if err != nil || string(onDisk) != raw {
		t.Fatalf("on disk = %q (%v)", onDisk, err)
	}

	files, err := s.PreferenceFiles()
	if err != nil || len(files) != 1 {
		t.Fatalf("files = %+v (%v)", files, err)
	}
	back := files[0]
	if back.ID != written.ID || strings.Join(back.Aliases, "|") !=
		strings.Join(aSubject().Aliases, "|") || back.Text != aSubject().Text {
		t.Errorf("read back as %+v", back)
	}
	if strings.Join(back.Links, ",") != "user,research-and-receipts" {
		t.Errorf("links = %v", back.Links)
	}

	hits, err := s.SearchRecord([]string{"bluffing"})
	if err != nil || len(hits) == 0 || hits[0].ID != written.ID {
		t.Errorf("a search for an alias found %+v (%v)", hits, err)
	}
	hits, err = s.SearchRecord([]string{"volleys"})
	if err != nil || len(hits) == 0 || hits[0].ID != written.ID ||
		!strings.Contains(hits[0].Body, "short volleys") {
		t.Errorf("a search for a word of the prose found %+v (%v)", hits, err)
	}
}

func TestAWikilinkIsItsIDWithoutTheLabel(t *testing.T) {
	links := Wikilinks("By [[user]], see [[food-and-drink|food]] and [[user]] and [[x#y]].")
	if strings.Join(links, ",") != "user,food-and-drink,x" {
		t.Errorf("links = %v", links)
	}
	for id, valid := range map[string]bool{
		"food-and-drink": true, "errata-reminders": true, "user": false,
		"Food": false, "a--b": false, "": false, "doc-01M2": false,
	} {
		if ValidPreferenceID(id) != valid {
			t.Errorf("ValidPreferenceID(%q) = %v", id, !valid)
		}
	}
}

func TestTheMemoryIsCommittedToItsOwnRepository(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on this machine")
	}
	s := openTestStore(t)
	if err := s.CommitMemory("nothing yet"); err != nil {
		t.Fatalf("a commit with nothing written failed: %v", err)
	}
	if _, _, err := s.WritePreferenceFile(aSubject()); err != nil {
		t.Fatal(err)
	}
	if err := s.CommitMemory("Tending 2026-09-21: 1 file(s) written, 1 new"); err != nil {
		t.Fatal(err)
	}
	if err := s.CommitMemory("again"); err != nil {
		t.Fatalf("a commit with nothing changed failed: %v", err)
	}
	log, err := git(filepath.Join(s.DataDir(), MemoryDir), "log", "--format=%an %s")
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(log) != "errata-agent Tending 2026-09-21: 1 file(s) written, 1 new" {
		t.Errorf("git log = %q", log)
	}
}

func TestProseHoldingAHeadingAndBulletsReadsBackWordForWord(t *testing.T) {
	s := openTestStore(t)
	text := "Stated by [[user]].\n\n## What to do\n\n- Never book seafood.\n- Book (window seat): always"
	if _, _, err := s.WritePreferenceFile(PreferenceFile{ID: "food", Text: text}); err != nil {
		t.Fatal(err)
	}
	files, err := s.PreferenceFiles()
	if err != nil || len(files) != 1 || files[0].Text != text {
		t.Fatalf("files = %+v (%v)", files, err)
	}
}

func TestAnIDTheRecordKeepsForSomethingElseIsNoFileID(t *testing.T) {
	for _, id := range []string{"user", "owner", "t12", "m3", "d4", "sh2", "b9", "w1"} {
		if ValidPreferenceID(id) {
			t.Errorf("%q is taken for a file id", id)
		}
	}
	for _, id := range []string{"travel", "mp3-players", "t", "errata-owner-tone"} {
		if !ValidPreferenceID(id) {
			t.Errorf("%q is refused as a file id", id)
		}
	}
}

func TestFilesWrittenTogetherAreWrittenAllOrNone(t *testing.T) {
	s := openTestStore(t)
	root := s.PreferenceRoot()
	if err := os.MkdirAll(filepath.Join(root, "travel.md.writing"), 0o700); err != nil {
		t.Fatal(err)
	}
	_, _, err := s.WritePreferenceFiles([]PreferenceFile{
		{ID: "food", Text: "One."},
		{ID: "travel", Text: "Two."},
	})
	if err == nil {
		t.Fatal("a write that could not finish succeeded")
	}
	files, err := s.PreferenceFiles()
	if err != nil || len(files) != 0 {
		t.Errorf("a failed write left %+v (%v)", files, err)
	}
	if _, err := os.Stat(filepath.Join(root, "food.md.writing")); !os.IsNotExist(err) {
		t.Errorf("a failed write left its scratch behind (%v)", err)
	}
}

func TestAFileThatCannotBeReadIsSkippedAndNamedOnce(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads every file")
	}
	s := openTestStore(t)
	if _, _, err := s.WritePreferenceFiles([]PreferenceFile{
		{ID: "food", Text: "One."},
		{ID: "travel", Text: "Two."},
	}); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(s.PreferenceRoot(), "food.md")
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o600) })
	for range 2 {
		files, err := s.PreferenceFiles()
		if err != nil || len(files) != 1 || files[0].ID != "travel" {
			t.Fatalf("files = %+v (%v)", files, err)
		}
	}
	named, err := s.EventsOfType(EventPreferenceUnreadable, 10)
	if err != nil || len(named) != 1 || !strings.Contains(string(named[0].Payload), "food.md") {
		t.Errorf("unreadable events = %+v (%v)", named, err)
	}
}

func TestARecordWritesItsFilesOnlyWhereItsDirectoryIsItsOwn(t *testing.T) {
	root := t.TempDir()
	live, err := Open(filepath.Join(root, "data"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { live.Close() })
	if err := os.WriteFile(filepath.Join(root, "Makefile"), []byte("test:\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(root, "data", "copy.db"),
		filepath.Join(root, "copy.db")} {
		copied, err := OpenFile(path)
		if err != nil {
			t.Fatal(err)
		}
		_, _, err = copied.WritePreferenceFile(aSubject())
		copied.Close()
		if !errors.Is(err, ErrNotOwnMemory) || !strings.Contains(err.Error(), "empty directory") {
			t.Errorf("%s wrote beside another record: %v", path, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "data", MemoryDir)); !os.IsNotExist(err) {
		t.Errorf("the live memory directory was touched (%v)", err)
	}

	alone, err := OpenFile(filepath.Join(t.TempDir(), "copy.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { alone.Close() })
	if _, _, err := alone.WritePreferenceFile(aSubject()); err != nil {
		t.Errorf("a copy alone in its directory was refused: %v", err)
	}
}
