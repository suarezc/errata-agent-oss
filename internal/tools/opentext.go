package tools

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

const (
	PageText = "text"

	PageHTML = "html"

	PagePDF = "pdf"

	PageSignin = "signin"

	PageScript = "script"

	PageBlocked = "blocked"

	PageError = "error"
)

const SignInChars = 2000

const ShellChars = 200

func HTMLText(page, base string) (string, string) {
	e := &extractor{base: base}
	e.run(page)
	return e.title, e.text()
}

type textBlock struct {
	text  string
	tight bool
}

type extractor struct {
	base   string
	blocks []textBlock
	line   strings.Builder
	prefix string
	tight  bool

	href   string
	anchor int

	title   string
	inTitle bool

	skip string
}

var skipped = map[string]bool{
	"script": true, "style": true, "template": true, "svg": true,
}

var broken = map[string]bool{
	"p": true, "div": true, "section": true, "article": true, "header": true,
	"footer": true, "main": true, "nav": true, "aside": true, "ul": true,
	"ol": true, "dl": true, "dt": true, "dd": true, "table": true,
	"thead": true, "tbody": true, "tfoot": true, "form": true, "fieldset": true,
	"blockquote": true, "pre": true, "figure": true, "figcaption": true,
	"hr": true, "option": true, "label": true, "legend": true, "caption": true,
	"body": true, "html": true,
}

func (e *extractor) run(page string) {
	for i := 0; i < len(page); {
		if page[i] != '<' {
			next := strings.IndexByte(page[i:], '<')
			if next < 0 {
				e.write(page[i:])
				break
			}
			e.write(page[i : i+next])
			i += next
			continue
		}
		if strings.HasPrefix(page[i:], "<!--") {
			end := strings.Index(page[i:], "-->")
			if end < 0 {
				break
			}
			i += end + len("-->")
			continue
		}
		end := tagEnd(page, i)
		if end < 0 {
			break
		}
		e.tag(page[i+1 : end])
		i = end + 1
	}
	e.flush()
}

func tagEnd(page string, at int) int {
	quote := byte(0)
	for i := at + 1; i < len(page); i++ {
		c := page[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '"' || c == '\'':
			quote = c
		case c == '>':
			return i
		}
	}
	return -1
}

func (e *extractor) tag(raw string) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "!") || strings.HasPrefix(raw, "?") {
		return
	}
	closing := strings.HasPrefix(raw, "/")
	if closing {
		raw = strings.TrimSpace(strings.TrimPrefix(raw, "/"))
	}
	name := raw
	if cut := strings.IndexAny(name, " \t\r\n/"); cut >= 0 {
		name = name[:cut]
	}
	name = strings.ToLower(name)
	if e.skip != "" {
		if closing && name == e.skip {
			e.skip = ""
		}
		return
	}
	if !closing && skipped[name] {
		e.skip, e.inTitle = name, false
		e.flush()
		return
	}
	switch {
	case name == "title":
		e.inTitle = !closing
	case name == "br":
		e.flush()
	case len(name) == 2 && name[0] == 'h' && name[1] >= '1' && name[1] <= '6':
		e.flush()
		if !closing {
			e.prefix = strings.Repeat("#", int(name[1]-'0')) + " "
		}
	case name == "li":
		e.flush()
		if !closing {
			e.prefix, e.tight = "- ", true
		}
	case name == "tr":
		e.flush()
		e.tight = !closing
	case name == "td" || name == "th":
		if closing {
			e.cell()
		}
	case name == "a":
		if closing {
			e.link()
			return
		}
		e.href, e.anchor = attr(raw, "href"), e.line.Len()
	case broken[name]:
		e.flush()
	}
}

func (e *extractor) write(text string) {
	if e.skip != "" {
		return
	}
	if e.inTitle {
		e.title = collapse(e.title + " " + unescape(text))
		return
	}
	e.line.WriteString(unescape(text))
}

func (e *extractor) cell() {
	if collapse(e.line.String()) == "" {
		return
	}
	e.line.WriteString(" | ")
}

func (e *extractor) link() {
	href, words := strings.TrimSpace(e.href), e.line.String()
	e.href = ""
	if href == "" || e.anchor > len(words) || collapse(words[e.anchor:]) == "" {
		return
	}
	lower := strings.ToLower(href)
	if strings.HasPrefix(href, "#") || strings.HasPrefix(lower, "javascript:") {
		return
	}
	if base, err := url.Parse(e.base); err == nil && e.base != "" {
		if ref, err := url.Parse(href); err == nil {
			href = base.ResolveReference(ref).String()
		}
	}
	e.line.WriteString(" (" + href + ")")
}

