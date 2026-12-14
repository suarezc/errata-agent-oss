package parse

import (
	"fmt"
)

func clip(text string, n int) string {
	runes := []rune(text)
	if len(runes) <= n || n <= 1 {
		return text
	}
	return string(runes[:n-1]) + "…"
}

func money(cents int64) string {
	sign := ""
	if cents < 0 {
		sign, cents = "-", -cents
	}
	return fmt.Sprintf("%s$%d.%02d", sign, cents/100, cents%100)
}
