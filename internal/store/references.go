package store

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

// Reference is one page of supplied reference text: its address, title and body.
type Reference struct {
	URL         string `json:"url"`
	Title       string `json:"title"`
	Description string `json:"description,omitempty"`
	Fetched     string `json:"fetched,omitempty"`
	Body        string `json:"body"`
}

const (
	referenceSectionChars = 1000
	referenceRetired      = "retired"
)

// LoadReferences writes pages as the current references and retires every
// earlier one, in one transaction. Retired pages stay in the record and leave
// the index.
func (s *Store) LoadReferences(pages []Reference) error {
	if len(pages) == 0 {
		return errors.New("a load needs at least one page")
	}
	for _, page := range pages {
		if strings.TrimSpace(page.URL) == "" || strings.TrimSpace(page.Body) == "" {
			return errors.New("every page needs a url and a body")
		}
	}
	return s.Tx(func(tx *Store) error {
		earlier, err := tx.References()
		if err != nil {
			return err
		}
		for _, page := range pages {
			if err := tx.AddReference(page); err != nil {
				return err
			}
		}
		for _, old := range earlier {
			if err := tx.SetArtifactMeta(old.ID, map[string]any{referenceRetired: now()}); err != nil {
				return err
			}
		}
		return nil
	})
}

// AddReference writes one page beside the current references.
func (s *Store) AddReference(page Reference) error {
	if strings.TrimSpace(page.URL) == "" || strings.TrimSpace(page.Body) == "" {
		return errors.New("every page needs a url and a body")
	}
	title := strings.TrimSpace(page.Title)
	if title == "" {
		title = page.URL
	}
	meta := map[string]any{"url": strings.TrimSpace(page.URL)}
	if d := strings.TrimSpace(page.Description); d != "" {
		meta["description"] = d
	}
	if f := strings.TrimSpace(page.Fetched); f != "" {
		meta["fetched"] = f
	}
	_, err := s.AddArtifact(ArtifactInput{Kind: KindReference, Title: title, Body: page.Body, Meta: meta})
	return err
}

// RetireReference takes the current reference at the address out of the index.
func (s *Store) RetireReference(url string) (bool, error) {
	page, found, err := s.ReferenceAt(url)
	if err != nil || !found {
		return false, err
	}
	return true, s.SetArtifactMeta(page.ID, map[string]any{referenceRetired: now()})
}

// References returns the current references, oldest first.
func (s *Store) References() ([]Artifact, error) {
	return collectArtifacts(s.q.Query("SELECT "+artifactColumns+` FROM artifacts
		WHERE kind = ? AND json_extract(meta, '$.retired') IS NULL ORDER BY id ASC`,
		string(KindReference)))
}

// ReferenceAt returns the current reference with the address, ignoring a
// trailing slash.
func (s *Store) ReferenceAt(url string) (Artifact, bool, error) {
	pages, err := s.References()
	if err != nil {
		return Artifact{}, false, err
	}
	want := strings.TrimSuffix(strings.TrimSpace(url), "/")
	for _, page := range pages {
		if strings.TrimSuffix(PageURL(page.Meta), "/") == want {
			return page, true, nil
		}
	}
	return Artifact{}, false, nil
}

// referencePassages makes each section of a current page its own hit, so a
// search can answer two sections of one page.
func referencePassages(a Artifact) []indexed {
	if _, retired := a.Meta[referenceRetired]; retired {
		return nil
	}
	var out []indexed
	for n, section := range SectionsOf(a.Body) {
		out = append(out, indexed{
			Hit: fmt.Sprintf("%s#%d", a.ID, n+1), ID: a.ID, Kind: RecordReference,
			Title: a.Title, Heading: PageURL(a.Meta), At: a.CreatedAt,
			Passages: []string{section},
		})
	}
	return out
}

type section struct {
	level int
	path  []string
	text  []string
}

// SectionsOf splits a page's text into passages of at most about
// referenceSectionChars: a new one at each first- or second-level heading, with
// deeper headings kept inside. Each passage opens with the headings it sits
// under, so a short line such as opening hours keeps the name it belongs to.
func SectionsOf(body string) []string {
	var sections []section
	path := []string{}
	current := section{}
	flush := func() {
		if len(current.text) > 0 || current.level > 0 {
			sections = append(sections, current)
		}
	}
	for _, block := range paragraphsOf(body) {
		level, heading := headingOf(block)
		if level == 0 {
			current.text = append(current.text, block)
			continue
		}
		flush()
		for len(path) >= level {
			path = path[:len(path)-1]
		}
		for len(path) < level-1 {
			path = append(path, "")
		}
		path = append(path, heading)
		current = section{level: level, path: append([]string(nil), path...)}
	}
	flush()

	var out []string
	var open []string
	openPath, size, started := "", 0, false
	emit := func() {
		if len(open) > 0 {
			out = append(out, strings.TrimSpace(openPath+"\n\n"+strings.Join(open, "\n\n")))
		}
		open, size, started = nil, 0, false
	}
	for _, sec := range sections {
		lines := sec.text
		if sec.level > 0 && sec.level <= 2 {
			emit()
		}
		if started && sec.level > 0 {
			lines = append([]string{strings.Repeat("#", sec.level) + " " + lastHeading(sec.path)}, lines...)
		}
		length := 0
		for _, line := range lines {
			length += len(line) + 2
		}
		if started && size+length > referenceSectionChars {
			emit()
			lines = sec.text
		}
		if !started {
			openPath, started = joinPath(sec.path), true
		}
		for _, line := range lines {
			for _, piece := range splitLong(line, referenceSectionChars) {
				if len(open) > 0 && size+len(piece) > referenceSectionChars {
					emit()
					openPath, started = joinPath(sec.path), true
				}
				open = append(open, piece)
				size += len(piece) + 2
			}
		}
	}
	emit()
	return out
}

func headingOf(block string) (int, string) {
	if strings.Contains(block, "\n") {
		return 0, ""
	}
	level := 0
	for level < len(block) && block[level] == '#' {
		level++
	}
	if level == 0 || level > 6 || level >= len(block) || block[level] != ' ' {
		return 0, ""
	}
	return level, strings.TrimSpace(block[level:])
}

func joinPath(path []string) string {
	kept := []string{}
	for _, p := range path {
		if p != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, " › ")
}

func lastHeading(path []string) string {
	if len(path) == 0 {
		return ""
	}
	return path[len(path)-1]
}

// splitLong splits text longer than n at the last space before n.
func splitLong(text string, n int) []string {
	var out []string
	for len(text) > n {
		at := strings.LastIndex(text[:n], " ")
		if at <= 0 {
			at = n
			for at > 0 && !utf8.RuneStart(text[at]) {
				at--
			}
		}
		out = append(out, strings.TrimSpace(text[:at]))
		text = strings.TrimSpace(text[at:])
	}
	if text != "" {
		out = append(out, text)
	}
	return out
}
