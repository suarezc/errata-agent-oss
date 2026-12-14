package vault

import (
	"fmt"
	"strconv"
	"strings"
)

const (
	ExpiryField = "expiry"

	ExpiryMonthField = "exp_month"

	ExpiryYearField = "exp_year"
)

const (
	FirstExpiryYear = 2000

	LastExpiryYear = 2099
)

type Expiry struct {
	Month int
	Year  int
}

func (e Expiry) Valid() bool {
	return e.Month >= 1 && e.Month <= 12 &&
		e.Year >= FirstExpiryYear && e.Year <= LastExpiryYear
}

func (e Expiry) MM() string { return fmt.Sprintf("%02d", e.Month) }

func (e Expiry) M() string { return strconv.Itoa(e.Month) }

func (e Expiry) YYYY() string { return strconv.Itoa(e.Year) }

func (e Expiry) YY() string { return fmt.Sprintf("%02d", e.Year%100) }

func (e Expiry) String() string { return e.MM() + "/" + e.YY() }

var monthNames = []string{
	"january", "february", "march", "april", "may", "june",
	"july", "august", "september", "october", "november", "december",
}

func MonthOf(text string) (int, bool) {
	trimmed := strings.ToLower(strings.TrimSpace(text))
	if trimmed == "" {
		return 0, false
	}
	if digits, all := wholeDigits(trimmed); all {
		if digits >= 1 && digits <= 12 {
			return digits, true
		}
		return 0, false
	}
	if lead, found := leadingDigits(trimmed); found && lead >= 1 && lead <= 12 {
		return lead, true
	}
	return monthNamed(trimmed)
}

func monthNamed(text string) (int, bool) {
	word := firstLetters(text)
	if len(word) < 3 {
		return 0, false
	}
	for at, name := range monthNames {
		if strings.HasPrefix(name, word) {
			return at + 1, true
		}
	}
	return 0, false
}

func YearOf(text string) (int, bool) {
	trimmed := strings.TrimSpace(text)
	if digits, all := wholeDigits(trimmed); all {
		return expandYear(digits, len(trimmed))
	}
	if run := longestDigitRun(trimmed); len(run) == 4 {
		digits, err := strconv.Atoi(run)
		if err != nil {
			return 0, false
		}
		return expandYear(digits, 4)
	}
	return 0, false
}

func expandYear(digits, width int) (int, bool) {
	switch {
	case width >= 1 && width <= 2:
		year := FirstExpiryYear + digits
		if year >= FirstExpiryYear && year <= LastExpiryYear {
			return year, true
		}
	case width == 4:
		if digits >= FirstExpiryYear && digits <= LastExpiryYear {
			return digits, true
		}
	}
	return 0, false
}

func wholeDigits(text string) (int, bool) {
	if text == "" {
		return 0, false
	}
	for _, r := range text {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0, false
	}
	return value, true
}

func leadingDigits(text string) (int, bool) {
	end := 0
	for end < len(text) && text[end] >= '0' && text[end] <= '9' {
		end++
	}
	if end == 0 {
		return 0, false
	}
	value, err := strconv.Atoi(text[:end])
	if err != nil {
		return 0, false
	}
	return value, true
}

func longestDigitRun(text string) string {
	best, run := "", ""
	for _, r := range text {
		if r >= '0' && r <= '9' {
			run += string(r)
			if len(run) > len(best) {
				best = run
			}
			continue
		}
		run = ""
	}
	return best
}

func firstLetters(text string) string {
	var b strings.Builder
	for _, r := range text {
		if r >= 'a' && r <= 'z' {
			b.WriteRune(r)
			continue
		}
		if b.Len() > 0 {
			break
		}
	}
	return b.String()
}

const expirySeparators = "/-. ,\\|"

func expiryParts(text string) []string {
	out := []string{}
	for _, part := range strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune(expirySeparators, r)
	}) {
		if part = strings.TrimSpace(part); part != "" {
			out = append(out, part)
		}
	}
	return out
}

