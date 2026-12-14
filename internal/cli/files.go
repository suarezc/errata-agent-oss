package cli

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/files"
)

// fileLimit matches the server's: the most one stored file may weigh.
const fileLimit = 25 << 20

// workDir is where get writes a file when --to names no path.
var workDir = "/work"

const printWall = 2 * time.Minute

func filesFamily() family {
	return family{
		name: "files",
		line: "Files on the record: fetch, store, print, read, find and send them.",
		about: `A file on the record is kept for good. It has an id, such as
artifact-01ARZ3NDEKTSV4RRFFQ69G5FAV, and a name, such as nyc-food-diary.pdf. A
photo the owner sent is a file on the record, and so is a PDF this agent
printed. Every file on the record belongs to the one owner, so a file from any
earlier task can be fetched, read, put in a new file and sent.

A file on this box lasts only as long as the box. A file stored with put or
print is on the record. It is filed under the task the bash command runs in.`,
		verbs: []verb{filesGet(), filesPut(), filesPrint(), filesRead(), filesFind(), filesSend()},
	}
}

func filesGet() verb {
	return verb{
		name:  "get",
		line:  "Put a stored file in /work under its name, and print the path.",
		usage: "errata files get <id> [--to <path>] [--json]",
		args:  1,
		about: `The file is written to /work/<name>, or to the path --to names. The name
is the one the file was stored under. A file stored without a name, such as a
photo the owner sent, is named from its title and the end of its id, for
example picture-from-the-owner-8k2q1a.jpg.

A file already at that path with the same bytes is left as it is. A file there
with other bytes is not replaced, and the call exits 1.

An artifact that holds words and no file, such as a draft, is written as its
words. A screenshot of a page that received a vault secret is not written.

It prints the path it wrote. --json adds the id, the name, the type and the
size.`,
		bind: func(fs *flag.FlagSet) func(*env) error {
			to := fs.String("to", "", "write the file to this `path` instead of /work/<name>")
			return func(e *env) error { return getFile(e, e.args[0], *to) }
		},
	}
}

func filesPut() verb {
	return verb{
		name:  "put",
		line:  "Store a file from this box on the record, and print its id.",
		usage: "errata files put <path> [--name <name>] [--description <text>] [--json]",
		args:  1,
		about: `The record keeps the file for good. The copy on this box is gone when the
box is. The type is read from the bytes, not from the name. Files up to 25 MB
are taken.

--name is the name the owner sees on an attachment, for example
nyc-food-diary-2026-09.csv. Without it the file keeps the name it has on this
box. --description is one sentence that says what the file is, and find
matches its words.

It prints the id, the name, the type and the size, and the page count of a
PDF.`,
		bind: func(fs *flag.FlagSet) func(*env) error {
			name := fs.String("name", "", "the `name` the file is stored under")
			description := fs.String("description", "", "one sentence that says what the file is")
			return func(e *env) error { return putFile(e, e.args[0], *name, *description) }
		},
	}
}

func filesPrint() verb {
	return verb{
		name:  "print",
		line:  "Print an HTML page to PDF on this box, check its images, and store the PDF.",
		usage: "errata files print <html> [--name <name>] [--description <text>] [--json]",
		args:  1,
		about: `The page is opened from its path in headless Chromium on this box. A
relative path in the page, such as photos/eggs.jpg, is read from the file next
to the page. An image loads only from a file on this box: the box reaches no
address on the web, and an artifact id is not an image address. errata files
get puts a stored photo in /work, where the page can name it.

After the page loads, every <img> on it is checked. When one did not load,
nothing is printed or stored, the call exits 1, and each image that did not load
is named by its src.

When every image loaded, the PDF is stored on the record, as put stores a
file. The call prints the PDF's id, its name, its page count, and how many
images loaded out of how many. The paper is US Letter unless the page's CSS
sets @page size. --name defaults to the page's name with .pdf in place of its
extension.`,
		bind: func(fs *flag.FlagSet) func(*env) error {
			name := fs.String("name", "", "the `name` the PDF is stored under")
			description := fs.String("description", "", "one sentence that says what the PDF is")
			return func(e *env) error { return printFile(e, e.args[0], *name, *description) }
		},
	}
}

