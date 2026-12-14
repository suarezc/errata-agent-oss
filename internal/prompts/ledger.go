package prompts

import (
	"fmt"
	"strings"

	"errata-agent/internal/store"
)

func LedgerEntry(b *strings.Builder, entry store.Entry, zone string) {
	fmt.Fprintf(b, "<entry id=%q status=%q opened=%q", entry.ID, entry.Status,
		Stamp(entry.CreatedAt, zone))
	fmt.Fprintf(b, " holder=%q", entry.Holder())
	// A row written before holder existed keeps its prose about who carried it.
	if carrier := entry.Carrier; carrier != "" && carrier != store.HolderYou &&
		carrier != store.HolderOwner {
		fmt.Fprintf(b, " carrier=%q", carrier)
	}
	if len(entry.BlockedBy) > 0 {
		fmt.Fprintf(b, " blocked_by=%q", strings.Join(entry.BlockedBy, " "))
	}
	if entry.Anchor != "" {
		fmt.Fprintf(b, " anchor=%q", entry.Anchor)
	}
	if entry.ClosedAt != "" {
		fmt.Fprintf(b, " closed=%q", Stamp(entry.ClosedAt, zone))
	}
	b.WriteString(">\n")
	fmt.Fprintf(b, "<outcome>%s</outcome>\n", oneLine(entry.Title))

	if text := strings.TrimSpace(entry.Description); text != "" {
		fmt.Fprintf(b, "%s\n", text)
	}
	if how := oneLine(entry.ClosedHow); how != "" {
		fmt.Fprintf(b, "<how>%s</how>\n", how)
	}
	b.WriteString("</entry>\n")
}
