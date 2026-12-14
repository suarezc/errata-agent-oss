package owner

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"

	"errata-agent/internal/home"
	"errata-agent/internal/store"
)

const SettingKey = "owner.key"

const KeyBytes = 16

const (
	Path      = "/o"
	Under     = Path + "/"
	SharePath = "/a/"
)

func Owns(path string) bool { return path == Path || strings.HasPrefix(path, Under) }

func Key(db *store.Store) (string, error) {
	if db == nil {
		return "", fmt.Errorf("no store to keep the owner secret in")
	}
	if value, found, err := db.Setting(SettingKey); err != nil {
		return "", err
	} else if key := strings.TrimSpace(value); found && key != "" {
		return key, nil
	}
	return Rotate(db)
}

func Rotate(db *store.Store) (string, error) {
	if db == nil {
		return "", fmt.Errorf("no store to keep the owner key in")
	}
	key, err := NewKey()
	if err != nil {
		return "", err
	}
	if err := db.SetSetting(SettingKey, key); err != nil {
		return "", err
	}
	return key, nil
}

func NewKey() (string, error) {
	raw := make([]byte, KeyBytes)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	return hex.EncodeToString(raw), nil
}

func Base(db *store.Store) string { return home.Base(db) }

func URL(db *store.Store) string {
	base := Base(db)
	if base == "" {
		return ""
	}
	return base + Path
}

const VaultPart = "/vault"

func VaultURL(db *store.Store) string {
	page := URL(db)
	if page == "" {
		return ""
	}
	return page + VaultPart
}

const (
	EventShared       = "artifact.shared"
	EventShareRevoked = "artifact.share_revoked"
	EventShareOpened  = "artifact.share_opened"
)

const (
	// PublicWindow is how long a public link lasts when nobody names an expiry.
	PublicWindow = 7 * 24 * time.Hour

	// CarrierWindow is how long Linq or Twilio may fetch an attachment's address.
	CarrierWindow = 15 * time.Minute
)

// Now is the wall clock a share's expiry is set from. It is never the trial
// clock: the route that serves a share compares against the wall clock.
var Now = time.Now

func Private(db *store.Store, artifactID, expires string) (store.Share, error) {
	return share(db, artifactID, store.ShareOwner, expires)
}

// Public shares always expire: an empty expires means PublicWindow from now.
func Public(db *store.Store, artifactID, expires string) (store.Share, error) {
	if strings.TrimSpace(expires) == "" {
		expires = Now().Add(PublicWindow).UTC().Format(time.RFC3339)
	}
	return share(db, artifactID, store.SharePublic, expires)
}

// Carrier makes the address Linq or Twilio fetches one attachment from, with no
// owner session. It opens for anybody holding it until CarrierWindow ends.
func Carrier(db *store.Store, artifactID string) (store.Share, error) {
	return share(db, artifactID, store.ShareCarrier,
		Now().Add(CarrierWindow).UTC().Format(time.RFC3339))
}

func share(db *store.Store, artifactID, scope, expires string) (store.Share, error) {
	if db == nil {
		return store.Share{}, fmt.Errorf("no store to keep the share in")
	}
	key, err := NewKey()
	if err != nil {
		return store.Share{}, err
	}
	var made store.Share
	if err := db.Tx(func(tx *store.Store) error {
		var err error
		made, err = tx.AddShare(artifactID, key, scope, expires)
		if err != nil {
			return err
		}
		return tx.Append(EventShared, store.EventIDs{ArtifactID: made.ArtifactID},
			map[string]any{"share": made.ID, "scope": scope, "expiresAt": expires})
	}); err != nil {
		return store.Share{}, err
	}
	return made, nil
}

// Revoke deletes no row and no file: the record is append-only.
func Revoke(db *store.Store, id, via string) (store.Share, error) {
	var share store.Share
	err := db.Tx(func(tx *store.Store) error {
		var err error
		share, err = tx.RevokeShare(id)
		if err != nil {
			return err
		}
		return tx.Append(EventShareRevoked, store.EventIDs{ArtifactID: share.ArtifactID},
			map[string]any{"share": share.ID, "artifact": share.ArtifactID, "via": via})
	})
	return share, err
}

const Raw = "raw"

func ShareRawURL(db *store.Store, key string) string {
	address := ShareURL(db, key)
	if address == "" {
		return ""
	}
	return address + "?" + Raw + "=1"
}

// ShareFileURL ends in the file's name, so a carrier that names an attachment after
// its address names it after the file.
func ShareFileURL(db *store.Store, key, name string) string {
	address := ShareURL(db, key)
	name = strings.TrimSpace(name)
	if address == "" || name == "" {
		return ShareRawURL(db, key)
	}
	return address + "/" + url.PathEscape(name) + "?" + Raw + "=1"
}

func ShareURL(db *store.Store, key string) string {
	base := Base(db)
	if base == "" || strings.TrimSpace(key) == "" {
		return ""
	}
	return base + SharePath + strings.TrimSpace(key)
}