func filesRead() verb {
	return verb{
		name:  "read",
		line:  "Read a stored file or a file on this box: text, a picture, or a PDF's text and pages.",
		usage: "errata files read (<id> | <path>) [--page <n>] [--json]",
		args:  1,
		about: `The argument is a stored file's id, or the path of a file on this box. The
type is read from the bytes, not from the name. The status line says what was
found:

  text     the text follows, up to 100,000 bytes
  picture  the picture is shown to you after this command's output
  pdf      the page count, then the text of every page; pictures of up to 4
           pages are shown to you after this command's output
  empty    the file has no bytes
  corrupt  the bytes start as a PDF or a picture and do not read as one;
           the detail line gives the reader's error
  unknown  the bytes are of a type this reader does not read; the type line
           names what they look like

--page is the first page of a PDF to show, counted from 1. One bash command
shows at most 8 pictures, and the shown line says how many were shown.`,
		bind: func(fs *flag.FlagSet) func(*env) error {
			page := fs.Int("page", 1, "the first `page` of a PDF to show, counted from 1")
			return func(e *env) error { return readFile(e, e.args[0], *page) }
		},
	}
}

func filesFind() verb {
	return verb{
		name:  "find",
		line:  "List stored files whose name or description holds every word, newest first.",
		usage: "errata files find [<word>...] [--limit <n>] [--json]",
		args:  anyArgs,
		about: `Each word must appear, in any case, in the file's name, its title or its
description. With no words it lists the newest files. A photo the owner sent is
described by the words the record keeps for it, such as "Picture from the owner
on imessage".

Each line gives the id, the time it was stored, the name and the description.`,
		bind: func(fs *flag.FlagSet) func(*env) error {
			limit := fs.Int("limit", 20, "list at most `n` files")
			return func(e *env) error { return findFiles(e, e.args, *limit) }
		},
	}
}

func filesSend() verb {
	return verb{
		name:  "send",
		line:  "Send a stored file to the owner as an attachment under its name.",
		usage: "errata files send <id> [--text <message>] [--json]",
		args:  1,
		about: `The owner gets one message with the file attached, sent the way tell sends
an attachment: on the channel the owner last wrote on, a picture as a picture,
and any other file as a document under its name. --text is the words of that
message. Without --text the message is the file's name. A message that is sent
cannot be taken back.

It prints the message's id, how the file went, and whether each channel took
the message. It exits 0 when the file went with the message on a channel, and
1 when it did not. Then the reason line says why, and the words may have gone
without the file. On a worker's box nothing is sent, and the call exits 1.`,
		bind: func(fs *flag.FlagSet) func(*env) error {
			text := fs.String("text", "", "the words of the message the file goes on")
			return func(e *env) error { return sendFile(e, e.args[0], *text) }
		},
	}
}

type fetched struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Type  string `json:"type"`
	Bytes int    `json:"bytes"`
	Path  string `json:"path,omitempty"`
	data  []byte
}

func fetch(e *env, id string) (fetched, error) {
	resp, err := e.bridge.do(http.MethodGet, "/box/files/"+url.PathEscape(id), nil, "", nil)
	if err != nil {
		return fetched{}, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, fileLimit+1))
	if err != nil {
		return fetched{}, &unreachable{"the file stopped mid-answer: " + err.Error()}
	}
	out := fetched{ID: resp.Header.Get("X-Errata-Id"), Type: resp.Header.Get("Content-Type"),
		Bytes: len(data), data: data}
	if _, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition")); err == nil {
		out.Name = files.CleanName(params["filename"])
	}
	if out.Name == "" {
		out.Name = files.CleanName(id)
	}
	if out.ID == "" {
		out.ID = id
	}
	return out, nil
}

func getFile(e *env, id, to string) error {
	file, err := fetch(e, id)
	if err != nil {
		return err
	}
	target := to
	if target == "" {
		target = filepath.Join(workDir, file.Name)
	}
	if held, err := os.ReadFile(target); err == nil {
		if !bytes.Equal(held, file.data) {
			return &refusal{fmt.Sprintf("errata: %s already holds a different file, so %s was not written",
				target, file.ID)}
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return &refusal{"errata: " + err.Error()}
		}
		if err := os.WriteFile(target, file.data, 0o644); err != nil {
			return &refusal{"errata: " + err.Error()}
		}
	}
	file.Path = target
	if e.json {
		return writeJSONLine(e.out, file)
	}
	_, err = fmt.Fprintln(e.out, target)
	return err
}

type stored struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Type        string `json:"type,omitempty"`
	Bytes       int    `json:"bytes,omitempty"`
	Pages       int    `json:"pages,omitempty"`
	Description string `json:"description,omitempty"`
	Title       string `json:"title,omitempty"`
	CreatedAt   string `json:"createdAt,omitempty"`

	Images *int `json:"images,omitempty"`
	Loaded *int `json:"loaded,omitempty"`
}

func store(e *env, data []byte, query url.Values) (stored, error) {
	var out stored
	err := e.bridge.call(http.MethodPost, "/box/files", query, "application/octet-stream",
		bytes.NewReader(data), &out)
	return out, err
}

