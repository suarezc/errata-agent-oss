package main

import (
	"bytes"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/owner"
	"errata-agent/internal/store"
)

type sharesFixture struct {
	dir          string
	photo, note  store.Artifact
	oldPhoto     string
	oldNote      string
	kept         []string
	photoOnDisk  string
	sharesBefore int
}

// sharesAt writes two public shares with no expiry, which revoke-public must revoke,
// and three it must leave: a public share that expires, an owner share and a carrier share.
func sharesAt(t *testing.T) sharesFixture {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	task, err := db.CreateTask("the diary", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	photo, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindSource, Title: "Picture from the owner",
		Meta: map[string]any{"path": "channel/imessage/media/abc.jpg", "contentType": "image/jpeg"},
	})
	if err != nil {
		t.Fatal(err)
	}
	note, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindDraft, Title: "Eight apartments", Body: "210 Alder St",
	})
	if err != nil {
		t.Fatal(err)
	}
	onDisk := filepath.Join(dir, "channel", "imessage", "media", "abc.jpg")
	if err := os.MkdirAll(filepath.Dir(onDisk), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(onDisk, []byte("JPEG"), 0o600); err != nil {
		t.Fatal(err)
	}
	var kept []string
	soon := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	for _, one := range []struct{ key, scope, expires string }{
		{"k-public-expiring", store.SharePublic, soon},
		{"k-owner", store.ShareOwner, ""},
		{"k-carrier", store.ShareCarrier, soon},
	} {
		made, err := db.AddShare(photo.ID, one.key, one.scope, one.expires)
		if err != nil {
			t.Fatal(err)
		}
		kept = append(kept, made.ID)
	}
	db.Close()

	raw, err := sql.Open("sqlite", filepath.Join(dir, store.DBFile))
	if err != nil {
		t.Fatal(err)
	}
	for _, row := range [][3]string{
		{"sh-old-photo", photo.ID, "k-old-photo"},
		{"sh-old-note", note.ID, "k-old-note"},
	} {
		if _, err := raw.Exec(`INSERT INTO shares (id, artifact_id, key, created_at)
			VALUES (?, ?, ?, '2026-09-15T12:00:00.000Z')`, row[0], row[1], row[2]); err != nil {
			t.Fatal(err)
		}
	}
	raw.Close()
	return sharesFixture{dir: dir, photo: photo, note: note, oldPhoto: "sh-old-photo",
		oldNote: "sh-old-note", kept: kept, photoOnDisk: onDisk, sharesBefore: 5}
}

func (f sharesFixture) run(t *testing.T, args ...string) string {
	t.Helper()
	var out bytes.Buffer
	if err := runShares(append([]string{"revoke-public", "--data", f.dir}, args...), &out); err != nil {
		t.Fatal(err)
	}
	return out.String()
}

func (f sharesFixture) open(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func TestRevokePublicDryRunListsAndChangesNothing(t *testing.T) {
	f := sharesAt(t)
	out := f.run(t, "--dry-run")
	for _, want := range []string{f.oldPhoto, f.oldNote, f.photo.ID, f.note.ID,
		"image/jpeg", "abc.jpg", "Eight apartments", "2026-09-15", "2 public share(s)"} {
		if !strings.Contains(out, want) {
			t.Errorf("the dry run does not say %q:\n%s", want, out)
		}
	}
	for _, key := range []string{"k-old-photo", "k-old-note"} {
		if strings.Contains(out, key) {
			t.Errorf("the dry run printed a key:\n%s", out)
		}
	}
	for _, id := range f.kept {
		if strings.Contains(out, id) {
			t.Errorf("the dry run lists %s, which is not public forever:\n%s", id, out)
		}
	}
	db := f.open(t)
	if forever, _ := db.PublicForever(); len(forever) != 2 {
		t.Errorf("after a dry run, public with no expiry = %+v", forever)
	}
	if events, _ := db.EventsOfType(owner.EventShareRevoked, 10); len(events) != 0 {
		t.Errorf("a dry run wrote %+v", events)
	}
}

func TestRevokePublicRevokesOnlyThePublicOnesAndDeletesNothing(t *testing.T) {
	f := sharesAt(t)
	out := f.run(t, "--apply")
	if !strings.Contains(out, "revoked 2") {
		t.Errorf("the run said:\n%s", out)
	}

	db := f.open(t)
	shares, err := db.ListShares()
	if err != nil || len(shares) != f.sharesBefore {
		t.Fatalf("shares after = %d (%v), want all %d rows kept", len(shares), err, f.sharesBefore)
	}
	revoked := map[string]bool{}
	for _, share := range shares {
		if share.RevokedAt != nil {
			revoked[share.ID] = true
		}
	}
	if len(revoked) != 2 || !revoked[f.oldPhoto] || !revoked[f.oldNote] {
		t.Errorf("revoked = %v, want the two public shares with no expiry", revoked)
	}

	events, err := db.EventsOfType(owner.EventShareRevoked, 10)
	if err != nil || len(events) != 2 {
		t.Fatalf("%s = %+v (%v)", owner.EventShareRevoked, events, err)
	}
	for _, event := range events {
		payload := string(event.Payload)
		named := (strings.Contains(payload, f.oldPhoto) && strings.Contains(payload, f.photo.ID)) ||
			(strings.Contains(payload, f.oldNote) && strings.Contains(payload, f.note.ID))
		if !named {
			t.Errorf("the event does not name its share and artifact: %s", payload)
		}
	}

	for _, id := range []string{f.photo.ID, f.note.ID} {
		if _, err := db.GetArtifact(id); err != nil {
			t.Errorf("artifact %s: %v", id, err)
		}
	}
	if body, err := os.ReadFile(f.photoOnDisk); err != nil || string(body) != "JPEG" {
		t.Errorf("the photo on disk = %q (%v)", body, err)
	}

	db.Close()
	if again := f.run(t, "--apply"); !strings.Contains(again, "0 public share(s)") {
		t.Errorf("a second run said:\n%s", again)
	}
}
