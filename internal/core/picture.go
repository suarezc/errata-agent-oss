package core

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"os"
	"strings"

	"errata-agent/internal/files"
	"errata-agent/internal/notify"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

// ArrivalBytes is the most one file the owner sends may weigh: the record's file
// limit. A picture is scaled for the model after it is kept.
const ArrivalBytes = runner.FileLimit

// MaxMedia is the most files read off one inbound message.
const MaxMedia = 10

// NothingReadable stands in for an inbound message with no words or pictures.
const NothingReadable = "(a message arrived carrying neither words nor pictures " +
	"this build can read)"

var answerImages = map[string]string{"image/png": ".png", "image/jpeg": ".jpg"}

func ReadableImage(contentType string) bool {
	_, ok := answerImages[imageType(contentType)]
	return ok
}

func imageType(contentType string) string {
	kind, _, err := mime.ParseMediaType(contentType)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(contentType))
	}
	return strings.ToLower(kind)
}

const (
	PictureTitle = "Picture from the owner"
	ArrivalTitle = "Sent by the owner"
)

type keptArrival struct {
	Base64 string
	MIME   string
	Shown  bool

	Kind  string
	Bytes int

	Path       string
	ArtifactID string

	Wound string

	// Unreadable says why bytes sent as a picture do not decode. Such bytes are never
	// sent to the model as an image: the provider refuses the whole request.
	Unreadable string
}

func (c *Core) keptArrivals(door, span string, arrived []Arrival) []keptArrival {
	if len(arrived) == 0 {
		return nil
	}
	out := make([]keptArrival, 0, len(arrived))
	for _, one := range arrived {
		kept, err := c.keepArrival(door, span, one)
		if err != nil {
			_ = c.Store.Append(notify.EventRefused, store.EventIDs{TaskID: span},
				map[string]any{
					"reason": "what arrived on the message could not be kept",
					"type":   one.MIME, "error": err.Error(),
				})
			kept = keptArrival{Kind: imageType(one.MIME), Bytes: len(one.Bytes),
				Wound: err.Error()}
		}
		out = append(out, kept)
	}
	return out
}

func (c *Core) keepArrival(door, span string, one Arrival) (keptArrival, error) {
	kind := imageType(one.MIME)
	if one.Wound != "" || len(one.Bytes) == 0 {
		wound := one.Wound
		if wound == "" {
			wound = "nothing came back"
		}
		return keptArrival{Kind: kind, Wound: wound}, nil
	}

	digest := sha256.Sum256(one.Bytes)
	path := turnlog.MediaPath(door, hex.EncodeToString(digest[:])[:16]+extensionFor(kind))
	if err := turnlog.WriteFile(c.Store.DataDir(), path, one.Bytes); err != nil &&
		!errors.Is(err, os.ErrExist) {
		return keptArrival{}, err
	}
	kept := keptArrival{Kind: kind, Bytes: len(one.Bytes), Path: path}
	meta := map[string]any{
		"path": path, "contentType": kind, "bytes": len(one.Bytes),
	}
	title := ArrivalTitle
	if ReadableImage(kind) {
		if picture, err := files.Viewable(one.Bytes); err != nil {
			kept.Unreadable = err.Error()
			meta["unreadable"] = kept.Unreadable
		} else {
			// A picture within the edge can still be past what the provider takes.
			shown, shownKind := modelCopy(one.Bytes, kind)
			if len(shown) > files.PictureBytes {
				shown, shownKind = picture.Data, picture.Type
			}
			kept.Base64, kept.MIME, kept.Shown = base64.StdEncoding.EncodeToString(shown), shownKind, true
			meta["modelBytes"], meta["modelContentType"] = len(shown), shownKind
			title = PictureTitle
		}
	}
	artifact, err := c.Store.AddArtifact(store.ArtifactInput{
		TaskID: span, EntryID: c.entryUnder(span), Kind: store.KindSource, Title: title,
		Body: fmt.Sprintf("%s on %s: %s, %d bytes.", title, door, kind, len(one.Bytes)),
		Meta: meta,
	})
	if err != nil {
		return keptArrival{}, err
	}
	kept.ArtifactID = artifact.ID
	return kept, nil
}

func extensionFor(kind string) string {
	if suffix, is := answerImages[kind]; is {
		return suffix
	}
	if suffixes, err := mime.ExtensionsByType(kind); err == nil && len(suffixes) > 0 {
		return suffixes[0]
	}
	return ".bin"
}