func readLocal(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, &misuse{fmt.Sprintf("there is no file at %s", path)}
	}
	if info.IsDir() {
		return nil, &misuse{fmt.Sprintf("%s is a directory, not a file", path)}
	}
	if info.Size() > fileLimit {
		return nil, &refusal{fmt.Sprintf("errata: %s is %d bytes, past the %d the record takes",
			path, info.Size(), fileLimit)}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, &refusal{"errata: " + err.Error()}
	}
	return data, nil
}

func putFile(e *env, path, name, description string) error {
	data, err := readLocal(path)
	if err != nil {
		return err
	}
	if strings.TrimSpace(name) == "" {
		name = filepath.Base(path)
	}
	out, err := store(e, data, url.Values{"name": {name}, "description": {description}})
	if err != nil {
		return err
	}
	return writeStored(e, out)
}

func writeStored(e *env, out stored) error {
	if e.json {
		return writeJSONLine(e.out, out)
	}
	fields := []field{{"id", out.ID}, {"name", out.Name}, {"type", out.Type},
		{"bytes", strconv.Itoa(out.Bytes)}}
	if out.Pages > 0 {
		fields = append(fields, field{"pages", strconv.Itoa(out.Pages)})
	}
	if out.Images != nil && out.Loaded != nil {
		fields = append(fields, field{"images", fmt.Sprintf("%d of %d loaded", *out.Loaded, *out.Images)})
	}
	writeFields(e.out, fields)
	return nil
}

func printFile(e *env, page, name, description string) error {
	abs, err := filepath.Abs(page)
	if err != nil {
		return &misuse{err.Error()}
	}
	if info, err := os.Stat(abs); err != nil || info.IsDir() {
		return &misuse{fmt.Sprintf("there is no page at %s", page)}
	}
	chromium, err := findChromium()
	if err != nil {
		return &refusal{"errata: " + err.Error()}
	}
	ctx, cancel := context.WithTimeout(context.Background(), printWall)
	defer cancel()
	result, err := printPage(ctx, chromium, abs)
	if err != nil {
		return &refusal{fmt.Sprintf("errata: %s was not printed: %v", page, err)}
	}
	if broken := result.broken(); len(broken) > 0 {
		var b strings.Builder
		fmt.Fprintf(&b, "errata: %s was not printed, and nothing was stored: %d of %d images did not load",
			page, len(broken), len(result.Images))
		for _, one := range broken {
			fmt.Fprintf(&b, "\n  %s  (%s)", one.Src, one.Why)
		}
		return &refusal{b.String()}
	}
	if strings.TrimSpace(name) == "" {
		base := filepath.Base(abs)
		name = strings.TrimSuffix(base, filepath.Ext(base)) + ".pdf"
	}
	loaded := len(result.Images)
	out, err := store(e, result.PDF, url.Values{
		"name": {name}, "description": {description}, "print": {"1"},
		"from": {filepath.Base(abs)}, "images": {strconv.Itoa(loaded)},
		"loaded": {strconv.Itoa(loaded)},
	})
	if err != nil {
		return err
	}
	out.Images, out.Loaded = &loaded, &loaded
	return writeStored(e, out)
}

type reading struct {
	ID   string `json:"id,omitempty"`
	Name string `json:"name"`
	files.Reading
	Shown    int    `json:"shown"`
	NotShown string `json:"notShown,omitempty"`
}

func readFile(e *env, which string, page int) error {
	var data []byte
	out := reading{}
	if info, err := os.Stat(which); err == nil && !info.IsDir() {
		if data, err = readLocal(which); err != nil {
			return err
		}
		out.Name = filepath.Base(which)
	} else {
		file, err := fetch(e, which)
		if err != nil {
			return err
		}
		data, out.ID, out.Name = file.data, file.ID, file.Name
	}
	ctx, cancel := context.WithTimeout(context.Background(), printWall)
	defer cancel()
	out.Reading = files.Read(ctx, data, page)
	digest := sha256.Sum256(data)
	sum := hex.EncodeToString(digest[:])
	for n, picture := range out.Pictures {
		note := out.Name
		if out.Status == files.StatusPDF {
			note = fmt.Sprintf("%s, page %d of %d", out.Name, out.First+n, out.Pages)
		}
		if out.ID != "" {
			note += " (" + out.ID + ")"
		}
		var shown struct {
			Shown int `json:"shown"`
		}
		err := e.bridge.call(http.MethodPost, "/box/pictures",
			url.Values{"note": {note}, "id": {out.ID}, "sha256": {sum}},
			picture.Type, bytes.NewReader(picture.Data), &shown)
		if err != nil {
			out.NotShown = err.Error()
			break
		}
		out.Shown++
	}
	if e.json {
		return writeJSONLine(e.out, out)
	}
	writeReading(e.out, out)
	return nil
}

