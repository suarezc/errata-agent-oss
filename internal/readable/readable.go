package readable

import (
	"strings"
)

const (
	MinWords = 10

	MinFactWords = 3

	LinkyWords = 4

	ManyLinks = 3
)

func Main(text string) string {
	blocks := []block{}
	for _, raw := range strings.Split(strings.TrimSpace(text), "\n\n") {
		kept, said := []string{}, false
		for _, line := range strings.Split(raw, "\n") {
			if !keeps(line) {
				continue
			}
			kept = append(kept, line)
			if !strings.HasPrefix(strings.TrimSpace(line), "#") {
				said = true
			}
		}
		if len(kept) > 0 {
			blocks = append(blocks, block{text: strings.Join(kept, "\n"), said: said})
		}
	}
	out := strings.TrimSpace(strings.Join(withoutEmptyHeadings(blocks), "\n\n"))
	if out == "" {
		return strings.TrimSpace(text)
	}
	return out
}

type block struct {
	text string
	said bool
}

func Heading(text string) string {
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, "#") {
			continue
		}
		if said := strings.TrimSpace(strings.TrimLeft(trimmed, "#")); said != "" {
			return said
		}
	}
	return ""
}

func keeps(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}

	if strings.HasPrefix(trimmed, "#") {
		return true
	}

	if strings.Contains(trimmed, " | ") {
		return true
	}
	bare, links := withoutLinks(trimmed)
	words := len(strings.Fields(bare))
	if links >= ManyLinks && words < links*LinkyWords {

		return false
	}
	if words >= MinWords {
		return true
	}

	return links == 0 && words >= MinFactWords && carriesAFigure(bare)
}

func withoutEmptyHeadings(blocks []block) []string {
	out := []string{}
	for i, b := range blocks {
		if b.said {
			out = append(out, b.text)
			continue
		}
		for _, after := range blocks[i+1:] {
			if after.said {
				out = append(out, b.text)
				break
			}
		}
	}
	return out
}

func withoutLinks(line string) (string, int) {
	var b strings.Builder
	links, depth := 0, 0
	for i := 0; i < len(line); i++ {
		switch {
		case depth == 0 && line[i] == '(' && isAddress(line[i:]):
			depth, links = 1, links+1
		case depth > 0 && line[i] == '(':
			depth++
		case depth > 0 && line[i] == ')':
			depth--
		case depth == 0:
			b.WriteByte(line[i])
		}
	}
	return b.String(), links
}

func isAddress(rest string) bool {
	for _, scheme := range []string{"(http://", "(https://", "(mailto:", "(tel:"} {
		if strings.HasPrefix(rest, scheme) {
			return true
		}
	}
	return false
}

func carriesAFigure(text string) bool {
	for i := 0; i < len(text); {
		if text[i] < '0' || text[i] > '9' {
			i++
			continue
		}
		j := i
		for j < len(text) && text[j] >= '0' && text[j] <= '9' {
			j++
		}
		if !isYear(text[i:j]) {
			return true
		}
		i = j
	}
	return false
}

func isYear(digits string) bool {
	if len(digits) != 4 {
		return false
	}
	return digits[0] == '1' && digits[1] == '9' || digits[0] == '2' && digits[1] == '0'
}
