package store

import (
	"errors"
	"sync"
	"testing"
	"time"
)

func aFile(t *testing.T, db *Store) Artifact {
	t.Helper()
	task, err := db.CreateTask("make me a one-page PDF of the two rooms", Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	artifact, err := db.AddArtifact(ArtifactInput{
		TaskID: task.ID, StepID: "s1", Kind: KindPDF, Title: "The two rooms",
		Body: "The two rooms, printed to PDF.",
		Meta: map[string]any{"path": "two-rooms.pdf", "contentType": "application/pdf"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return artifact
}

func TestAOneTimeShareIsTakenOnceAndThenIsNotThere(t *testing.T) {
	db := openTestStore(t)
	file := aFile(t, db)

	share, err := db.AddShareOnce(file.ID, "0123456789abcdef0123456789abcdef",
		time.Now().Add(30*time.Minute).UTC().Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	if !share.Once {
		t.Fatal("the share was not made one-time")
	}
	if _, _, found := db.ShareByKey(share.Key); !found {
		t.Fatal("a fresh one-time address answers nothing")
	}
	if _, took := db.TakeShare(share.ID); !took {
		t.Fatal("the first fetch did not take it")
	}
	if _, _, found := db.ShareByKey(share.Key); found {
		t.Error("a spent one-time address still answers")
	}

	taken, err := db.GetShare(share.ID)
	if err != nil {
		t.Fatal(err)
	}
	if taken.TakenAt == nil {
		t.Error("the share does not say when it was taken")
	}

	open, err := db.AddShare(file.ID, "fedcba9876543210fedcba9876543210", ShareOwner, "")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if _, took := db.TakeShare(open.ID); !took {
			t.Fatalf("fetch %d of an ordinary share was refused", i+1)
		}
	}
}

func TestOnlyOneOfTwoFetchesAtOnceTakesTheShare(t *testing.T) {
	db := openTestStore(t)
	file := aFile(t, db)
	share, err := db.AddShareOnce(file.ID, "00112233445566778899aabbccddeeff",
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	took := make([]bool, 4)
	for i := range took {
		wg.Add(1)
		go func(n int) {
			defer wg.Done()
			_, got := db.TakeShare(share.ID)
			took[n] = got
		}(i)
	}
	wg.Wait()
	wins := 0
	for _, got := range took {
		if got {
			wins++
		}
	}
	if wins != 1 {
		t.Errorf("%d of 4 simultaneous fetches took a one-time address", wins)
	}
}

func TestAShareOutOfTimeIsNotThere(t *testing.T) {
	db := openTestStore(t)
	file := aFile(t, db)
	share, err := db.AddShareOnce(file.ID, "ffeeddccbbaa99887766554433221100",
		time.Now().Add(-time.Minute).UTC().Format(time.RFC3339))
	if err != nil {
		t.Fatal(err)
	}
	if _, _, found := db.ShareByKey(share.Key); found {
		t.Error("an address that expired a minute ago still answers")
	}
}

func TestAShareThatOpensWithoutSignInCannotBeMadeWithoutAnExpiry(t *testing.T) {
	db := openTestStore(t)
	file := aFile(t, db)
	for _, scope := range []string{SharePublic, ShareCarrier} {
		if _, err := db.AddShare(file.ID, "k-"+scope, scope, ""); !errors.Is(err, ErrShareNeedsExpiry) {
			t.Errorf("a %s share with no expiry was answered %v", scope, err)
		}
	}
	if _, err := db.AddShare(file.ID, "k-bad", SharePublic, "next week"); err == nil {
		t.Error("a public share with an expiry that is not RFC3339 was made")
	}
	if _, err := db.AddShare(file.ID, "k-none", "", ""); err == nil {
		t.Error("a share with no scope was made")
	}
	shares, err := db.ListShares()
	if err != nil || len(shares) != 0 {
		t.Fatalf("shares = %+v (%v)", shares, err)
	}
	private, err := db.AddShare(file.ID, "k-owner", ShareOwner, "")
	if err != nil || !private.Signed() || private.ExpiresAt != nil {
		t.Fatalf("the owner share = %+v (%v)", private, err)
	}
}

func TestARowFromBeforeScopesIsPublicAndListedUntilRevoked(t *testing.T) {
	db := openTestStore(t)
	file := aFile(t, db)
	if _, err := db.q.Exec(`INSERT INTO shares (id, artifact_id, key, created_at)
		VALUES ('sh-old', ?, 'old-key', '2026-09-15T12:00:00.000Z')`, file.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddShare(file.ID, "k-owner", ShareOwner, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddShare(file.ID, "k-public", SharePublic,
		time.Now().Add(time.Hour).UTC().Format(time.RFC3339)); err != nil {
		t.Fatal(err)
	}
	forever, err := db.PublicForever()
	if err != nil || len(forever) != 1 || forever[0].ID != "sh-old" ||
		forever[0].Scope != SharePublic {
		t.Fatalf("public with no expiry = %+v (%v)", forever, err)
	}
	if _, err := db.RevokeShare("sh-old"); err != nil {
		t.Fatal(err)
	}
	if forever, _ := db.PublicForever(); len(forever) != 0 {
		t.Errorf("a revoked share is still listed: %+v", forever)
	}
}
