package store

import (
	"crypto/subtle"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"
)

// Scopes of a share. An owner share opens only for the signed-in owner. A public
// share opens for anybody until it expires. A carrier share opens for Linq or
// Twilio fetching one attachment, for minutes.
const (
	ShareOwner   = "owner"
	SharePublic  = "public"
	ShareCarrier = "carrier"
)

type Share struct {
	ID         string `json:"id"`
	ArtifactID string `json:"artifactId"`
	Scope      string `json:"scope"`

	Key       string  `json:"key"`
	CreatedAt string  `json:"createdAt"`
	ExpiresAt *string `json:"expiresAt,omitempty"`
	RevokedAt *string `json:"revokedAt,omitempty"`

	Once    bool    `json:"once,omitempty"`
	TakenAt *string `json:"takenAt,omitempty"`
}

func (s Share) Live(at time.Time) bool {
	if s.RevokedAt != nil {
		return false
	}
	if s.Once && s.TakenAt != nil {
		return false
	}
	if s.ExpiresAt == nil {
		return true
	}
	until, err := time.Parse(time.RFC3339, strings.TrimSpace(*s.ExpiresAt))
	if err != nil {
		return false
	}
	return at.Before(until)
}

// Signed reports whether opening the share needs the owner's sign-in.
func (s Share) Signed() bool { return s.Scope == ShareOwner }

func (s Share) Masked() string {
	if len(s.Key) <= 6 {
		return "…"
	}
	return s.Key[:6] + "…"
}

const shareColumns = "id, artifact_id, scope, key, created_at, expires_at, revoked_at, once, taken_at"

func scanShare(sc interface{ Scan(...any) error }) (Share, error) {
	var share Share
	once := 0
	err := sc.Scan(&share.ID, &share.ArtifactID, &share.Scope, &share.Key, &share.CreatedAt,
		&share.ExpiresAt, &share.RevokedAt, &once, &share.TakenAt)
	share.Once = once != 0
	return share, err
}

// ErrShareNeedsExpiry is returned for a public or carrier share with no expiry.
var ErrShareNeedsExpiry = errors.New("a share that opens without sign-in needs an expiry")

func (s *Store) AddShare(artifactID, key, scope, expires string) (Share, error) {
	return s.addShare(artifactID, key, scope, expires, false)
}

func (s *Store) AddShareOnce(artifactID, key, expires string) (Share, error) {
	return s.addShare(artifactID, key, ShareCarrier, expires, true)
}

func (s *Store) addShare(artifactID, key, scope, expires string, once bool) (Share, error) {
	artifactID = strings.TrimSpace(artifactID)
	if _, err := s.GetArtifact(artifactID); err != nil {
		return Share{}, err
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return Share{}, fmt.Errorf("a share needs a key")
	}
	switch scope {
	case ShareOwner, SharePublic, ShareCarrier:
	default:
		return Share{}, fmt.Errorf("a share's scope is %s, %s or %s, not %q",
			ShareOwner, SharePublic, ShareCarrier, scope)
	}
	expires = strings.TrimSpace(expires)
	if expires != "" {
		if _, err := time.Parse(time.RFC3339, expires); err != nil {
			return Share{}, fmt.Errorf("a share's expiry is RFC3339 with an offset, not %q", expires)
		}
	} else if scope != ShareOwner {
		return Share{}, ErrShareNeedsExpiry
	}
	id, err := s.nextID(seqShare)
	if err != nil {
		return Share{}, err
	}
	share := Share{ID: id, ArtifactID: artifactID, Scope: scope, Key: key,
		CreatedAt: now(), Once: once}
	if expires != "" {
		share.ExpiresAt = ptr(expires)
	}
	single := 0
	if once {
		single = 1
	}
	_, err = s.q.Exec(
		`INSERT INTO shares (id, artifact_id, scope, key, created_at, expires_at, revoked_at, once)
		 VALUES (?, ?, ?, ?, ?, ?, NULL, ?)`,
		share.ID, share.ArtifactID, share.Scope, share.Key, share.CreatedAt,
		nullable(expires), single)
	return share, err
}

func (s *Store) TakeShare(id string) (Share, bool) {
	share, err := s.GetShare(strings.TrimSpace(id))
	if err != nil {
		return Share{}, false
	}
	if !share.Once {
		return share, true
	}
	at := now()
	result, err := s.q.Exec(
		"UPDATE shares SET taken_at = ? WHERE id = ? AND taken_at IS NULL", at, share.ID)
	if err != nil {
		return Share{}, false
	}
	if rows, err := result.RowsAffected(); err != nil || rows == 0 {
		return Share{}, false
	}
	share.TakenAt = ptr(at)
	return share, true
}

func (s *Store) ShareByKey(key string) (Share, Artifact, bool) {
	key = strings.TrimSpace(key)
	if key == "" {
		return Share{}, Artifact{}, false
	}
	rows, err := s.q.Query("SELECT " + shareColumns +
		" FROM shares WHERE revoked_at IS NULL ORDER BY id ASC")
	if err != nil {
		return Share{}, Artifact{}, false
	}
	defer rows.Close()
	found, hit := Share{}, false
	for rows.Next() {
		share, err := scanShare(rows)
		if err != nil {
			return Share{}, Artifact{}, false
		}
		if subtle.ConstantTimeCompare([]byte(share.Key), []byte(key)) == 1 &&
			share.Live(time.Now()) {
			found, hit = share, true
		}
	}
	if !hit {
		return Share{}, Artifact{}, false
	}
	artifact, err := s.GetArtifact(found.ArtifactID)
	if err != nil {
		return Share{}, Artifact{}, false
	}
	return found, artifact, true
}

func (s *Store) ListShares() ([]Share, error) {
	return s.shares("SELECT " + shareColumns + " FROM shares ORDER BY id DESC")
}

// PublicForever lists the public shares that have no expiry and are not revoked.
// Only older rows are like that.
func (s *Store) PublicForever() ([]Share, error) {
	return s.shares("SELECT "+shareColumns+" FROM shares"+
		" WHERE scope = ? AND expires_at IS NULL AND revoked_at IS NULL ORDER BY id ASC",
		SharePublic)
}

func (s *Store) shares(query string, args ...any) ([]Share, error) {
	rows, err := s.q.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Share{}
	for rows.Next() {
		share, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, share)
	}
	return out, rows.Err()
}

func (s *Store) RevokeShare(id string) (Share, error) {
	share, err := s.GetShare(id)
	if err != nil {
		return Share{}, err
	}
	if share.RevokedAt != nil {
		return share, nil
	}
	at := now()
	if _, err := s.q.Exec("UPDATE shares SET revoked_at = ? WHERE id = ?", at, id); err != nil {
		return Share{}, err
	}
	share.RevokedAt = ptr(at)
	return share, nil
}

func (s *Store) GetShare(id string) (Share, error) {
	share, err := scanShare(s.q.QueryRow(
		"SELECT "+shareColumns+" FROM shares WHERE id = ?", strings.TrimSpace(id)))
	if err == sql.ErrNoRows {
		return Share{}, notFound("share not found: %s", id)
	}
	return share, err
}

func (s *Store) LiveShares() int {
	shares, err := s.ListShares()
	if err != nil {
		return 0
	}
	at, live := time.Now(), 0
	for _, share := range shares {
		if share.Live(at) {
			live++
		}
	}
	return live
}
