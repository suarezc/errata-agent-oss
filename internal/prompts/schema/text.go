package schema

import "strings"

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }
