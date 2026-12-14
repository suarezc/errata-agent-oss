package store

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNoNoteWriterReadsTheOwner(t *testing.T) {
	root := filepath.Join("..", "..")

	writers := []string{
		filepath.Join(root, "internal", "store", "notes.go"),
		filepath.Join(root, "internal", "runner", "notes.go"),
	}

	fields := []string{
		"Owner.Name", "Owner.Email", "Owner.Phone", "Owner.Address",
		"owner.Name", "owner.Email", "owner.Phone", "owner.Address",
		"owner.City", "owner.PostalCode", "owner.HomeZip", "owner.Notes",
	}
	for _, path := range writers {
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		text := string(body)

		if strings.HasSuffix(path, filepath.Join("store", "notes.go")) {
			at := strings.Index(text, "func (s *Store) NoteBody")
			if at < 0 {
				t.Fatal("the refusal is gone from internal/store/notes.go")
			}
			end := strings.Index(text[at:], "\nfunc (s *Store) WriteNote")
			if end < 0 {
				t.Fatal("the refusal's end could not be found")
			}
			text = text[:at] + text[at+end:]
		}
		for _, field := range fields {
			if strings.Contains(text, field) {
				t.Errorf("%s reads the owner's %s to write a note", path, field)
			}
		}
	}
}
