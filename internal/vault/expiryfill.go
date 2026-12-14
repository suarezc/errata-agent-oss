package vault

import (
	"fmt"
	"strings"
)

const (
	ExpiryMMYY = "MMYY"

	ExpiryMMSlashYY = "MM/YY"

	ExpiryMMYYYY = "MMYYYY"

	ExpiryMMSlashYYYY = "MM/YYYY"

	ExpirySplit = "SPLIT"

	ExpirySelect = "SELECT"
)

var ExpiryFormats = []string{
	ExpiryMMYY, ExpiryMMSlashYY, ExpiryMMYYYY, ExpiryMMSlashYYYY,
	ExpirySplit, ExpirySelect,
}

const (
	ExpiryWhole = ""

	ExpiryMonthPart = "month"

	ExpiryYearPart = "year"
)

type Option struct {
	Value string `json:"value"`
	Text  string `json:"text"`
}

type FieldShape struct {
	Tag          string   `json:"tag"`
	Type         string   `json:"type"`
	MaxLength    int      `json:"maxLength"`
	Autocomplete string   `json:"autocomplete"`
	Placeholder  string   `json:"placeholder"`
	Pattern      string   `json:"pattern"`
	Aria         string   `json:"aria"`
	Name         string   `json:"name"`
	ID           string   `json:"id"`
	Label        string   `json:"label"`
	Value        string   `json:"value"`
	Options      []Option `json:"options"`
}

type ExpiryFill struct {
	Format string

	Part string

	Text string

	Option string

	Value string

	Chose bool

	ByValue bool
}

func (f FieldShape) hints() string {
	return strings.ToLower(strings.Join([]string{
		f.Autocomplete, f.Placeholder, f.Pattern, f.Aria, f.Name, f.ID, f.Label,
	}, " "))
}

func (f FieldShape) written() string {
	return strings.ToLower(strings.Join([]string{f.Placeholder, f.Pattern, f.Aria}, " "))
}

func (f FieldShape) selects() bool {
	return strings.ToLower(strings.TrimSpace(f.Tag)) == "select"
}

func (f FieldShape) completes(token string) bool {
	for _, word := range strings.Fields(strings.ToLower(f.Autocomplete)) {
		if word == token {
			return true
		}
	}
	return false
}

func (f FieldShape) wantsMonth() bool {
	if f.completes("cc-exp-month") {
		return true
	}
	if f.completes("cc-exp") || f.completes("cc-exp-date") {
		return false
	}
	said := f.hints()
	return saysMonth(said) && !saysYear(said)
}

func (f FieldShape) wantsYear() bool {
	if f.completes("cc-exp-year") {
		return true
	}
	if f.completes("cc-exp") || f.completes("cc-exp-date") {
		return false
	}
	said := f.hints()
	return saysYear(said) && !saysMonth(said)
}

func saysMonth(said string) bool {
	for _, word := range []string{"month", "mois", "mm"} {
		if strings.Contains(said, word) {
			return true
		}
	}
	return false
}

func saysYear(said string) bool {
	for _, word := range []string{"year", "annee", "année", "yy"} {
		if strings.Contains(said, word) {
			return true
		}
	}
	return false
}

func allMonths(options []Option) bool {
	seen := 0
	for _, option := range options {
		if blankOption(option) {
			continue
		}
		if _, ok := MonthOf(option.Value); ok {
			seen++
			continue
		}
		if _, ok := MonthOf(option.Text); ok {
			seen++
			continue
		}
		return false
	}
	return seen > 0
}

func allYears(options []Option) bool {
	seen := 0
	for _, option := range options {
		if blankOption(option) {
			continue
		}
		if _, ok := YearOf(option.Value); ok {
			seen++
			continue
		}
		if _, ok := YearOf(option.Text); ok {
			seen++
			continue
		}
		return false
	}
	return seen > 0
}

func blankOption(option Option) bool {
	if strings.TrimSpace(option.Value) == "" {
		return true
	}
	said := strings.ToLower(strings.TrimSpace(option.Text))
	switch said {
	case "", "mm", "yy", "yyyy", "month", "year", "--", "-", "select":
		return true
	}
	return false
}

func MatchMonth(options []Option, month int) (Option, bool, bool) {
	for _, option := range options {
		if blankOption(option) {
			continue
		}
		if found, ok := MonthOf(option.Value); ok && found == month {
			return option, true, false
		}
	}
	for _, option := range options {
		if blankOption(option) {
			continue
		}
		if found, ok := MonthOf(option.Text); ok && found == month {
			return option, true, true
		}
	}
	return Option{}, false, false
}

func MatchYear(options []Option, year int) (Option, bool, bool) {
	for _, option := range options {
		if blankOption(option) {
			continue
		}
		if found, ok := YearOf(option.Value); ok && found == year {
			return option, true, false
		}
	}
	for _, option := range options {
		if blankOption(option) {
			continue
		}
		if found, ok := YearOf(option.Text); ok && found == year {
			return option, true, true
		}
	}
	return Option{}, false, false
}

func RenderExpiry(e Expiry, f FieldShape) (ExpiryFill, error) {
	if !e.Valid() {
		return ExpiryFill{}, fmt.Errorf("the expiry on file is not a month and a year")
	}
	if f.selects() {
		return chooseExpiry(e, f)
	}
	if part := splitPart(f); part != ExpiryWhole {
		return ExpiryFill{Format: ExpirySplit, Part: part,
			Text: splitText(e, f, part)}, nil
	}
	return ExpiryFill{Format: wholeFormat(f), Text: expiryText(e, wholeFormat(f))}, nil
}

func splitPart(f FieldShape) string {
	switch {
	case f.wantsMonth():
		return ExpiryMonthPart
	case f.wantsYear():
		return ExpiryYearPart
	case f.MaxLength == 2:
		return ExpiryMonthPart
	}
	return ExpiryWhole
}

