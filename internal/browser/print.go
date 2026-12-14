package browser

import (
	"context"
	"strings"
)

const (
	PaperWidthInches  = 8.5
	PaperHeightInches = 11.0
)

type Printer interface {
	Print(ctx context.Context, html string) ([]byte, error)
}

func CanPrint(session Session) (Printer, bool) {
	printer, ok := session.(Printer)
	return printer, ok
}

func PDFPages(pdf []byte) int {
	text := string(pdf)
	pages := 0
	for index := 0; ; {
		found := strings.Index(text[index:], "/Type")
		if found < 0 {
			return pages
		}
		index += found + len("/Type")
		rest := strings.TrimLeft(text[index:], " \r\n\t")
		if !strings.HasPrefix(rest, "/Page") {
			continue
		}
		after := rest[len("/Page"):]
		if after == "" || isPDFDelimiter(after[0]) {
			pages++
		}
	}
}

func isPDFDelimiter(b byte) bool {
	switch b {
	case ' ', '\r', '\n', '\t', '\f', 0, '/', '<', '>', '[', ']', '(', ')', '{', '}', '%':
		return true
	}
	return false
}
