package vault

import (
	"strings"
	"testing"
)

func TestEverySpellingOfSeptember2027NormalizesToTheSameTwoNumbers(t *testing.T) {
	want := Expiry{Month: 9, Year: 2027}
	for _, written := range []string{
		"9/27", "09/27", "9/2027", "09/2027", "09-2027", "9-27", "09.27",
		"09 / 27", "0927", "092027", "2027-09", "2027/9", "27/09",
		"September 2027", "september 2027", "Sep 2027", "sept 27", "Sep/27",
		"SEPTEMBER/2027", "  09/27  ", "9\\27",
	} {
		got, err := ParseExpiry(written)
		if err != nil {
			t.Errorf("%q would not read: %v", written, err)
			continue
		}
		if got != want {
			t.Errorf("%q read as %d/%d, not %d/%d",
				written, got.Month, got.Year, want.Month, want.Year)
		}
	}
}

func TestAMonthAndAYearThatAreNotOneAreRefusedWithAnErrorThatSaysTheShape(t *testing.T) {
	for _, written := range []string{
		"", "   ", "abc", "09", "9", "927", "13/27", "0/27", "00/00", "9927",
		"09/27/2027", "September", "2027", "Smarch 2027", "13/2027", "09/1999",
		"09/2199", "--", "//",
	} {
		got, err := ParseExpiry(written)
		if err == nil {
			t.Errorf("%q read as %d/%d and should not have", written, got.Month, got.Year)
			continue
		}
		if !strings.Contains(err.Error(), "month") || !strings.Contains(err.Error(), "year") {
			t.Errorf("the error for %q does not say what is wanted: %v", written, err)
		}
	}
}

func TestTheStoredFormIsTwoNumbersAndTheDisplayFormIsBuiltFromThem(t *testing.T) {
	expiry := Expiry{Month: 9, Year: 2027}
	for _, this := range []struct {
		what string
		got  string
		want string
	}{
		{"MM", expiry.MM(), "09"},
		{"M", expiry.M(), "9"},
		{"YY", expiry.YY(), "27"},
		{"YYYY", expiry.YYYY(), "2027"},
		{"display", expiry.String(), "09/27"},
	} {
		if this.got != this.want {
			t.Errorf("%s = %q, want %q", this.what, this.got, this.want)
		}
	}
	if (Expiry{Month: 12, Year: 2030}).MM() != "12" {
		t.Error("a two-digit month is padded again")
	}
}

func TestTheMaxlengthOfTheFieldDecidesTheFormatAndNothingElseDoes(t *testing.T) {
	expiry := Expiry{Month: 9, Year: 2027}
	for _, this := range []struct {
		max    int
		format string
		text   string
	}{
		{3, ExpiryMMYY, "0927"},
		{4, ExpiryMMYY, "0927"},
		{5, ExpiryMMSlashYY, "09/27"},
		{6, ExpiryMMYYYY, "092027"},
		{7, ExpiryMMSlashYYYY, "09/2027"},
	} {
		fill, err := RenderExpiry(expiry, FieldShape{Tag: "input", MaxLength: this.max})
		if err != nil {
			t.Fatalf("maxlength %d: %v", this.max, err)
		}
		if fill.Format != this.format || fill.Text != this.text {
			t.Errorf("maxlength %d gives %s %q, want %s %q",
				this.max, fill.Format, fill.Text, this.format, this.text)
		}
	}
}

func TestAStoredExpiryNeverGoesIntoAFourCharacterFieldWithItsSlash(t *testing.T) {
	expiry, err := ParseExpiry("09/27")
	if err != nil {
		t.Fatal(err)
	}
	fill, err := RenderExpiry(expiry, FieldShape{Tag: "input", MaxLength: 4,
		Placeholder: "MM/YY"})
	if err != nil {
		t.Fatal(err)
	}
	if fill.Text != "0927" {
		t.Fatalf("a maxlength=4 field was given %q, and four characters of that is %q",
			fill.Text, string([]rune(fill.Text)[:4]))
	}
	if strings.Contains(fill.Text, "/") {
		t.Errorf("the separator went into a field with no room for it: %q", fill.Text)
	}
}

