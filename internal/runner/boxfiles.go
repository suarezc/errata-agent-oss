package runner

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"mime"
	"os"
	"path"
	"path/filepath"
	"strings"

	"errata-agent/internal/browser"
	"errata-agent/internal/files"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const (
	EventFilePut  = "file.put"
	EventFileSent = "file.sent"

	// EventFileFetched is written when a box command reads a stored file, with the
	// channel and the sha256 of the bytes it was handed.
	EventFileFetched = "file.fetched"
)

const (
	MetaFileName        = "name"
	MetaFileDescription = "description"
)

// FileLimit is the most one stored file may weigh, in either direction.
const FileLimit = 25 << 20

var (
	ErrFileVaultTyped = errors.New("that picture shows a page that received a vault secret, " +
		"so it does not go to the box")
	ErrNoFile = errors.New("that artifact holds no file and no words")

	ErrWorkerSends = errors.New("a worker sends nothing to the owner, so nothing was sent")
)

type BoxFile struct {
	Artifact store.Artifact
	Name     string
	Type     string
	Data     []byte
}

// Get returns a stored file, or the words of an artifact that holds no file.
func (c *BoxCall) Get(id string) (BoxFile, error) {
	r := c.kit.runner
	artifact, err := r.Store.GetArtifact(r.Store.ResolveID(strings.TrimSpace(id)))
	if err != nil {
		return BoxFile{}, err
	}
	if r.vaultShot(artifact) {
		return BoxFile{}, ErrFileVaultTyped
	}
	out := BoxFile{Artifact: artifact}
	if onDisk(r.Store.DataDir(), artifact) {
		rel, _ := artifact.Meta["path"].(string)
		where := filepath.Join(r.Store.DataDir(), filepath.Clean("/"+rel))
		info, err := os.Stat(where)
		if err != nil {
			return BoxFile{}, err
		}
		if info.Size() > FileLimit {
			return BoxFile{}, fmt.Errorf("that file is %d bytes, past the %d a box takes",
				info.Size(), FileLimit)
		}
		if out.Data, err = os.ReadFile(where); err != nil {
			return BoxFile{}, err
		}
	} else if body := strings.TrimSpace(artifact.Body); body != "" {
		out.Data = []byte(artifact.Body)
	} else {
		return BoxFile{}, ErrNoFile
	}
	out.Type = fileType(out.Data, "")
	out.Name = FileName(artifact, out.Type)
	c.fetchedOne(artifact.ID)
	digest := sha256.Sum256(out.Data)
	_ = r.Store.Append(EventFileFetched, store.EventIDs{
		TaskID: c.kit.task.ID, StepID: c.kit.step.ID, ArtifactID: artifact.ID,
	}, map[string]any{"channel": c.kit.channel, "sha256": hex.EncodeToString(digest[:])})
	return out, nil
}

// FetchedLookups is how many of the latest file.fetched events a picture's hash is
// matched against.
const FetchedLookups = 500

// fetchedAs is the artifact a box on this channel fetched with these bytes, or empty.
func (c *BoxCall) fetchedAs(sum string) string {
	sum = strings.ToLower(strings.TrimSpace(sum))
	if sum == "" || c.kit.channel == "" {
		return ""
	}
	events, err := c.kit.runner.Store.EventsOfType(EventFileFetched, FetchedLookups)
	if err != nil {
		return ""
	}
	for _, event := range events {
		var fetched struct {
			Channel string `json:"channel"`
			Sum     string `json:"sha256"`
		}
		if event.ArtifactID == nil || json.Unmarshal(event.Payload, &fetched) != nil {
			continue
		}
		if fetched.Channel == c.kit.channel && fetched.Sum == sum {
			return *event.ArtifactID
		}
	}
	return ""
}

func (r *Runner) vaultShot(artifact store.Artifact) bool {
	if artifact.Kind != store.KindEvidence || artifact.StepID == nil {
		return false
	}
	contentType, _ := artifact.Meta["contentType"].(string)
	if !strings.HasPrefix(strings.ToLower(contentType), "image/") {
		return false
	}
	return r.typedAfterVault(*artifact.StepID, artifact.ID)
}