func (e *extractor) flush() {
	text, prefix, tight := collapse(e.line.String()), e.prefix, e.tight
	e.line.Reset()
	e.prefix, e.tight = "", false
	text = strings.TrimSuffix(strings.TrimSpace(text), "|")
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	e.blocks = append(e.blocks, textBlock{text: prefix + text, tight: tight})
}

func (e *extractor) text() string {
	var b strings.Builder
	for i, block := range e.blocks {
		if i > 0 {
			gap := "\n\n"
			if block.tight && e.blocks[i-1].tight {
				gap = "\n"
			}
			b.WriteString(gap)
		}
		b.WriteString(block.text)
	}
	return b.String()
}

func collapse(text string) string { return strings.Join(strings.Fields(text), " ") }

var attrPattern = regexp.MustCompile(`(?is)([a-z0-9_:.-]+)\s*=\s*("[^"]*"|'[^']*'|[^\s"'>]+)`)

func attr(raw, want string) string {
	for _, found := range attrPattern.FindAllStringSubmatch(raw, -1) {
		if !strings.EqualFold(found[1], want) {
			continue
		}
		value := found[2]
		if len(value) > 1 && (value[0] == '"' || value[0] == '\'') {
			value = value[1 : len(value)-1]
		}
		return unescape(strings.TrimSpace(value))
	}
	return ""
}

var named = map[string]string{
	"amp": "&", "lt": "<", "gt": ">", "quot": `"`, "apos": "'",
	"nbsp": " ", "mdash": "—", "ndash": "–", "hellip": "…",
	"lsquo": "‘", "rsquo": "’", "ldquo": "“", "rdquo": "”", "middot": "·",
}

var entity = regexp.MustCompile(`&(#[0-9]+|#[xX][0-9a-fA-F]+|[a-zA-Z][a-zA-Z0-9]{1,10});`)

func unescape(text string) string {
	if !strings.Contains(text, "&") {
		return text
	}
	return entity.ReplaceAllStringFunc(text, func(found string) string {
		body := found[1 : len(found)-1]
		if body[0] != '#' {
			if to, ok := named[strings.ToLower(body)]; ok {
				return to
			}
			return found
		}
		digits, base := body[1:], 10
		if digits != "" && (digits[0] == 'x' || digits[0] == 'X') {
			digits, base = digits[1:], 16
		}
		code, err := strconv.ParseInt(digits, base, 32)
		if err != nil || code <= 0 || code > 0x10FFFF {
			return found
		}
		return string(rune(code))
	})
}

var passwordField = regexp.MustCompile(`(?is)<input[^>]*type\s*=\s*["']?password`)

func asksForAPassword(page, text string) bool {
	return len([]rune(text)) < SignInChars && passwordField.MatchString(page)
}

func drawsItself(page, text string) bool {
	if len([]rune(text)) >= SignInChars {
		return false
	}
	lower := strings.ToLower(text)
	for _, said := range []string{
		"javascript is required", "enable javascript", "requires javascript",
		"javascript to run",
	} {
		if strings.Contains(lower, said) {
			return true
		}
	}
	return len([]rune(text)) < ShellChars &&
		strings.Contains(strings.ToLower(page), "<script")
}

func refusesTheReader(page, text string) string {
	if len([]rune(text)) >= SignInChars {
		return ""
	}
	lower := strings.ToLower(text)
	for _, said := range []string{
		"captcha", "verify you are human", "are you a robot", "unusual traffic",
	} {
		if strings.Contains(lower, said) {
			return said
		}
	}

	markup := strings.ToLower(page)
	for _, marker := range []string{"cf-chl", "px-captcha", "datadome"} {
		if strings.Contains(markup, marker) {
			return marker
		}
	}
	return ""
}

var googleDocument = regexp.MustCompile(`^https?://docs\.google\.com/document/d/([A-Za-z0-9_-]+)`)

func DocumentAsText(address string) string {
	found := googleDocument.FindStringSubmatch(address)

	if found == nil || found[1] == "e" {
		return address
	}
	return "https://docs.google.com/document/d/" + found[1] + "/export?format=txt"
}