func splitText(e Expiry, f FieldShape, part string) string {
	if part == ExpiryYearPart {
		if f.MaxLength >= 4 || wideYear(f) {
			return e.YYYY()
		}
		return e.YY()
	}
	if f.MaxLength == 1 {
		return e.M()
	}
	return e.MM()
}

func wideYear(f FieldShape) bool {
	return f.MaxLength == 0 && strings.Contains(f.written(), "yyyy")
}

func wholeFormat(f FieldShape) string {
	switch {
	case f.MaxLength > 0 && f.MaxLength <= 4:
		return ExpiryMMYY
	case f.MaxLength == 5:
		return ExpiryMMSlashYY
	case f.MaxLength == 6:
		return ExpiryMMYYYY
	case f.MaxLength == 7:
		return ExpiryMMSlashYYYY
	}
	return hintedFormat(f)
}

func hintedFormat(f FieldShape) string {
	said := f.written()
	wide := strings.Contains(said, "yyyy") || strings.Contains(said, "{4}") ||
		strings.Contains(said, `\d\d\d\d`)
	apart := strings.ContainsAny(said, "/-.")
	switch {
	case wide && apart:
		return ExpiryMMSlashYYYY
	case wide:
		return ExpiryMMYYYY
	case strings.Contains(said, "yy") && !apart:
		return ExpiryMMYY
	}
	return ExpiryMMSlashYY
}

func expiryText(e Expiry, format string) string {
	switch format {
	case ExpiryMMYY:
		return e.MM() + e.YY()
	case ExpiryMMYYYY:
		return e.MM() + e.YYYY()
	case ExpiryMMSlashYYYY:
		return e.MM() + "/" + e.YYYY()
	}
	return e.MM() + "/" + e.YY()
}

func chooseExpiry(e Expiry, f FieldShape) (ExpiryFill, error) {
	part := ExpiryWhole
	switch {
	case f.completes("cc-exp-month"):
		part = ExpiryMonthPart
	case f.completes("cc-exp-year"):
		part = ExpiryYearPart
	case allMonths(f.Options):
		part = ExpiryMonthPart
	case allYears(f.Options):
		part = ExpiryYearPart
	case f.wantsMonth():
		part = ExpiryMonthPart
	case f.wantsYear():
		part = ExpiryYearPart
	}
	if part == ExpiryWhole {
		return ExpiryFill{}, fmt.Errorf("that dropdown's options are neither months nor " +
			"years, so nothing was chosen")
	}
	var option Option
	var found bool
	if part == ExpiryYearPart {
		option, found, _ = MatchYear(f.Options, e.Year)
	} else {
		option, found, _ = MatchMonth(f.Options, e.Month)
	}
	if !found {
		return ExpiryFill{}, fmt.Errorf("that dropdown offers no option for the %s on "+
			"file, so nothing was chosen", part)
	}
	return ExpiryFill{Format: ExpirySelect, Part: part, Option: optionWords(option),
		Value: strings.TrimSpace(option.Value), Chose: true}, nil
}

func optionWords(option Option) string {
	if words := strings.TrimSpace(option.Text); words != "" {
		return words
	}
	return strings.TrimSpace(option.Value)
}

func NextExpiryFill(e Expiry, f FieldShape, prev ExpiryFill) (ExpiryFill, bool) {
	switch prev.Format {
	case ExpiryMMYY:
		return typedAgain(e, f, ExpiryMMSlashYY)
	case ExpiryMMSlashYY:
		return typedAgain(e, f, ExpiryMMYY)
	case ExpiryMMYYYY:
		return typedAgain(e, f, ExpiryMMSlashYYYY)
	case ExpiryMMSlashYYYY:
		return typedAgain(e, f, ExpiryMMYYYY)
	case ExpirySplit:
		return nextSplit(e, f, prev)
	case ExpirySelect:
		return nextChoice(prev)
	}
	return ExpiryFill{}, false
}

func typedAgain(e Expiry, f FieldShape, format string) (ExpiryFill, bool) {
	text := expiryText(e, format)
	if !fits(f, text) {
		return ExpiryFill{}, false
	}
	return ExpiryFill{Format: format, Text: text}, true
}

func fits(f FieldShape, text string) bool {
	return f.MaxLength <= 0 || len([]rune(text)) <= f.MaxLength
}

func nextSplit(e Expiry, f FieldShape, prev ExpiryFill) (ExpiryFill, bool) {
	next := ExpiryFill{Format: ExpirySplit, Part: prev.Part}
	if prev.Part == ExpiryYearPart {
		next.Text = e.YY()
		if prev.Text == e.YY() {
			next.Text = e.YYYY()
		}
	} else {
		next.Text = e.MM()
		if prev.Text == e.MM() {
			next.Text = e.M()
		}
	}
	if next.Text == prev.Text || !fits(f, next.Text) {
		return ExpiryFill{}, false
	}
	return next, true
}

func nextChoice(prev ExpiryFill) (ExpiryFill, bool) {
	if prev.ByValue || strings.TrimSpace(prev.Value) == "" {
		return ExpiryFill{}, false
	}
	next := prev
	next.ByValue = true
	return next, true
}

func ExpiryLanded(e Expiry, fill ExpiryFill, read string) bool {
	read = strings.TrimSpace(read)
	if read == "" {
		return false
	}
	switch fill.Part {
	case ExpiryMonthPart:
		month, ok := MonthOf(read)
		return ok && month == e.Month
	case ExpiryYearPart:
		year, ok := YearOf(read)
		return ok && year == e.Year
	}
	held, err := ParseExpiry(read)
	if err != nil {
		return false
	}
	return held == e
}