// FileName is the name a file was stored under, or its title as a slug followed by
// the end of its id, so two files never share a name.
func FileName(artifact store.Artifact, contentType string) string {
	if name, _ := artifact.Meta[MetaFileName].(string); strings.TrimSpace(name) != "" {
		return files.CleanName(name)
	}
	ext := files.Ext(contentType)
	if artifact.Kind == store.KindHTML {
		ext = ".html"
	}
	if ext == "" {
		rel, _ := artifact.Meta["path"].(string)
		ext = strings.ToLower(path.Ext(rel))
	}
	if ext == "" {
		ext = ".bin"
	}
	stem := files.Slug(artifact.Title)
	if stem == "" {
		stem = string(artifact.Kind)
	}
	tail := strings.ToLower(artifact.ID)
	if len(tail) > 6 {
		tail = tail[len(tail)-6:]
	}
	return stem + "-" + tail + ext
}

// fileType reads the type from the bytes. A text file takes the text type its
// name's extension gives, so a CSV is served as text/csv.
func fileType(data []byte, name string) string {
	kind := files.Detect(data)
	if kind.Class == files.ClassText {
		if byName := mime.TypeByExtension(strings.ToLower(path.Ext(name))); strings.HasPrefix(byName, "text/") {
			return byName
		}
	}
	if kind.Type == "" {
		return "application/octet-stream"
	}
	return kind.Type
}

type Printed struct {
	From   string
	Images int
	Loaded int
	MS     *int64
}

// Put stores a file from the box on the record, under this task and step.
func (c *BoxCall) Put(name, description string, data []byte, printed *Printed) (store.Artifact, error) {
	return c.kit.runner.keepOnRecord(c.kit.task, c.kit.step, newFile{
		Name: name, Description: description, Data: data, Printed: printed, Via: "box",
	})
}

type newFile struct {
	Name        string
	Description string
	Body        string
	Data        []byte
	Printed     *Printed
	Via         string
	Meta        map[string]any
}

// keepOnRecord writes the bytes under the task's files and records them as one
// artifact of the step: a pdf when the bytes are a PDF, and a file otherwise.
func (r *Runner) keepOnRecord(task store.Task, step store.Step, in newFile) (store.Artifact, error) {
	name, data, description, printed := files.CleanName(in.Name), in.Data, in.Description, in.Printed
	if name == "" {
		return store.Artifact{}, errors.New("a stored file needs a name")
	}
	if len(data) > FileLimit {
		return store.Artifact{}, fmt.Errorf("the file is %d bytes, past the %d the record takes",
			len(data), FileLimit)
	}
	contentType := fileType(data, name)
	pdf := files.Detect(data).Class == files.ClassPDF
	if printed != nil && !pdf {
		return store.Artifact{}, errors.New("a printed file has to be a PDF, and these bytes are " +
			contentType)
	}
	digest := sha256.Sum256(data)
	sum := hex.EncodeToString(digest[:])
	rel := filepath.Join("tasks", task.ID, "files", sum[:16], name)
	if err := keepFile(r.Store.DataDir(), rel, data); err != nil {
		return store.Artifact{}, err
	}

	kind := store.KindFile
	meta := map[string]any{}
	for key, value := range in.Meta {
		meta[key] = value
	}
	meta["path"], meta["contentType"], meta["bytes"], meta["sha256"] = rel, contentType, len(data), sum
	meta[MetaFileName], meta["via"] = name, in.Via
	if description = strings.TrimSpace(description); description != "" {
		meta[MetaFileDescription] = description
	}
	body := description
	if in.Body != "" {
		body = in.Body
	}
	pages := 0
	if pdf {
		kind = store.KindPDF
		pages = browser.PDFPages(data)
		meta["pages"] = pages
	}
	if printed != nil {
		meta["printedFrom"], meta["images"], meta["loaded"] = printed.From, printed.Images, printed.Loaded
	}

	var artifact store.Artifact
	err := r.Store.Tx(func(tx *store.Store) error {
		var err error
		artifact, err = tx.AddArtifact(store.ArtifactInput{
			TaskID: task.ID, EntryID: tx.EntryUnder(task.ID), StepID: step.ID,
			Kind: kind, Title: name, Body: body, Meta: meta,
		})
		if err != nil {
			return err
		}
		ids := store.EventIDs{TaskID: task.ID, StepID: step.ID, ArtifactID: artifact.ID}
		if err := tx.Append(EventArtifactCreated, ids, map[string]any{
			"kind": string(kind), "title": name, "file": rel,
		}); err != nil {
			return err
		}
		if printed != nil {
			made := map[string]any{
				"artifact": artifact.ID, "from": printed.From, "pages": pages,
				"bytes": len(data), "images": printed.Images, "loaded": printed.Loaded,
				"via": in.Via,
			}
			if printed.MS != nil {
				made["ms"] = *printed.MS
			}
			return tx.Append(EventFileMade, ids, made)
		}
		return tx.Append(EventFilePut, ids, map[string]any{
			"artifact": artifact.ID, "name": name, "type": contentType, "bytes": len(data),
			"via": in.Via,
		})
	})
	return artifact, err
}

