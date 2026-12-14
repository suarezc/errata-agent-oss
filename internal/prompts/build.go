package prompts

import (
	"fmt"
	"strings"
	"sync/atomic"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
	promptfiles "errata-agent/prompts"
)

func AgentSystem() string { return strings.TrimRight(promptfiles.Agent, "\n") }

const BrowserSection = "## What a browser is"

type Known struct {
	Owner store.Owner

	Standing []store.StandingDocument

	Moment string

	OnePager string

	Accounts []store.Account

	Notes []store.Note

	// Memory is the memory files that best match the step, best first, read
	// whole when the step started.
	Memory []MemoryFile

	// MemoryLeft is how many more files matched and were left out at the cap.
	MemoryLeft int

	Meter Meter

	Metered bool
}

type MemoryFile struct {
	ID      string
	Title   string
	Updated string
	Text    string
}

func stamp(at *string) (time.Time, bool) {
	if at == nil {
		return time.Time{}, false
	}
	parsed, err := time.Parse(time.RFC3339, strings.TrimSpace(*at))
	if err != nil {
		return time.Time{}, false
	}
	return parsed, true
}

func span(from, to time.Time) time.Duration {
	d := to.Sub(from).Round(time.Second)
	if d < 0 {
		return 0
	}
	return d
}

func Transcript(items []model.Item) string {
	var b strings.Builder
	for _, item := range items {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		switch {
		case item.Call != nil:
			arguments := string(item.Call.Arguments)
			if item.Recorded != "" {
				arguments = item.Recorded
			}
			fmt.Fprintf(&b, "<call id=%q name=%q>%s</call>\n",
				item.Call.ID, item.Call.Name, arguments)
		case item.CallOutput != nil:
			output := item.CallOutput.Output
			if item.Recorded != "" {
				output = item.Recorded
			}
			fmt.Fprintf(&b, "<call_output id=%q>\n%s\n</call_output>\n",
				item.CallOutput.CallID, output)
		case len(item.Opaque) > 0:
			fmt.Fprintf(&b, "<reasoning bytes=%q/>\n", fmt.Sprint(len(item.Opaque)))
		default:
			role := item.Role
			if role == "" {
				role = model.RoleUser
			}
			if item.ImageBase64 != "" {
				fmt.Fprintf(&b, "<%s image=%q>\n%s\n</%s>\n",
					role, item.Screenshot, item.Text, role)
				continue
			}
			fmt.Fprintf(&b, "<%s>\n%s\n</%s>\n", role, item.Text, role)
		}
	}
	return b.String()
}

const NotesBlock = "notes"

const NotesChars = 1500

func NotesMarker(had, shown int) string {
	if had <= shown {
		return ""
	}
	return fmt.Sprintf("(%d notes about these sites exist and %d are shown here. "+
		"The rest are in the record.)", had, shown)
}

func WriteNotes(b *strings.Builder, notes []store.Note) []store.Note {
	if len(notes) == 0 {
		return nil
	}
	lines, chars := make([]string, 0, len(notes)), 0
	shown := make([]store.Note, 0, len(notes))
	perHost := map[string]int{}
	for _, note := range notes {
		if perHost[note.Host] >= store.NotesPerHost {
			continue
		}
		line := fmt.Sprintf("- %s · %s · %s — %s (%s)", note.Host, note.TaskType,
			note.Outcome, oneLine(note.Body), noteDay(note.At))
		if chars+len([]rune(line)) > NotesChars && len(lines) > 0 {
			break
		}
		perHost[note.Host]++
		chars += len([]rune(line))
		lines = append(lines, line)
		shown = append(shown, note)
	}
	if len(lines) == 0 {
		return nil
	}
	if marker := NotesMarker(len(notes), len(lines)); marker != "" {
		lines = append(lines, marker)
	}
	fmt.Fprintf(b, "\n<%s>\n%s\n</%s>\n", NotesBlock,
		strings.Join(lines, "\n"), NotesBlock)
	return shown
}

