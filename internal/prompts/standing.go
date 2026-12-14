package prompts

import (
	"fmt"
	"strings"

	"errata-agent/internal/store"
	promptfiles "errata-agent/prompts"
)

func WriterDeskSystem() string { return promptfiles.WriterDesk }

func ShadowDeskSystem() string { return promptfiles.ShadowDesk }

const BriefExcerpt = 200

func StandingEntry(b *strings.Builder, d store.StandingDocument) {
	StandingEntryLinked(b, d, nil)
}

func StandingEntryLinked(b *strings.Builder, d store.StandingDocument, from []string) {
	standingEntry(b, d, linkedFrom(from))
}

func standingEntry(b *strings.Builder, d store.StandingDocument, extra string) {
	fmt.Fprintf(b, "<document id=%q title=%q%s updated=%q%s>\n", d.ID, oneLine(d.Title),
		subjectAttributes(d), d.UpdatedAt, extra)
	if brief := strings.TrimSpace(d.Brief); brief != "" {
		fmt.Fprintf(b, "%s\n", clip(brief, BriefExcerpt))
	}
	b.WriteString("</document>\n")
}

func subjectAttributes(d store.StandingDocument) string {
	if !store.SubjectKind(d.Kind) {
		return ""
	}
	out := fmt.Sprintf(" kind=%q", d.Kind)
	if typ := strings.TrimSpace(d.Type); typ != "" {
		out += fmt.Sprintf(" type=%q", oneLine(typ))
	}
	status := d.Status
	if !store.ValidStatus(status) {
		status = store.StatusActive
	}
	return out + fmt.Sprintf(" status=%q", status)
}

func linkedFrom(from []string) string {
	if len(from) == 0 {
		return ""
	}
	return fmt.Sprintf(" linked-from=%q", strings.Join(from, ", "))
}

func writeStandingWhole(b *strings.Builder, d store.StandingDocument, why string,
	extra string) {

	attribute := ""
	if why != "" {
		attribute = fmt.Sprintf(" note=%q", why)
	}
	fmt.Fprintf(b, "<document id=%q title=%q%s updated=%q version=%q%s%s>\n",
		d.ID, oneLine(d.Title), subjectAttributes(d), d.UpdatedAt, fmt.Sprint(d.Version),
		attribute, extra)
	if brief := strings.TrimSpace(d.Brief); brief != "" {
		fmt.Fprintf(b, "<brief>\n%s\n</brief>\n", brief)
	}
	if notes := strings.TrimSpace(d.Notes); notes != "" {
		fmt.Fprintf(b, "<notes>\n%s\n</notes>\n", notes)
	} else {
		b.WriteString("<notes>\nNothing has been written about this yet.\n</notes>\n")
	}
	b.WriteString("</document>\n")
}

func StandingText(d store.StandingDocument) string {
	var b strings.Builder
	writeStandingWhole(&b, d, "", "")
	return strings.TrimRight(b.String(), "\n")
}

func clip(text string, n int) string {
	if len(text) <= n {
		return text
	}
	if n <= 1 {
		return text[:n]
	}
	return text[:n-1] + "…"
}