func TestWithNoMaxlengthThePlaceholderDecidesAndTheDefaultIsMMSlashYY(t *testing.T) {
	expiry := Expiry{Month: 9, Year: 2027}
	for _, this := range []struct {
		shape  FieldShape
		format string
		text   string
	}{
		{FieldShape{Tag: "input"}, ExpiryMMSlashYY, "09/27"},
		{FieldShape{Tag: "input", Placeholder: "MM/YY"}, ExpiryMMSlashYY, "09/27"},
		{FieldShape{Tag: "input", Placeholder: "MMYY"}, ExpiryMMYY, "0927"},
		{FieldShape{Tag: "input", Placeholder: "MM/YYYY"}, ExpiryMMSlashYYYY, "09/2027"},
		{FieldShape{Tag: "input", Placeholder: "MMYYYY"}, ExpiryMMYYYY, "092027"},
		{FieldShape{Tag: "input", Pattern: `\d{2}/\d{4}`}, ExpiryMMSlashYYYY, "09/2027"},
		{FieldShape{Tag: "input", Aria: "Expiry date MM-YY"}, ExpiryMMSlashYY, "09/27"},
		{FieldShape{Tag: "input", MaxLength: 9, Placeholder: "MM / YYYY"},
			ExpiryMMSlashYYYY, "09/2027"},
	} {
		fill, err := RenderExpiry(expiry, this.shape)
		if err != nil {
			t.Fatalf("%+v: %v", this.shape, err)
		}
		if fill.Format != this.format || fill.Text != this.text {
			t.Errorf("%+v gives %s %q, want %s %q",
				this.shape, fill.Format, fill.Text, this.format, this.text)
		}
	}
}

func TestSplitTextInputsTakeTheirOwnComponentAndNothingMore(t *testing.T) {
	expiry := Expiry{Month: 9, Year: 2027}
	for _, this := range []struct {
		what  string
		shape FieldShape
		part  string
		text  string
	}{
		{"autocomplete says month",
			FieldShape{Tag: "input", Autocomplete: "cc-exp-month", MaxLength: 2},
			ExpiryMonthPart, "09"},
		{"autocomplete says year",
			FieldShape{Tag: "input", Autocomplete: "cc-exp-year", MaxLength: 2},
			ExpiryYearPart, "27"},
		{"a four-wide year field",
			FieldShape{Tag: "input", Autocomplete: "cc-exp-year", MaxLength: 4},
			ExpiryYearPart, "2027"},
		{"the name says month",
			FieldShape{Tag: "input", Name: "card-exp-month"}, ExpiryMonthPart, "09"},
		{"the placeholder says YYYY",
			FieldShape{Tag: "input", Name: "expYear", Placeholder: "YYYY"},
			ExpiryYearPart, "2027"},
		{"two characters and no hint at all",
			FieldShape{Tag: "input", MaxLength: 2}, ExpiryMonthPart, "09"},
		{"one character of room",
			FieldShape{Tag: "input", Name: "month", MaxLength: 1}, ExpiryMonthPart, "9"},
	} {
		fill, err := RenderExpiry(expiry, this.shape)
		if err != nil {
			t.Fatalf("%s: %v", this.what, err)
		}
		if fill.Format != ExpirySplit {
			t.Errorf("%s gives format %s, want %s", this.what, fill.Format, ExpirySplit)
		}
		if fill.Part != this.part || fill.Text != this.text {
			t.Errorf("%s gives %s %q, want %s %q",
				this.what, fill.Part, fill.Text, this.part, this.text)
		}
	}
}

func TestACombinedFieldIsNotMistakenForAComponentOne(t *testing.T) {
	expiry := Expiry{Month: 9, Year: 2027}
	fill, err := RenderExpiry(expiry, FieldShape{Tag: "input",
		Autocomplete: "cc-exp", Name: "cc-exp-month-and-year", MaxLength: 5})
	if err != nil {
		t.Fatal(err)
	}
	if fill.Format != ExpiryMMSlashYY || fill.Text != "09/27" {
		t.Errorf("cc-exp with a confusing name gives %s %q", fill.Format, fill.Text)
	}
}

func monthOptions(written ...string) []Option {
	out := []Option{{Value: "", Text: "Month"}}
	for _, one := range written {
		value, text, found := strings.Cut(one, "|")
		if !found {
			text = value
		}
		out = append(out, Option{Value: value, Text: text})
	}
	return out
}

