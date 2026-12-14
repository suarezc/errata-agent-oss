package runner

import (
	"strings"

	"errata-agent/internal/store"
)

const EventSiteNotesHanded = "site.notes_handed"

func NotesFor(s *store.Store, task store.Task, step store.Step,
	inputs []store.Artifact) []store.Note {

	if s == nil {
		return nil
	}
	said := []string{task.Goal, step.Title, step.Brief}
	for _, a := range inputs {
		said = append(said, a.Title)
	}
	out := []store.Note{}
	seen := map[string]bool{}
	for _, host := range hostsNamed(said...) {
		if seen[host] {
			continue
		}
		seen[host] = true
		notes, err := s.NotesFor(host, 0)
		if err != nil {
			continue
		}
		out = append(out, notes...)
	}
	return out
}

func hostsNamed(said ...string) []string {
	out := []string{}
	for _, text := range said {
		for _, word := range strings.FieldsFunc(text, func(r rune) bool {
			return r == ' ' || r == '\n' || r == '\t' || r == '"' || r == '<' ||
				r == '>' || r == '(' || r == ')' || r == ',' || r == ';'
		}) {
			host := store.NoteHost(strings.Trim(word, ".!?:'"))
			if looksLikeHost(host) {
				out = append(out, host)
			}
		}
	}
	return out
}

func looksLikeHost(host string) bool {
	at := strings.LastIndex(host, ".")
	if at <= 0 || at == len(host)-1 {
		return false
	}
	if labels := strings.Split(host, "."); len(labels) == 4 && allDigits(labels) {
		return true
	}
	last := host[at+1:]
	if len(last) < 2 {
		return false
	}
	for _, r := range last {
		if r < 'a' || r > 'z' {
			return false
		}
	}
	return true
}

func allDigits(labels []string) bool {
	for _, label := range labels {
		if label == "" {
			return false
		}
		for _, r := range label {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

func (r *Runner) handNotes(ids store.EventIDs, notes []store.Note) {
	if len(notes) == 0 || r.Store == nil {
		return
	}
	hosts, seen := []string{}, map[string]bool{}
	for _, note := range notes {
		if !seen[note.Host] {
			seen[note.Host] = true
			hosts = append(hosts, note.Host)
		}
	}
	_ = r.Store.Append(EventSiteNotesHanded, ids, map[string]any{
		"hosts": hosts, "count": len(notes),
	})
}