// keepFile writes a file once. The same bytes under the same name are the same file.
func keepFile(dataDir, rel string, data []byte) error {
	where := filepath.Join(dataDir, rel)
	if held, err := os.ReadFile(where); err == nil {
		if bytes.Equal(held, data) {
			return nil
		}
		return fmt.Errorf("%s already holds other bytes", rel)
	}
	if err := os.MkdirAll(filepath.Dir(where), 0o700); err != nil {
		return err
	}
	return os.WriteFile(where, data, 0o600)
}

// Find lists stored files, newest first.
func (c *BoxCall) Find(words []string, limit int) ([]BoxFile, error) {
	found, err := c.kit.runner.Store.FindFiles(words, limit)
	if err != nil {
		return nil, err
	}
	out := make([]BoxFile, 0, len(found))
	for _, artifact := range found {
		if c.kit.runner.vaultShot(artifact) {
			continue
		}
		contentType, _ := artifact.Meta["contentType"].(string)
		out = append(out, BoxFile{Artifact: artifact, Type: contentType,
			Name: FileName(artifact, contentType)})
	}
	return out, nil
}

// Send tells the owner the text with the file attached, the way tell does. An
// empty text sends the file's name. A worker's box sends nothing.
func (c *BoxCall) Send(ctx context.Context, id, text string) (schema.TellSent, error) {
	kit := c.kit
	r := kit.runner
	if kit.seat == schema.Worker {
		return schema.TellSent{}, ErrWorkerSends
	}
	artifact, err := r.Store.GetArtifact(r.Store.ResolveID(strings.TrimSpace(id)))
	if err != nil {
		return schema.TellSent{}, err
	}
	if strings.TrimSpace(text) == "" {
		contentType, _ := artifact.Meta["contentType"].(string)
		text = FileName(artifact, contentType)
	}
	r.Push.Compose(ctx, true, notify.TypingFilesSend)
	entry, went, _ := kit.tellOne(1, schema.TellMessage{Text: strings.TrimSpace(text),
		Attach: artifact.ID}, nil, r.Store.EntryUnder(kit.task.ID))
	r.Push.Compose(ctx, false, notify.TypingNotSent)
	if went {
		_ = r.Store.Append(EventFileSent, store.EventIDs{
			TaskID: kit.task.ID, StepID: kit.step.ID, ArtifactID: artifact.ID,
		}, map[string]any{"artifact": artifact.ID, "told": entry.Artifact,
			"attached": entry.Attached, "reason": entry.Reason, "channels": entry.Channels})
	}
	return entry, nil
}
