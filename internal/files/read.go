package files

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	StatusText    = "text"
	StatusPicture = "picture"
	StatusPDF     = "pdf"
	StatusEmpty   = "empty"
	StatusCorrupt = "corrupt"
	StatusUnknown = "unknown"
)

const (
	// TextLimit is the most text one read prints.
	TextLimit = 100_000

	// PDFPagesShown is the most pages of a PDF one read shows as pictures.
	PDFPagesShown = 4

	// PDFDPI keeps a Letter page near 680 by 880 pixels.
	PDFDPI = 80
)

type Reading struct {
	Status string `json:"status"`
	Type   string `json:"type,omitempty"`
	Bytes  int    `json:"bytes"`

	Text string `json:"text,omitempty"`

	// TextBytes is the length of the whole text when Text holds only its start.
	TextBytes int `json:"textBytes,omitempty"`

	Pages int `json:"pages,omitempty"`

	// Title is the title a PDF gives itself; errata files read does not print it.
	Title string `json:"-"`

	// First and Last are the pages Pictures shows, counted from 1.
	First int `json:"first,omitempty"`
	Last  int `json:"last,omitempty"`

	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`

	Detail string `json:"detail,omitempty"`

	Pictures []Picture `json:"-"`
}

// Read answers from the bytes alone. A PDF is read with poppler's pdfinfo, pdftotext
// and pdftoppm, which must be on PATH; from is the first page to show, counted from 1.
func Read(ctx context.Context, data []byte, from int) Reading {
	kind := Detect(data)
	out := Reading{Type: kind.Type, Bytes: len(data)}
	switch kind.Class {
	case ClassEmpty:
		out.Status = StatusEmpty
	case ClassText:
		out.Status = StatusText
		out.Text, out.TextBytes = cutText(data)
	case ClassPicture:
		picture, err := Viewable(data)
		if err != nil {
			if kind.Type == "image/webp" {
				out.Status = StatusUnknown
				out.Detail = "a WebP picture; this reader shows PNG, JPEG and GIF pictures"
				return out
			}
			out.Status, out.Detail = StatusCorrupt, err.Error()
			return out
		}
		out.Status = StatusPicture
		out.Width, out.Height = picture.Width, picture.Height
		out.Pictures = []Picture{picture}
	case ClassPDF:
		return readPDF(ctx, data, from, out)
	default:
		out.Status = StatusUnknown
	}
	return out
}

func cutText(data []byte) (string, int) {
	text := strings.ToValidUTF8(string(data), "�")
	if len(text) <= TextLimit {
		return text, 0
	}
	cut := TextLimit
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut], len(text)
}

// ErrNoPoppler means the machine has no pdfinfo, so no PDF can be read on it.
var ErrNoPoppler = errors.New("pdfinfo is not on this machine")

func readPDF(ctx context.Context, data []byte, from int, out Reading) Reading {
	dir, err := os.MkdirTemp("", "errata-read-")
	if err != nil {
		out.Status, out.Detail = StatusUnknown, err.Error()
		return out
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "file.pdf")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		out.Status, out.Detail = StatusUnknown, err.Error()
		return out
	}
	out = pdfText(ctx, file, out)
	if out.Status != StatusPDF {
		return out
	}
	out.Text, out.TextBytes = cutText([]byte(out.Text))

	if from < 1 {
		from = 1
	}
	if from > out.Pages {
		out.Detail = join(out.Detail,
			fmt.Sprintf("it has %d pages, so there is no page %d to show", out.Pages, from))
		return out
	}
	last := min(out.Pages, from+PDFPagesShown-1)
	prefix := filepath.Join(dir, "page")
	if _, _, err := poppler(ctx, "pdftoppm", "-r", strconv.Itoa(PDFDPI), "-jpeg",
		"-f", strconv.Itoa(from), "-l", strconv.Itoa(last), file, prefix); err != nil {
		out.Detail = join(out.Detail, "pdftoppm could not draw its pages: "+err.Error())
		return out
	}
	drawn, _ := filepath.Glob(prefix + "-*.jpg")
	sort.Strings(drawn)
	for _, one := range drawn {
		raw, err := os.ReadFile(one)
		if err != nil {
			continue
		}
		picture, err := Viewable(raw)
		if err != nil {
			continue
		}
		out.Pictures = append(out.Pictures, picture)
	}
	if len(out.Pictures) > 0 {
		out.First, out.Last = from, from+len(out.Pictures)-1
	}
	return out
}

// PDFText reads a PDF's page count, title and whole text with pdfinfo and
// pdftotext, and draws no pages. Text holds no words when the PDF has no text layer.
func PDFText(ctx context.Context, data []byte) Reading {
	out := Reading{Type: "application/pdf", Bytes: len(data)}
	dir, err := os.MkdirTemp("", "errata-read-")
	if err != nil {
		out.Status, out.Detail = StatusUnknown, err.Error()
		return out
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "file.pdf")
	if err := os.WriteFile(file, data, 0o600); err != nil {
		out.Status, out.Detail = StatusUnknown, err.Error()
		return out
	}
	return pdfText(ctx, file, out)
}

func pdfText(ctx context.Context, file string, out Reading) Reading {
	info, warned, err := poppler(ctx, "pdfinfo", file)
	if errors.Is(err, ErrNoPoppler) {
		out.Status, out.Detail = StatusUnknown, err.Error()
		return out
	}
	if err != nil {
		out.Status = StatusCorrupt
		out.Detail = "the bytes start as a PDF and pdfinfo could not read them: " + err.Error()
		return out
	}
	if warned != "" {
		out.Detail = "pdfinfo read it with warnings: " + warned
	}
	out.Pages, _ = strconv.Atoi(infoField(info, "Pages"))
	out.Title = infoField(info, "Title")
	if out.Pages < 1 {
		out.Status, out.Detail = StatusCorrupt, "pdfinfo found no pages in it"
		return out
	}

	text, _, err := poppler(ctx, "pdftotext", "-layout", "-enc", "UTF-8", file, "-")
	if err != nil {
		out.Status = StatusCorrupt
		out.Detail = "pdfinfo read it and pdftotext could not: " + err.Error()
		return out
	}
	out.Status, out.Text = StatusPDF, text
	return out
}

func infoField(info, name string) string {
	for _, line := range strings.Split(info, "\n") {
		if rest, found := strings.CutPrefix(line, name+":"); found {
			return strings.TrimSpace(rest)
		}
	}
	return ""
}

func poppler(ctx context.Context, name string, args ...string) (string, string, error) {
	path, err := exec.LookPath(name)
	if err != nil {
		if name == "pdfinfo" {
			return "", "", ErrNoPoppler
		}
		return "", "", fmt.Errorf("%s is not on this machine", name)
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		said := firstLines(strings.TrimSpace(stderr.String()), 3)
		if said == "" {
			said = err.Error()
		}
		return "", "", errors.New(said)
	}
	return stdout.String(), firstLines(strings.TrimSpace(stderr.String()), 3), nil
}

func join(a, b string) string {
	if a == "" {
		return b
	}
	return a + "; " + b
}

func firstLines(text string, n int) string {
	lines := strings.Split(text, "\n")
	if len(lines) > n {
		lines = lines[:n]
	}
	return strings.Join(lines, " ")
}