func TestAMonthDropdownIsMatchedByNumberByPaddingAndByName(t *testing.T) {
	expiry := Expiry{Month: 9, Year: 2027}
	for _, this := range []struct {
		what    string
		options []Option
		want    string
	}{
		{"padded values", monthOptions("01", "02", "09", "12"), "09"},
		{"bare values", monthOptions("1", "2", "9", "12"), "9"},
		{"names", monthOptions("January", "September", "December"), "September"},
		{"short names", monthOptions("Jan", "Sep", "Dec"), "Sep"},
		{"a number with a name beside it",
			monthOptions("01|January", "09|September"), "September"},
		{"a name for a value and a number for words",
			monthOptions("January|1", "September|9"), "9"},
	} {
		fill, err := RenderExpiry(expiry, FieldShape{Tag: "select", Name: "exp-month",
			Options: this.options})
		if err != nil {
			t.Fatalf("%s: %v", this.what, err)
		}
		if fill.Format != ExpirySelect || !fill.Chose {
			t.Errorf("%s was typed, not chosen: %+v", this.what, fill)
		}
		if fill.Part != ExpiryMonthPart {
			t.Errorf("%s was read as the %s dropdown", this.what, fill.Part)
		}
		if fill.Option != this.want {
			t.Errorf("%s chose %q, want %q", this.what, fill.Option, this.want)
		}
	}
}

func TestAYearDropdownIsMatchedOnTwoDigitsAndOnFour(t *testing.T) {
	expiry := Expiry{Month: 9, Year: 2027}
	for _, this := range []struct {
		what    string
		options []Option
		want    string
	}{
		{"four digits", monthOptions("2026", "2027", "2028"), "2027"},
		{"two digits", monthOptions("26", "27", "28"), "27"},
		{"two for a value and four for words",
			monthOptions("26|2026", "27|2027"), "2027"},
	} {
		fill, err := RenderExpiry(expiry, FieldShape{Tag: "select", Name: "exp-year",
			Options: this.options})
		if err != nil {
			t.Fatalf("%s: %v", this.what, err)
		}
		if fill.Part != ExpiryYearPart || fill.Option != this.want {
			t.Errorf("%s chose %s %q, want %s %q",
				this.what, fill.Part, fill.Option, ExpiryYearPart, this.want)
		}
	}
}

func TestADropdownThatHoldsNeitherMonthsNorYearsIsRefusedAndNothingIsChosen(t *testing.T) {
	_, err := RenderExpiry(Expiry{Month: 9, Year: 2027}, FieldShape{Tag: "select",
		Options: monthOptions("Visa", "Mastercard")})
	if err == nil {
		t.Fatal("a card-brand dropdown was taken for an expiry one")
	}
	if !strings.Contains(err.Error(), "months") || !strings.Contains(err.Error(), "years") {
		t.Errorf("the refusal does not say what the dropdown lacked: %v", err)
	}
}

func TestADropdownMissingTheYearOnFileIsRefusedRatherThanGuessed(t *testing.T) {
	_, err := RenderExpiry(Expiry{Month: 9, Year: 2027}, FieldShape{Tag: "select",
		Name: "exp-year", Options: monthOptions("2024", "2025", "2026")})
	if err == nil {
		t.Fatal("a dropdown with no 2027 in it was filled anyway")
	}
	if !strings.Contains(err.Error(), "year") {
		t.Errorf("the refusal does not name what was missing: %v", err)
	}
}

func TestTheNextBestFormatIsTheSameNumbersWrittenTheOtherWay(t *testing.T) {
	expiry := Expiry{Month: 9, Year: 2027}
	for _, this := range []struct {
		from ExpiryFill
		want string
		text string
	}{
		{ExpiryFill{Format: ExpiryMMYY, Text: "0927"}, ExpiryMMSlashYY, "09/27"},
		{ExpiryFill{Format: ExpiryMMSlashYY, Text: "09/27"}, ExpiryMMYY, "0927"},
		{ExpiryFill{Format: ExpiryMMYYYY, Text: "092027"}, ExpiryMMSlashYYYY, "09/2027"},
		{ExpiryFill{Format: ExpiryMMSlashYYYY, Text: "09/2027"}, ExpiryMMYYYY, "092027"},
		{ExpiryFill{Format: ExpirySplit, Part: ExpiryMonthPart, Text: "09"},
			ExpirySplit, "9"},
		{ExpiryFill{Format: ExpirySplit, Part: ExpiryYearPart, Text: "27"},
			ExpirySplit, "2027"},
	} {
		next, more := NextExpiryFill(expiry, FieldShape{}, this.from)
		if !more {
			t.Errorf("%s had no second try", this.from.Format)
			continue
		}
		if next.Format != this.want || next.Text != this.text {
			t.Errorf("%s retries as %s %q, want %s %q",
				this.from.Format, next.Format, next.Text, this.want, this.text)
		}
	}
}

