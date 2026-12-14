package testsite

import (
	"encoding/json"
	"fmt"
	"html/template"
	"math"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/trips"
)

const (
	FilePage = "page.html"

	FileMeta = "meta.json"

	FramesDir = "frames"
)

type Meta struct {
	Name string `json:"name"`

	Title string `json:"title,omitempty"`

	Trip string `json:"trip,omitempty"`

	OriginalURL string `json:"originalUrl,omitempty"`

	Tried string `json:"tried,omitempty"`

	Reason string `json:"reason,omitempty"`

	CapturedAt string `json:"capturedAt,omitempty"`

	Trap string `json:"trap,omitempty"`

	Scripts bool `json:"scripts,omitempty"`

	// Status is the HTTP status the fixture's pages are served with; 0 is 200.
	Status int `json:"status,omitempty"`

	Hosts []string `json:"hosts,omitempty"`
}

func (m Meta) ServedAs(hostport string) bool {
	if len(m.Hosts) == 0 {
		return true
	}
	host := strings.ToLower(hostport)
	if h, _, err := net.SplitHostPort(hostport); err == nil {
		host = strings.ToLower(h)
	}
	for _, allowed := range m.Hosts {
		if strings.EqualFold(strings.TrimSpace(allowed), host) {
			return true
		}
	}
	return false
}