func writeReading(w io.Writer, out reading) {
	fields := []field{{"status", out.Status}}
	if out.ID != "" {
		fields = append(fields, field{"id", out.ID})
	}
	fields = append(fields, field{"name", out.Name})
	if out.Type != "" {
		fields = append(fields, field{"type", out.Type})
	}
	fields = append(fields, field{"bytes", strconv.Itoa(out.Bytes)})
	if out.Width > 0 {
		fields = append(fields, field{"size", fmt.Sprintf("%d x %d pixels", out.Width, out.Height)})
	}
	if out.Pages > 0 {
		fields = append(fields, field{"pages", strconv.Itoa(out.Pages)})
	}
	switch {
	case out.Shown > 0 && out.Status == files.StatusPDF:
		fields = append(fields, field{"shown", fmt.Sprintf("pages %d to %d, as pictures after this output",
			out.First, out.First+out.Shown-1)})
	case out.Shown > 0:
		fields = append(fields, field{"shown", "as a picture after this output"})
	case len(out.Pictures) > 0:
		fields = append(fields, field{"shown", "none"})
	}
	if out.NotShown != "" {
		fields = append(fields, field{"not shown", oneLine(out.NotShown)})
	}
	if out.Detail != "" {
		fields = append(fields, field{"detail", oneLine(out.Detail)})
	}
	if out.TextBytes > 0 {
		fields = append(fields, field{"text", fmt.Sprintf("the first %d of %d bytes follow",
			len(out.Text), out.TextBytes)})
	}
	writeFields(w, fields)
	if out.Text != "" {
		fmt.Fprintln(w)
		fmt.Fprintln(w, strings.TrimRight(out.Text, "\n"))
	}
}

func findFiles(e *env, words []string, limit int) error {
	if limit < 1 {
		return &misuse{"--limit counts files, so it is 1 or more"}
	}
	var out struct {
		Files []stored `json:"files"`
	}
	query := url.Values{"q": {strings.Join(words, " ")}, "limit": {strconv.Itoa(limit)}}
	if err := e.bridge.call(http.MethodGet, "/box/files", query, "", nil, &out); err != nil {
		return err
	}
	if e.json {
		return writeJSONLine(e.out, out)
	}
	if len(out.Files) == 0 {
		_, err := fmt.Fprintln(e.out, "no stored file matches")
		return err
	}
	for _, one := range out.Files {
		fmt.Fprintf(e.out, "%s  %s  %s", one.ID, dash(one.CreatedAt), one.Name)
		if one.Description != "" {
			fmt.Fprintf(e.out, "  %s", cut(oneLine(one.Description)))
		}
		fmt.Fprintln(e.out)
	}
	return nil
}

type sent struct {
	Artifact string `json:"artifact"`
	Attach   string `json:"attach"`
	Attached string `json:"attached"`
	Dropped  string `json:"dropped"`
	Reason   string `json:"reason"`
	Detail   string `json:"detail"`
	Channels []struct {
		Channel string `json:"channel"`
		Status  string `json:"status"`
		Code    int    `json:"code"`
		Detail  string `json:"detail"`
	} `json:"channels"`
}

func sendFile(e *env, id, text string) error {
	body, err := json.Marshal(map[string]string{"text": text})
	if err != nil {
		return err
	}
	var raw json.RawMessage
	if err := e.bridge.call(http.MethodPost, "/box/files/"+url.PathEscape(id)+"/send", nil,
		"application/json", bytes.NewReader(body), &raw); err != nil {
		return err
	}
	var out sent
	_ = json.Unmarshal(raw, &out)
	went := out.Attached != ""
	accepted := false
	for _, one := range out.Channels {
		if one.Status == "sent" {
			accepted = true
		}
	}
	if e.json {
		if _, err := fmt.Fprintln(e.out, strings.TrimSpace(string(raw))); err != nil {
			return err
		}
	} else {
		fields := []field{{"message", dash(out.Artifact)}, {"file", dash(out.Attach)}}
		if went {
			fields = append(fields, field{"attached", out.Attached})
		} else {
			fields = append(fields, field{"attached", "no"})
		}
		for _, one := range out.Channels {
			line := one.Status
			if one.Code != 0 {
				line += fmt.Sprintf(" (%d)", one.Code)
			}
			if one.Detail != "" {
				line += " " + oneLine(one.Detail)
			}
			fields = append(fields, field{"channel " + one.Channel, line})
		}
		if out.Reason != "" {
			fields = append(fields, field{"reason", out.Reason})
		}
		if out.Detail != "" {
			fields = append(fields, field{"detail", oneLine(out.Detail)})
		}
		writeFields(e.out, fields)
	}
	if !went || !accepted {
		return &refusal{fmt.Sprintf("errata: %s did not go to the owner", id)}
	}
	return nil
}

func writeJSONLine(w io.Writer, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(raw))
	return err
}