func TestASecondTryTheFieldHasNoRoomForIsNotTried(t *testing.T) {
	expiry := Expiry{Month: 9, Year: 2027}
	for _, this := range []struct {
		what  string
		shape FieldShape
		from  ExpiryFill
	}{
		{"four characters cannot take a separator", FieldShape{MaxLength: 4},
			ExpiryFill{Format: ExpiryMMYY, Text: "0927"}},
		{"six characters cannot take a separator", FieldShape{MaxLength: 6},
			ExpiryFill{Format: ExpiryMMYYYY, Text: "092027"}},
		{"two characters cannot take four digits of year", FieldShape{MaxLength: 2},
			ExpiryFill{Format: ExpirySplit, Part: ExpiryYearPart, Text: "27"}},
	} {
		if next, more := NextExpiryFill(expiry, this.shape, this.from); more {
			t.Errorf("%s, and it was tried as %s %q",
				this.what, next.Format, next.Text)
		}
	}
}

func TestADropdownIsChosenByItsWordsFirstAndByItsValueOnTheSecondTry(t *testing.T) {
	shape := FieldShape{Tag: "select", Name: "exp-month",
		Options: monthOptions("09|September")}
	fill, err := RenderExpiry(Expiry{Month: 9, Year: 2027}, shape)
	if err != nil {
		t.Fatal(err)
	}
	if fill.Option != "September" || fill.Value != "09" || fill.ByValue {
		t.Fatalf("the first choice is %+v", fill)
	}
	next, more := NextExpiryFill(Expiry{Month: 9, Year: 2027}, shape, fill)
	if !more {
		t.Fatal("a dropdown had no second try")
	}
	if !next.ByValue || next.Value != "09" {
		t.Errorf("the second try is %+v", next)
	}
	if _, again := NextExpiryFill(Expiry{Month: 9, Year: 2027}, shape, next); again {
		t.Error("a dropdown was tried a third time")
	}
}

func TestWhatTheFieldReadsBackIsCheckedAgainstTheNumbersOnFile(t *testing.T) {
	expiry := Expiry{Month: 9, Year: 2027}
	for _, this := range []struct {
		fill ExpiryFill
		read string
		want bool
	}{
		{ExpiryFill{Format: ExpiryMMYY}, "0927", true},
		{ExpiryFill{Format: ExpiryMMSlashYY}, "09/27", true},
		{ExpiryFill{Format: ExpiryMMSlashYYYY}, "09/2027", true},
		{ExpiryFill{Format: ExpiryMMYY}, "09/2", false},
		{ExpiryFill{Format: ExpiryMMYY}, "092", false},
		{ExpiryFill{Format: ExpiryMMSlashYY}, "", false},
		{ExpiryFill{Format: ExpiryMMSlashYY}, "10/27", false},
		{ExpiryFill{Format: ExpirySplit, Part: ExpiryMonthPart}, "09", true},
		{ExpiryFill{Format: ExpirySplit, Part: ExpiryMonthPart}, "9", true},
		{ExpiryFill{Format: ExpirySplit, Part: ExpiryMonthPart}, "10", false},
		{ExpiryFill{Format: ExpirySplit, Part: ExpiryYearPart}, "27", true},
		{ExpiryFill{Format: ExpirySplit, Part: ExpiryYearPart}, "2027", true},
		{ExpiryFill{Format: ExpirySplit, Part: ExpiryYearPart}, "2028", false},
		{ExpiryFill{Format: ExpirySelect, Part: ExpiryMonthPart}, "September", true},
		{ExpiryFill{Format: ExpirySelect, Part: ExpiryYearPart}, "2027", true},
	} {
		if got := ExpiryLanded(expiry, this.fill, this.read); got != this.want {
			t.Errorf("%s reading back %q is %v, want %v",
				this.fill.Format, this.read, got, this.want)
		}
	}
}

func TestTheFormatNamesAreAClosedSetAndEveryRenderUsesOneOfThem(t *testing.T) {
	known := map[string]bool{}
	for _, name := range ExpiryFormats {
		known[name] = true
	}
	if len(known) != 6 {
		t.Fatalf("the format names are %v", ExpiryFormats)
	}
	for _, shape := range []FieldShape{
		{Tag: "input"}, {Tag: "input", MaxLength: 4}, {Tag: "input", MaxLength: 5},
		{Tag: "input", MaxLength: 6}, {Tag: "input", MaxLength: 7},
		{Tag: "input", MaxLength: 2}, {Tag: "input", Name: "exp-year"},
		{Tag: "select", Name: "exp-month", Options: monthOptions("09")},
		{Tag: "select", Name: "exp-year", Options: monthOptions("2027")},
	} {
		fill, err := RenderExpiry(Expiry{Month: 9, Year: 2027}, shape)
		if err != nil {
			t.Fatalf("%+v: %v", shape, err)
		}
		if !known[fill.Format] {
			t.Errorf("%+v gives the format %q, which is not one of the six",
				shape, fill.Format)
		}
	}
}