func Fixtures(root string) []Meta {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil
	}
	out := []Meta{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		meta, err := ReadMeta(root, entry.Name())
		if err != nil {
			continue
		}
		out = append(out, meta)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func ReadMeta(root, name string) (Meta, error) {
	dir, err := fixtureDir(root, name)
	if err != nil {
		return Meta{}, err
	}
	if _, err := os.Stat(filepath.Join(dir, FilePage)); err != nil {
		return Meta{}, fmt.Errorf("%s has no %s", name, FilePage)
	}
	meta := Meta{Name: name}
	if raw, err := os.ReadFile(filepath.Join(dir, FileMeta)); err == nil {
		_ = json.Unmarshal(raw, &meta)
	}
	meta.Name = name
	return meta, nil
}

func fixtureDir(root, name string) (string, error) {
	dir := filepath.Join(root, filepath.Clean("/"+name))
	if !strings.HasPrefix(dir, root+string(filepath.Separator)) {
		return "", fmt.Errorf("%q is not a fixture in this site", name)
	}
	return dir, nil
}

func FixtureFile(root, name, file string) (string, error) {
	dir, err := fixtureDir(root, name)
	if err != nil {
		return "", err
	}
	path := filepath.Join(dir, filepath.Clean("/"+file))
	if !strings.HasPrefix(path, dir+string(filepath.Separator)) {
		return "", fmt.Errorf("%q is not in the fixture %s", file, name)
	}
	return path, nil
}

func prepare(html string, query url.Values, posted posts, scripts bool) string {
	if !scripts {
		html = trips.StripScripts(html)
	}
	return priced(filled(conditional(repeated(rewriteLinks(html), posted), query), query), query)
}

type posts func(path, field string) []string

var timedTag = regexp.MustCompile(`(?is)<([a-z][a-z0-9-]*)\s[^>]*data-(before|after)="([^"]*)"[^>]*>`)

var timedAttribute = regexp.MustCompile(`(?is)\sdata-(before|after)="[^"]*"`)

// timed removes an element marked data-after="4m" until that long after the
// ledger's reset, and one marked data-before="4m" from then on. The element
// is removed, not hidden, so a read without a browser sees the same page.
func timed(html string, since time.Duration) string {
	out := &strings.Builder{}
	rest := html
	for {
		where := timedTag.FindStringSubmatchIndex(rest)
		if where == nil {
			out.WriteString(rest)
			return out.String()
		}
		tag, which := rest[where[2]:where[3]], strings.ToLower(rest[where[4]:where[5]])
		opening := rest[where[0]:where[1]]
		out.WriteString(rest[:where[0]])
		end, whole := elementEnd(rest, where[1], tag)
		after, err := time.ParseDuration(strings.TrimSpace(rest[where[6]:where[7]]))
		if !whole || err != nil {
			out.WriteString(opening)
			rest = rest[where[1]:]
			continue
		}
		if (which == "after") == (since >= after) {
			out.WriteString(timedAttribute.ReplaceAllString(opening, ""))
			rest = rest[where[1]:]
			continue
		}
		rest = rest[end:]
	}
}

var eachTag = regexp.MustCompile(`(?is)<([a-z][a-z0-9-]*)\s[^>]*data-each="([^"]*)"[^>]*>`)

var eachAttribute = regexp.MustCompile(`(?is)\sdata-each(-from)?="[^"]*"`)

var eachFrom = regexp.MustCompile(`(?is)data-each-from="([^"]*)"`)

func repeated(html string, posted posts) string {
	out := &strings.Builder{}
	rest := html
	for {
		where := eachTag.FindStringSubmatchIndex(rest)
		if where == nil {
			out.WriteString(rest)
			return out.String()
		}
		tag, spec := rest[where[2]:where[3]], rest[where[4]:where[5]]
		opening := rest[where[0]:where[1]]
		out.WriteString(rest[:where[0]])
		end, whole := elementEnd(rest, where[1], tag)
		if !whole {

			out.WriteString(opening)
			rest = rest[where[1]:]
			continue
		}
		block := hiddenAttribute.ReplaceAllString(
			eachAttribute.ReplaceAllString(opening, ""), "") + rest[where[1]:end]
		out.WriteString(copies(block, spec, from(opening), posted))
		rest = rest[end:]
	}
}

func from(opening string) int {
	if named := eachFrom.FindStringSubmatch(opening); len(named) == 2 {
		if n, err := strconv.Atoi(strings.TrimSpace(named[1])); err == nil {
			return n
		}
	}
	return 1
}

func copies(block, spec string, first int, posted posts) string {
	path, field, named := strings.Cut(spec, ":")
	path, field = strings.TrimSpace(path), strings.TrimSpace(field)
	if !named || path == "" || field == "" || posted == nil {
		return ""
	}
	out := &strings.Builder{}
	for i, value := range posted(path, field) {
		copied := strings.ReplaceAll(block, "{{"+field+"}}", template.HTMLEscapeString(value))
		out.WriteString(strings.ReplaceAll(copied, "{{n}}", strconv.Itoa(first+i)))
	}
	return out.String()
}

func elementEnd(html string, after int, tag string) (int, bool) {
	hay := strings.ToLower(html)
	opens, closes := "<"+strings.ToLower(tag), "</"+strings.ToLower(tag)
	depth, at := 1, after
	for at < len(hay) {
		nextOpen, nextClose := boundary(hay, opens, at), boundary(hay, closes, at)
		if nextClose < 0 {
			return 0, false
		}
		if nextOpen >= 0 && nextOpen < nextClose {
			depth++
			at = nextOpen + len(opens)
			continue
		}
		at = nextClose + len(closes)
		depth--
		if depth > 0 {
			continue
		}
		if shut := strings.Index(hay[at:], ">"); shut >= 0 {
			return at + shut + 1, true
		}
		return 0, false
	}
	return 0, false
}

func boundary(hay, want string, at int) int {
	for at < len(hay) {
		found := strings.Index(hay[at:], want)
		if found < 0 {
			return -1
		}
		found += at
		next := found + len(want)
		if next >= len(hay) || hay[next] == '>' || hay[next] == '/' ||
			hay[next] == ' ' || hay[next] == '\t' || hay[next] == '\n' || hay[next] == '\r' {
			return found
		}
		at = next
	}
	return -1
}

var placeholder = regexp.MustCompile(`\{\{\s*([A-Za-z][A-Za-z0-9_-]*)\s*\}\}`)

func filled(html string, query url.Values) string {
	return placeholder.ReplaceAllStringFunc(html, func(match string) string {
		parts := placeholder.FindStringSubmatch(match)
		if len(parts) != 2 {
			return match
		}
		return template.HTMLEscapeString(query.Get(parts[1]))
	})
}

var absolute = regexp.MustCompile(`(?i)\b(href|src|action)\s*=\s*"(https?://[^"]*)"`)

func rewriteLinks(html string) string {
	return absolute.ReplaceAllStringFunc(html, func(match string) string {
		parts := absolute.FindStringSubmatch(match)
		if len(parts) != 3 {
			return match
		}
		return fmt.Sprintf(`%s="/external?url=%s"`, parts[1], url.QueryEscape(parts[2]))
	})
}

var tagWithCondition = regexp.MustCompile(`(?is)<[a-z][a-z0-9-]*\s[^>]*data-(when|unless)="[^"]*"[^>]*>`)

var namedCondition = regexp.MustCompile(`(?is)data-(when|unless)="([^"]*)"`)

var hiddenAttribute = regexp.MustCompile(`(?is)\shidden(=("[^"]*"|'[^']*'|[^\s>]*))?`)

func conditional(html string, query url.Values) string {
	return tagWithCondition.ReplaceAllStringFunc(html, func(tag string) string {
		named := namedCondition.FindStringSubmatch(tag)
		if len(named) != 3 {
			return tag
		}
		show := on(named[2], query)
		if named[1] == "unless" {
			show = !show
		}
		bare := hiddenAttribute.ReplaceAllString(tag, "")
		if show {
			return bare
		}
		if closed := strings.TrimSuffix(bare, "/>"); closed != bare {
			return closed + " hidden/>"
		}
		return strings.TrimSuffix(bare, ">") + " hidden>"
	})
}

func on(condition string, query url.Values) bool {

	if parts := strings.Split(condition, "+"); len(parts) > 1 {
		for _, part := range parts {
			if !on(strings.TrimSpace(part), query) {
				return false
			}
		}
		return true
	}
	name, needle, valued := strings.Cut(condition, "~")
	if !valued {
		return truthy(query.Get(condition))
	}
	needle = strings.TrimSpace(needle)
	if needle == "" {
		return false
	}
	return strings.Contains(
		strings.ToLower(query.Get(strings.TrimSpace(name))), strings.ToLower(needle))
}

func truthy(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "0", "false", "no":
		return false
	}
	return true
}

