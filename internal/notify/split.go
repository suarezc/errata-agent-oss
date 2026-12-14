package notify

import (
	"strings"
	"unicode/utf8"
)

const MaxBody = 1600

func Parts(text string, max int) []string {
	body := strings.TrimSpace(text)
	if body == "" {
		return nil
	}
	if len(body) <= max {
		return []string{body}
	}
	return packParagraphs(body, max)
}

func packParagraphs(text string, max int) []string {
	return pack(paragraphs(text), "\n\n", max, func(unit string) []string {
		return packLines(unit, max)
	})
}

func packLines(text string, max int) []string {
	return pack(strings.Split(text, "\n"), "\n", max, func(unit string) []string {
		return packWords(unit, max)
	})
}

func packWords(text string, max int) []string {
	return pack(strings.Split(text, " "), " ", max, func(unit string) []string {
		return cutRunes(unit, max)
	})
}

func pack(units []string, separator string, max int, finer func(string) []string) []string {
	parts := []string{}
	current := ""
	flush := func() {
		if trimmed := strings.TrimSpace(current); trimmed != "" {
			parts = append(parts, trimmed)
		}
		current = ""
	}
	for _, unit := range units {
		candidate := unit
		if current != "" {
			candidate = current + separator + unit
		}
		switch {
		case len(candidate) <= max:
			current = candidate
		case len(unit) <= max:
			flush()
			current = unit
		default:
			flush()
			pieces := finer(unit)
			for index, piece := range pieces {
				if index == len(pieces)-1 {

					current = piece
					break
				}
				if trimmed := strings.TrimSpace(piece); trimmed != "" {
					parts = append(parts, trimmed)
				}
			}
		}
	}
	flush()
	return parts
}

func paragraphs(text string) []string {
	out := []string{}
	current := []string{}
	flush := func() {
		if len(current) > 0 {
			out = append(out, strings.Join(current, "\n"))
			current = nil
		}
	}
	for _, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			flush()
			continue
		}
		current = append(current, line)
	}
	flush()
	return out
}

func cutRunes(text string, max int) []string {
	parts := []string{}
	for len(text) > max {
		cut := max
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		if cut == 0 {
			break
		}
		parts = append(parts, text[:cut])
		text = text[cut:]
	}
	if text != "" {
		parts = append(parts, text)
	}
	return parts
}
