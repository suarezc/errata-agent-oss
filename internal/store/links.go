package store

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrAliasTaken is returned when a document is given an alias that another
// document already has, as its id or as an alias.
var ErrAliasTaken = errors.New("the alias belongs to another document")

var documentID = regexp.MustCompile(`^` + IDPattern("doc") + `$`)

func IsDocumentID(text string) bool { return documentID.MatchString(strings.TrimSpace(text)) }

// LinkName is the name a document is linked by: its file name without the
// directory and the extension.
func LinkName(d StandingDocument) string {
	if d.ID == OwnerID {
		return OwnerLink
	}
	_, name := documentPlace(d)
	return name
}

func slugNames(d StandingDocument) []string {
	name := LinkName(d)
	return []string{name, name + "-" + idTail(d.ID), name + "-" + strings.ToLower(d.ID)}
}

func linkKey(name string) string { return strings.ToLower(strings.TrimSpace(name)) }

// Links resolves a link to the document or preference file it names. It is
// read once and answers from memory.
type Links struct {
	s           *Store
	ids         map[string]bool
	names       map[string]string
	preferences map[string]bool
	// was names a preference file by each of its aliases, so a link to a
	// file that was folded into another reads the one it went into.
	was map[string]string
}

func (s *Store) Links() Links {
	l := Links{s: s, ids: map[string]bool{}, names: map[string]string{},
		preferences: map[string]bool{}, was: map[string]string{}}
	rows, err := s.q.Query("SELECT id, aliases FROM standing_documents" +
		" ORDER BY created_at ASC, id ASC")
	if err == nil {
		for rows.Next() {
			var id, aliases string
			if rows.Scan(&id, &aliases) != nil {
				continue
			}
			l.ids[id] = true
			for _, alias := range parseList(aliases) {
				if key := linkKey(alias); key != "" && l.names[key] == "" {
					l.names[key] = id
				}
			}
		}
		rows.Close()
	}
	if files, _, err := s.ReadPreferenceFiles(); err == nil {
		for _, file := range files {
			l.preferences[file.ID] = true
			for _, alias := range file.Aliases {
				if key := linkKey(alias); key != "" && l.was[key] == "" {
					l.was[key] = file.ID
				}
			}
		}
	}
	return l
}

// Resolve answers the id a link names: a document's id or any of its
// aliases, an old id, the owner's link, a preference file's id, or a preference
// file's alias. An id wins over a document's alias, and a document's alias wins
// over a preference file's alias. It answers "" for a link to nothing.
func (l Links) Resolve(link string) string {
	link = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(
		strings.TrimSpace(link), "[["), "]]"))
	if link == "" {
		return ""
	}
	if link == OwnerLink || link == OwnerID {
		return OwnerID
	}
	if l.ids[link] || l.preferences[link] {
		return link
	}
	if l.s != nil {
		if moved := l.s.ResolveID(link); moved != link && l.ids[moved] {
			return moved
		}
	}
	if id := l.names[linkKey(link)]; id != "" {
		return id
	}
	return l.was[linkKey(link)]
}

func (s *Store) ResolveLink(link string) string { return s.Links().Resolve(link) }

func (l Links) holder(name, self string) string {
	key := linkKey(name)
	if key == "" {
		return ""
	}
	if key == OwnerLink || key == OwnerID {
		if self == OwnerID {
			return ""
		}
		return OwnerID
	}
	for id := range l.ids {
		if linkKey(id) == key && id != self {
			return id
		}
	}
	if held := l.names[key]; held != "" && held != self {
		return held
	}
	return ""
}

// named puts the document's link name first in its aliases and keeps the
// names it was linked by. With refuse, an alias it did not have that another
// document already answers to is refused. was is the document as stored, or
// the zero document for a new one.
func (s *Store) named(d StandingDocument, was StandingDocument,
	refuse bool) (StandingDocument, error) {

	if d.ID == OwnerID {
		return d, nil
	}
	links := s.Links()
	had := map[string]bool{}
	for _, alias := range was.Aliases {
		had[linkKey(alias)] = true
	}
	for _, alias := range d.Aliases {
		if had[linkKey(alias)] || !refuse {
			continue
		}
		if holder := links.holder(alias, d.ID); holder != "" {
			return d, fmt.Errorf("%w: %q is already a name of %s", ErrAliasTaken, alias, holder)
		}
	}
	kept := []string{}
	for _, alias := range was.Aliases {
		if IsDocumentID(alias) || containsName(slugNames(was), alias) {
			kept = append(kept, alias)
		}
	}
	slug := ""
	for _, name := range slugNames(d) {
		if containsName(was.Aliases, name) || containsName(d.Aliases, name) {
			slug = name
			break
		}
	}
	if slug == "" {
		for _, name := range slugNames(d) {
			if links.holder(name, d.ID) == "" && !links.preferences[name] {
				slug = name
				break
			}
		}
	}
	aliases := []string{}
	if slug != "" {
		aliases = append(aliases, slug)
	}
	d.Aliases = dedupeNames(append(append(aliases, d.Aliases...), kept...))
	return d, nil
}

func HasLinkName(d StandingDocument) bool {
	for _, name := range slugNames(d) {
		if containsName(d.Aliases, name) {
			return true
		}
	}
	return d.ID == OwnerID
}

func containsName(list []string, name string) bool {
	for _, one := range list {
		if linkKey(one) == linkKey(name) {
			return true
		}
	}
	return false
}

func dedupeNames(names []string) []string {
	seen, out := map[string]bool{}, []string{}
	for _, name := range names {
		name = strings.TrimSpace(name)
		if name == "" || seen[linkKey(name)] {
			continue
		}
		seen[linkKey(name)] = true
		out = append(out, name)
	}
	return out
}

const (
	EventStandingNamed = "standing.named"

	LinkNamesMessage = "Link names"
)

// settleLinkNames gives every document that has none its link name as an alias.
func (s *Store) settleLinkNames() {
	documents, err := s.AllStandingDocuments()
	if err != nil {
		return
	}
	held, release := s.holdTree()
	defer release()
	named := 0
	for _, d := range documents {
		if HasLinkName(d) {
			continue
		}
		if err := held.Tx(func(tx *Store) error {
			next, err := tx.named(d, d, false)
			if err != nil || strings.Join(next.Aliases, "\x00") == strings.Join(d.Aliases, "\x00") {
				return err
			}
			if _, err := tx.throughFile(next, tx.writeAliases); err != nil {
				return err
			}
			return tx.Append(EventStandingNamed, EventIDs{StandingID: d.ID}, map[string]any{
				"id": d.ID, "aliases": next.Aliases,
			})
		}); err == nil {
			named++
		}
	}
	if named > 0 && held.treeOn() {
		held.commitNoting(LinkNamesMessage, held.takePending())
	}
}

func (s *Store) writeAliases(d StandingDocument) error {
	_, err := s.q.Exec("UPDATE standing_documents SET aliases = ? WHERE id = ?",
		jsonList(d.Aliases), d.ID)
	return err
}

// SearchAliases are the aliases that are words for the subject: every alias
// except its link names and the ids of documents merged into it.
func SearchAliases(d StandingDocument) []string {
	out := []string{}
	for _, alias := range d.Aliases {
		if IsDocumentID(alias) || containsName(slugNames(d), alias) {
			continue
		}
		out = append(out, alias)
	}
	return out
}