func ParseExpiry(text string) (Expiry, error) {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return Expiry{}, fmt.Errorf("an expiry needs a month and a year")
	}
	parts := expiryParts(raw)
	var out Expiry
	var err error
	switch len(parts) {
	case 1:
		out, err = expiryOfOne(parts[0], raw)
	case 2:
		out, err = expiryOfTwo(parts[0], parts[1], raw)
	default:
		return Expiry{}, unreadableExpiry(raw)
	}
	if err != nil {
		return Expiry{}, err
	}
	if !out.Valid() {
		return Expiry{}, unreadableExpiry(raw)
	}
	return out, nil
}

func unreadableExpiry(raw string) error {
	return fmt.Errorf("%q is not a month and a year: write it as 09/27, 09/2027 or "+
		"September 2027", raw)
}

func expiryOfOne(part, raw string) (Expiry, error) {
	if _, all := wholeDigits(part); !all {
		return Expiry{}, unreadableExpiry(raw)
	}
	switch len(part) {
	case 4:
		if month, ok := MonthOf(part[:2]); ok {
			if year, good := expandYear(numberIn(part[2:]), 2); good {
				return Expiry{Month: month, Year: year}, nil
			}
		}
		if month, ok := MonthOf(part[2:]); ok {
			if year, good := expandYear(numberIn(part[:2]), 2); good {
				return Expiry{Month: month, Year: year}, nil
			}
		}
	case 6:
		if month, ok := MonthOf(part[:2]); ok {
			if year, good := expandYear(numberIn(part[2:]), 4); good {
				return Expiry{Month: month, Year: year}, nil
			}
		}
		if month, ok := MonthOf(part[4:]); ok {
			if year, good := expandYear(numberIn(part[:4]), 4); good {
				return Expiry{Month: month, Year: year}, nil
			}
		}
	}
	return Expiry{}, unreadableExpiry(raw)
}

func numberIn(text string) int {
	value, err := strconv.Atoi(text)
	if err != nil {
		return 0
	}
	return value
}

func expiryOfTwo(first, second, raw string) (Expiry, error) {
	if month, named := monthNamed(strings.ToLower(first)); named {
		if year, ok := YearOf(second); ok {
			return Expiry{Month: month, Year: year}, nil
		}
		return Expiry{}, unreadableExpiry(raw)
	}
	if month, named := monthNamed(strings.ToLower(second)); named {
		if year, ok := YearOf(first); ok {
			return Expiry{Month: month, Year: year}, nil
		}
		return Expiry{}, unreadableExpiry(raw)
	}
	if len(first) == 4 {
		if month, ok := MonthOf(second); ok {
			if year, good := YearOf(first); good {
				return Expiry{Month: month, Year: year}, nil
			}
		}
		return Expiry{}, unreadableExpiry(raw)
	}
	if month, ok := MonthOf(first); ok {
		if year, good := YearOf(second); good {
			return Expiry{Month: month, Year: year}, nil
		}
	}
	if month, ok := MonthOf(second); ok {
		if year, good := YearOf(first); good {
			return Expiry{Month: month, Year: year}, nil
		}
	}
	return Expiry{}, unreadableExpiry(raw)
}

func ExpiryOf(fields map[string]string) (Expiry, bool) {
	held := Expiry{
		Month: numberIn(strings.TrimSpace(fields[ExpiryMonthField])),
		Year:  numberIn(strings.TrimSpace(fields[ExpiryYearField])),
	}
	if held.Valid() {
		return held, true
	}
	parsed, err := ParseExpiry(fields[ExpiryField])
	if err != nil {
		return Expiry{}, false
	}
	return parsed, true
}

func (v *Vault) Expiry(name string) (Expiry, bool) {
	if v == nil || v.Store == nil {
		return Expiry{}, false
	}
	fields, found, err := v.Store.VaultFields(KindCard, Key(KindCard, name))
	if err != nil || !found {
		return Expiry{}, false
	}
	return ExpiryOf(fields)
}
