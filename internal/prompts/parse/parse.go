package parse

import (
	"fmt"
	"regexp"
	"strings"
)

type Fault struct {
	Reason string

	Rule string

	Detail string

	Item int

	Name string
}

func (f *Fault) Error() string {
	if f == nil {
		return ""
	}
	return f.Reason + ": " + f.Detail
}

func (f *Fault) Payload() map[string]any {
	if f == nil {
		return nil
	}
	out := map[string]any{"rule": f.Rule, "detail": f.Detail}
	if f.Item > 0 {
		out["item"] = f.Item
	}
	if f.Name != "" {
		out["name"] = f.Name
	}
	return out
}

func fault(reason, rule, format string, args ...any) *Fault {
	return &Fault{Reason: reason, Rule: rule, Detail: fmt.Sprintf(format, args...)}
}

type element struct {
	attr        map[string]string
	body        string
	selfClosing bool
	start, end  int
}

func openTag(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?is)<` + name + `((?:"[^"]*"|'[^']*'|[^>"'])*?)(/?)>`)
}

func closeTag(name string) *regexp.Regexp {
	return regexp.MustCompile(`(?is)</` + name + `\s*>`)
}

func scan(text, name string) (found []element, unclosed int) {
	open, close := openTag(name), closeTag(name)
	unclosed = -1
	at := 0
	for at < len(text) {
		loc := open.FindStringSubmatchIndex(text[at:])
		if loc == nil {
			return found, unclosed
		}
		attrs := parseAttrs(text[at+loc[2] : at+loc[3]])
		selfClosing := text[at+loc[4]:at+loc[5]] == "/"
		if selfClosing {
			found = append(found, element{
				attr: attrs, selfClosing: true, start: at + loc[0], end: at + loc[1],
			})
			at += loc[1]
			continue
		}
		rest := text[at+loc[1]:]
		end := close.FindStringIndex(rest)
		if end == nil {
			if unclosed < 0 {
				unclosed = at + loc[0]
			}
			return found, unclosed
		}
		found = append(found, element{
			attr:  attrs,
			body:  rest[:end[0]],
			start: at + loc[0],
			end:   at + loc[1] + end[1],
		})
		at += loc[1] + end[1]
	}
	return found, unclosed
}

func one(text, name, reason, rule string) (element, *Fault) {
	found, unclosed := scan(text, name)
	if unclosed >= 0 {
		return element{}, fault(reason, rule, "the <%s> element was never closed", name)
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return element{}, fault(reason, rule, "the reply carries no <%s> element", name)
	default:
		return element{}, fault(reason, rule,
			"the reply carries %d <%s> elements, and only one of them can be the answer",
			len(found), name)
	}
}

var reAttr = regexp.MustCompile(`(?is)([a-z_][a-z0-9_-]*)\s*=\s*("[^"]*"|'[^']*'|[^\s>]+)`)

func parseAttrs(raw string) map[string]string {
	out := map[string]string{}
	for _, m := range reAttr.FindAllStringSubmatch(raw, -1) {
		value := m[2]
		if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') {
			value = value[1 : len(value)-1]
		}
		out[strings.ToLower(m[1])] = strings.TrimSpace(value)
	}
	return out
}

func idList(text string) []string {
	out := []string{}
	seen := map[string]bool{}
	for _, part := range strings.FieldsFunc(text, func(r rune) bool {
		return r == ',' || r == ';' || r == '\n' || r == '\r' || r == '\t' || r == ' '
	}) {
		id := strings.TrimSpace(part)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
	}
	return out
}

func child(body, name string) (string, bool) {
	found, unclosed := scan(body, name)
	if unclosed >= 0 || len(found) != 1 {
		return "", false
	}
	return strings.TrimSpace(found[0].body), true
}
