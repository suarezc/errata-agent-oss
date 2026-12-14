package prompts

import (
	"strings"
)

const OnePagerBlock = "one-pager"

// The one-pager is measured in words, a unit the writer can estimate.
const (
	OnePagerTarget = 1200
	OnePagerCap    = 1400
)

func OnePagerWords(onePager string) int {
	return len(strings.Fields(onePager))
}