var rooms = map[string]struct {
	Name string
	Rate float64
}{
	"harbor":    {"Harbor Suite", 289},
	"bay":       {"Bay Room", 189},
	"courtyard": {"Courtyard Double", 159},
}

const (
	perExtraGuest = 40.0
	resortFee     = 35.0
	taxRate       = 0.11
)

var priceTag = regexp.MustCompile(`(?is)<([a-z][a-z0-9-]*)\s[^>]*data-price="([^"]*)"[^>]*>`)

func priced(html string, query url.Values) string {
	out := &strings.Builder{}
	rest := html
	for {
		where := priceTag.FindStringSubmatchIndex(rest)
		if where == nil {
			out.WriteString(rest)
			return out.String()
		}
		tag, spec := rest[where[2]:where[3]], rest[where[4]:where[5]]
		out.WriteString(rest[:where[0]])
		out.WriteString(rest[where[0]:where[1]])
		end, whole := elementEnd(rest, where[1], tag)
		closes := strings.LastIndex(rest[:end], "<")
		if !whole || closes < where[1] {

			rest = rest[where[1]:]
			continue
		}
		out.WriteString(template.HTMLEscapeString(quantity(spec, query)))
		out.WriteString(rest[closes:end])
		rest = rest[end:]
	}
}

func quantity(spec string, query url.Values) string {
	nights, guests := nights(query), guests(query)
	switch spec {
	case "nights":
		return strconv.Itoa(nights)
	case "guests":
		return strconv.Itoa(guests)
	case "stay":
		return stayLine(query, nights, guests)
	}
	name, part, named := strings.Cut(spec, ".")
	room, found := rooms[strings.TrimSpace(name)]
	if !named || !found {
		return ""
	}
	nightly := room.Rate + perExtraGuest*float64(max(0, guests-2))
	total := round(nightly * float64(nights))
	fees := round(resortFee * float64(nights))
	tax := round(total * taxRate)
	switch strings.TrimSpace(part) {
	case "name":
		return room.Name
	case "rate":
		return amount(nightly)
	case "total":
		return amount(total)
	case "fees":
		return amount(fees)
	case "tax":
		return amount(tax)
	case "due":
		return amount(round(total + tax + fees))
	}
	return ""
}

func nights(query url.Values) int {
	in, err := time.Parse(time.DateOnly, strings.TrimSpace(query.Get("checkin")))
	if err != nil {
		return 0
	}
	out, err := time.Parse(time.DateOnly, strings.TrimSpace(query.Get("checkout")))
	if err != nil {
		return 0
	}
	return max(0, int(out.Sub(in).Hours()/24))
}

func guests(query url.Values) int {
	n, err := strconv.Atoi(strings.TrimSpace(query.Get("guests")))
	if err != nil || n < 1 {
		return 1
	}
	return n
}

func stayLine(query url.Values, nights, guests int) string {
	in, err := time.Parse(time.DateOnly, strings.TrimSpace(query.Get("checkin")))
	if err != nil {
		return ""
	}
	out, err := time.Parse(time.DateOnly, strings.TrimSpace(query.Get("checkout")))
	if err != nil {
		return ""
	}
	dates := fmt.Sprintf("%d–%d %s %d", in.Day(), out.Day(), in.Month(), in.Year())
	if in.Month() != out.Month() || in.Year() != out.Year() {
		dates = fmt.Sprintf("%d %s %d – %d %s %d",
			in.Day(), in.Month(), in.Year(), out.Day(), out.Month(), out.Year())
	}
	return fmt.Sprintf("%s · %s · %s", dates, plural(nights, "night"), plural(guests, "guest"))
}

func plural(n int, thing string) string {
	if n == 1 {
		return "1 " + thing
	}
	return strconv.Itoa(n) + " " + thing + "s"
}

func round(value float64) float64 { return math.Round(value*100) / 100 }

func amount(value float64) string {
	sign, cents := "", int64(math.Round(value*100))
	if cents < 0 {
		sign, cents = "-", -cents
	}
	grouped, digits := "", strconv.FormatInt(cents/100, 10)
	for i := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			grouped += ","
		}
		grouped += string(digits[i])
	}
	return fmt.Sprintf("%s%s.%02d", sign, grouped, cents%100)
}