func noteDay(at string) string {
	if len(at) >= 10 {
		return at[:10]
	}
	return at
}

const (
	HeadBlock = OnePagerBlock

	HeadOwner    = "The owner"
	HeadSubjects = "How the owner wants things done"
	HeadKnown    = "What this agent knows"
)

type Page struct {
	Owner store.Owner

	Preferences []store.PreferenceFile

	OnePager string
}

type HeadMeasure struct {
	Chars int  `json:"chars"`
	Card  int  `json:"card"`
	Page  int  `json:"page"`
	Over  bool `json:"over"`
}

var lastHead atomic.Pointer[HeadMeasure]

func LastHead() (HeadMeasure, bool) {
	if measure := lastHead.Load(); measure != nil {
		return *measure, true
	}
	return HeadMeasure{}, false
}

func cardParts(page Page) []string {
	parts := []string{}
	if owner := ownerPart(page.Owner); owner != "" {
		parts = append(parts, owner)
	}
	if subjects := subjectsPart(page.Preferences); subjects != "" {
		parts = append(parts, subjects)
	}
	return parts
}

func WriteHead(b *strings.Builder, page Page) HeadMeasure {
	parts := cardParts(page)
	onePager := strings.TrimSpace(page.OnePager)
	measure := HeadMeasure{
		Card: len([]rune(strings.Join(parts, "\n"))),
		Page: len([]rune(onePager)),
	}
	measure.Over = OnePagerWords(onePager) > OnePagerCap
	if known := knownPart(onePager); known != "" {
		parts = append(parts, known)
	}
	if len(parts) == 0 {
		return measure
	}
	fmt.Fprintf(b, "\n<%s>\n%s</%s>\n", HeadBlock, strings.Join(parts, "\n"), HeadBlock)
	measure.Chars = len([]rune(strings.Join(parts, "\n")))
	lastHead.Store(&measure)
	return measure
}

func headSection(name, body string) string {
	return "## " + name + "\n\n" + HeadPassage(name) + "\n\n" + body
}

func ownerPart(owner store.Owner) string {
	if !owner.Set() {
		return ""
	}
	var b strings.Builder
	for _, field := range store.OwnerFields {
		value := strings.TrimSpace(*field.Value(&owner))
		switch {
		case value == "":
			continue
		case field.Name == "address", field.Name == "notes":
			fmt.Fprintf(&b, "<%s>\n%s\n</%s>\n", field.Name, value, field.Name)
		default:
			fmt.Fprintf(&b, "%s: %s\n", field.Label, value)
		}
	}
	if b.Len() == 0 {
		return ""
	}
	return headSection(HeadOwner, b.String())
}

func subjectsPart(files []store.PreferenceFile) string {
	index := SubjectIndex(files)
	if index == "" {
		return ""
	}
	return headSection(HeadSubjects, index)
}

func SubjectIndex(files []store.PreferenceFile) string {
	var b strings.Builder
	for _, file := range files {
		id := strings.TrimSpace(file.ID)
		if id == "" {
			continue
		}
		words := []string{}
		for _, alias := range file.Aliases {
			if alias = oneLine(alias); alias != "" {
				words = append(words, alias)
			}
		}
		if len(words) == 0 {
			fmt.Fprintf(&b, "- %s\n", id)
			continue
		}
		fmt.Fprintf(&b, "- %s: %s\n", id, strings.Join(words, ", "))
	}
	return b.String()
}

func knownPart(onePager string) string {
	if onePager == "" {
		return ""
	}
	return headSection(HeadKnown, "") + onePager + "\n"
}

func money(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s$%d.%02d", sign, cents/100, cents%100)
}

var Now = time.Now

func NowBlock(b *strings.Builder, timezone string) { NowAt(b, timezone, Now()) }

func NowAt(b *strings.Builder, timezone string, at time.Time) {
	fmt.Fprintf(b, "\n<now>%s</now>\n", InZone(at, timezone).Format(MomentFormat))
}
