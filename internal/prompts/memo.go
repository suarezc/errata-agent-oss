package prompts

import (
	"fmt"
	"strings"

	"errata-agent/internal/model"
	promptfiles "errata-agent/prompts"
)

func MemoSystem() string { return strings.TrimRight(promptfiles.Memo, "\n") }

type Memo struct {
	Stretch []model.Item

	Tokens int
}

func MemoUser(memo Memo) string {
	var b strings.Builder

	fmt.Fprintf(&b, "<composing>\n%s\n</composing>\n",
		"This stretch of the owner's conversation is being taken out of it. Write "+
			"the memo that goes in its place.")

	stretch := strings.TrimSpace(Transcript(memo.Stretch))
	if stretch == "" {
		stretch = "The stretch is empty."
	}
	fmt.Fprintf(&b, "\n<stretch note=%q>\n%s\n</stretch>\n",
		"the stretch being taken out, oldest first, as it happened", stretch)

	if memo.Tokens > 0 {
		fmt.Fprintf(&b, "\nThe memo may be at most %d tokens long.\n", memo.Tokens)
	}
	b.WriteString("\nWrite it in `memo`.\n")
	return b.String()
}
