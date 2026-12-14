// Package files reads a file's type from its bytes, names files, makes the copy of a
// picture a model is shown, and reads text, pictures and PDFs. It imports nothing of
// the server's, because the errata binary carries it.
package files

import (
	"bytes"
	"net/http"
	"path"
	"strings"
	"unicode/utf8"
)

const (
	ClassEmpty   = "empty"
	ClassText    = "text"
	ClassPicture = "picture"
	ClassPDF     = "pdf"
	ClassUnknown = "unknown"
)

type Kind struct {
	Type  string `json:"type"`
	Class string `json:"class"`
}

const sniffLimit = 8 << 10

// Detect never trusts a name or a declared type. A PDF may start after up to 1024
// bytes of other matter, as the PDF specification allows.
func Detect(data []byte) Kind {
	if len(data) == 0 {
		return Kind{Class: ClassEmpty}
	}
	head := data[:min(len(data), 1024)]
	switch {
	case bytes.Contains(head, []byte("%PDF-")):
		return Kind{Type: "application/pdf", Class: ClassPDF}
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return Kind{Type: "image/png", Class: ClassPicture}
	case bytes.HasPrefix(data, []byte{0xFF, 0xD8, 0xFF}):
		return Kind{Type: "image/jpeg", Class: ClassPicture}
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return Kind{Type: "image/gif", Class: ClassPicture}
	case len(data) >= 12 && string(data[:4]) == "RIFF" && string(data[8:12]) == "WEBP":
		return Kind{Type: "image/webp", Class: ClassPicture}
	}
	sample := data[:min(len(data), sniffLimit)]
	detected := http.DetectContentType(sample)
	if strings.HasPrefix(detected, "text/") && !bytes.Contains(sample, []byte{0}) {
		return Kind{Type: textType(detected, sample), Class: ClassText}
	}
	return Kind{Type: detected, Class: ClassUnknown}
}

func textType(detected string, sample []byte) string {
	if strings.HasPrefix(detected, "text/plain") && !utf8.Valid(trimCut(sample)) {
		return "text/plain"
	}
	return detected
}

// trimCut drops a rune the sample cut in half, so a valid file is not called invalid.
func trimCut(sample []byte) []byte {
	for i := 0; i < 3 && len(sample) > 0; i++ {
		if utf8.Valid(sample) {
			return sample
		}
		sample = sample[:len(sample)-1]
	}
	return sample
}

var extensions = map[string]string{
	"application/pdf":  ".pdf",
	"image/png":        ".png",
	"image/jpeg":       ".jpg",
	"image/gif":        ".gif",
	"image/webp":       ".webp",
	"text/html":        ".html",
	"text/csv":         ".csv",
	"text/markdown":    ".md",
	"text/xml":         ".xml",
	"application/json": ".json",
	"text/plain":       ".txt",
}

func Ext(contentType string) string {
	kind, _, _ := strings.Cut(strings.ToLower(strings.TrimSpace(contentType)), ";")
	return extensions[strings.TrimSpace(kind)]
}

const NameLimit = 120

// CleanName keeps a name a person gave and makes it safe as one path element.
func CleanName(name string) string {
	name = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r < 0x20 || r == 0x7f {
			return '-'
		}
		return r
	}, strings.TrimSpace(name))
	name = strings.TrimLeft(strings.Join(strings.Fields(name), " "), ".-")
	if runes := []rune(name); len(runes) > NameLimit {
		ext := path.Ext(name)
		if len([]rune(ext)) > 10 {
			ext = ""
		}
		name = string(runes[:NameLimit-len([]rune(ext))]) + ext
	}
	return name
}

// Slug turns a title into lower-case words joined by hyphens, at most 60 bytes.
func Slug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
			dash = false
		case !dash && b.Len() > 0:
			b.WriteByte('-')
			dash = true
		}
		if b.Len() >= 60 {
			break
		}
	}
	return strings.Trim(b.String(), "-")
}
