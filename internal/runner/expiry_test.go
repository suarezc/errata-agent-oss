package runner

import (
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/vault"
)

const expiryPage = `- Page URL: https://hostelworld.example/checkout
- Page Title: Payment`

func (a *accountTools) onFields(t *testing.T, fields map[string]*browser.FakeField) *browser.Fake {
	t.Helper()
	fake := browser.NewFake()
	fake.Snapshots = []string{expiryPage}
	fake.Fields = fields
	session, err := fake.Open(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	toolbox, err := fake.Tools(t.Context(), session)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { toolbox.Close() })
	a.tools.session, a.tools.toolbox = session, toolbox
	return fake
}

func cardWithExpiry(t *testing.T, held *vault.Vault, written string) {
	t.Helper()
	if _, err := held.Put(vault.KindCard, "", map[string]string{
		"number": cardOnFile, "expiry": written, "brand": "Visa",
	}); err != nil {
		t.Fatal(err)
	}
}

func typedInto(t *testing.T, fake *browser.Fake, want string) {
	t.Helper()
	for _, call := range fake.Last().Calls() {
		if strings.Contains(call, want) {
			return
		}
	}
	t.Fatalf("nothing on the page was given %q: %v", want, fake.Last().Calls())
}

func TestAnExpiryOnFileGoesIntoAFourCharacterFieldWithoutItsSeparator(t *testing.T) {
	a, held := vaultUnder(t)
	cardWithExpiry(t, held, "09/27")
	field := &browser.FakeField{
		Shape: `{"tag":"input","type":"text","maxLength":4,"placeholder":"MM/YY"}`,
		Max:   4,
	}
	fake := a.onFields(t, map[string]*browser.FakeField{"Expiry": field})

	out, _, handled := a.tools.locator(t.Context(),
		vaultFillCall("v1", "card", "0042", "expiry", "Expiry", ""))
	if !handled {
		t.Fatal("vault_fill was not one of the worker's own tools")
	}
	typedInto(t, fake, `0927`)
	if held := field.Held(); held != "0927" {
		t.Errorf("the field holds %q, and a truncated 09/27 would be 09/2", held)
	}
	if !strings.Contains(out.Output, vault.ExpiryMMYY) {
		t.Errorf("the answer does not say the format used:\n%s", out.Output)
	}
	if !strings.Contains(out.Output, "reads back as the expiry on file") {
		t.Errorf("the answer does not say the field was read back:\n%s", out.Output)
	}
	if said := eventOfType(t, a, EventBrowserResult); said["expiry"] != vault.ExpiryMMYY ||
		said["expiryCheck"] != ExpiryMatched {
		t.Errorf("the record does not carry the format and the check: %v", said)
	}
}

func TestTheFieldsOwnShapeDecidesHowTheExpiryIsWritten(t *testing.T) {
	for _, this := range []struct {
		what   string
		shape  string
		max    int
		want   string
		format string
	}{
		{"five characters", `{"tag":"input","maxLength":5}`, 5, "09/27",
			vault.ExpiryMMSlashYY},
		{"six characters", `{"tag":"input","maxLength":6}`, 6, "092027",
			vault.ExpiryMMYYYY},
		{"seven characters", `{"tag":"input","maxLength":7}`, 7, "09/2027",
			vault.ExpiryMMSlashYYYY},
		{"no maximum at all", `{"tag":"input"}`, 0, "09/27", vault.ExpiryMMSlashYY},
		{"a month of its own",
			`{"tag":"input","maxLength":2,"autocomplete":"cc-exp-month"}`, 2, "09",
			vault.ExpirySplit},
		{"a year of its own",
			`{"tag":"input","maxLength":2,"autocomplete":"cc-exp-year"}`, 2, "27",
			vault.ExpirySplit},
		{"a four-wide year of its own",
			`{"tag":"input","maxLength":4,"autocomplete":"cc-exp-year"}`, 4, "2027",
			vault.ExpirySplit},
	} {
		a, held := vaultUnder(t)
		cardWithExpiry(t, held, "09/27")
		field := &browser.FakeField{Shape: this.shape, Max: this.max}
		fake := a.onFields(t, map[string]*browser.FakeField{"Expiry": field})

		out, _, _ := a.tools.locator(t.Context(),
			vaultFillCall("v1", "card", "0042", "expiry", "Expiry", ""))
		if got := field.Held(); got != this.want {
			t.Errorf("%s: the field holds %q, want %q", this.what, got, this.want)
		}
		if !strings.Contains(out.Output, this.format) {
			t.Errorf("%s: the answer does not name %s:\n%s",
				this.what, this.format, out.Output)
		}
		_ = fake
	}
}

func TestAMonthDropdownIsChosenAndNotTypedInto(t *testing.T) {
	a, held := vaultUnder(t)
	cardWithExpiry(t, held, "09/27")
	field := &browser.FakeField{Shape: `{"tag":"select","name":"exp-month",` +
		`"options":[{"value":"","text":"Month"},{"value":"09","text":"September"},` +
		`{"value":"10","text":"October"}]}`}
	fake := a.onFields(t, map[string]*browser.FakeField{"Expiry month": field})

	out, _, _ := a.tools.locator(t.Context(),
		vaultFillCall("v1", "card", "0042", "expiry", "Expiry month", ""))
	typedInto(t, fake, "selectOption")
	for _, call := range fake.Last().Calls() {
		if strings.Contains(call, ".fill(") {
			t.Errorf("a dropdown was typed into: %s", call)
		}
	}
	if held := field.Held(); held != "September" {
		t.Errorf("the dropdown was left showing %q", held)
	}
	if !strings.Contains(out.Output, vault.ExpirySelect) {
		t.Errorf("the answer does not say the option was chosen:\n%s", out.Output)
	}
}

func TestAYearDropdownIsMatchedOnTheFourDigitOption(t *testing.T) {
	a, held := vaultUnder(t)
	cardWithExpiry(t, held, "09/27")
	field := &browser.FakeField{Shape: `{"tag":"select","name":"exp-year",` +
		`"options":[{"value":"2026","text":"2026"},{"value":"2027","text":"2027"}]}`}
	a.onFields(t, map[string]*browser.FakeField{"Expiry year": field})

	out, _, _ := a.tools.locator(t.Context(),
		vaultFillCall("v1", "card", "0042", "expiry", "Expiry year", ""))
	if held := field.Held(); held != "2027" {
		t.Errorf("the year dropdown was left showing %q", held)
	}
	if !strings.Contains(out.Output, vault.ExpiryYearPart) {
		t.Errorf("the answer does not say which half went in:\n%s", out.Output)
	}
}

func TestAFieldThatReadsBackWrongIsFilledOnceMoreTheOtherWay(t *testing.T) {
	a, held := vaultUnder(t)
	cardWithExpiry(t, held, "09/27")
	field := &browser.FakeField{
		Shape: `{"tag":"input","maxLength":5}`,
		Reads: []string{"09/2"},
	}
	fake := a.onFields(t, map[string]*browser.FakeField{"Expiry": field})

	out, _, _ := a.tools.locator(t.Context(),
		vaultFillCall("v1", "card", "0042", "expiry", "Expiry", ""))
	typedInto(t, fake, `09/27`)
	typedInto(t, fake, `0927`)
	if !strings.Contains(out.Output, "would not hold the expiry as "+vault.ExpiryMMSlashYY) {
		t.Errorf("the answer does not say the first try failed:\n%s", out.Output)
	}
	if !strings.Contains(out.Output, "reads back as the expiry on file") {
		t.Errorf("the answer does not say the second try landed:\n%s", out.Output)
	}
	said := eventOfType(t, a, EventBrowserResult)
	if said["expiryCheck"] != ExpiryRetried || said["expiryRetried"] != vault.ExpiryMMYY {
		t.Errorf("the record does not carry the second try: %v", said)
	}
}

func TestAFieldThatWillNotHoldTheExpiryIsReportedAndNotClaimed(t *testing.T) {
	a, held := vaultUnder(t)
	cardWithExpiry(t, held, "09/27")
	field := &browser.FakeField{
		Shape: `{"tag":"input","maxLength":5}`,
		Reads: []string{"", ""},
	}
	fake := a.onFields(t, map[string]*browser.FakeField{"Expiry": field})

	out, _, _ := a.tools.locator(t.Context(),
		vaultFillCall("v1", "card", "0042", "expiry", "Expiry", ""))
	typedInto(t, fake, `09/27`)
	typedInto(t, fake, `0927`)
	if !strings.Contains(out.Output, "It does not hold the expiry") {
		t.Errorf("the answer claims a fill that did not land:\n%s", out.Output)
	}
	if strings.Contains(out.Output, "Read the field") || strings.Contains(out.Output, "treat") {
		t.Errorf("the answer tells the model what to do:\n%s", out.Output)
	}
	said := eventOfType(t, a, EventBrowserResult)
	if said["expiryCheck"] != ExpiryMismatch {
		t.Errorf("the record says the fill was %v", said["expiryCheck"])
	}
	tries := 0
	for _, call := range fake.Last().Calls() {
		if strings.Contains(call, ".fill(") {
			tries++
		}
	}
	if tries != 2 {
		t.Errorf("the field was filled %d times, and one retry is the whole of it", tries)
	}
}

func TestAFieldWithNoRoomForASecondTryIsFilledOnceAndReportedHonestly(t *testing.T) {
	a, held := vaultUnder(t)
	cardWithExpiry(t, held, "09/27")
	field := &browser.FakeField{
		Shape: `{"tag":"input","maxLength":4}`,
		Max:   4,
		Reads: []string{"", ""},
	}
	fake := a.onFields(t, map[string]*browser.FakeField{"Expiry": field})

	out, _, _ := a.tools.locator(t.Context(),
		vaultFillCall("v1", "card", "0042", "expiry", "Expiry", ""))
	fills := 0
	for _, call := range fake.Last().Calls() {
		if strings.Contains(call, ".fill(") {
			fills++
		}
	}
	if fills != 1 {
		t.Errorf("the field was filled %d times, and nothing longer fits in it", fills)
	}
	if strings.Contains(out.Output, vault.ExpiryMMSlashYY) {
		t.Errorf("a format with no room in the field was named:\n%s", out.Output)
	}
	if !strings.Contains(out.Output, "It does not hold the expiry") {
		t.Errorf("the answer claims a fill that did not land:\n%s", out.Output)
	}
	if said := eventOfType(t, a, EventBrowserResult); said["expiryCheck"] != ExpiryMismatch {
		t.Errorf("the record says the fill was %v", said["expiryCheck"])
	}
}

func TestACardWithNoExpiryOnFileTypesNothingAndSaysSo(t *testing.T) {
	a, held := vaultUnder(t)
	if _, err := held.Put(vault.KindCard, "", map[string]string{
		"number": cardOnFile, "brand": "Visa",
	}); err != nil {
		t.Fatal(err)
	}
	field := &browser.FakeField{Shape: `{"tag":"input","maxLength":5}`}
	fake := a.onFields(t, map[string]*browser.FakeField{"Expiry": field})

	out, _, _ := a.tools.locator(t.Context(),
		vaultFillCall("v1", "card", "0042", "expiry", "Expiry", ""))
	if !strings.Contains(out.Output, "no expiry (mm/yy) on file for the card ending 0042") {
		t.Errorf("the answer does not say the expiry is missing:\n%s", out.Output)
	}
	if strings.Contains(out.Output, "request_from_owner") {
		t.Errorf("the answer tells the model what to call:\n%s", out.Output)
	}
	for _, call := range fake.Last().Calls() {
		if strings.Contains(call, ".fill(") {
			t.Errorf("something was typed with nothing on file: %s", call)
		}
	}
}

func TestADropdownOfNeitherMonthsNorYearsIsRefusedAndNothingIsChosen(t *testing.T) {
	a, held := vaultUnder(t)
	cardWithExpiry(t, held, "09/27")
	field := &browser.FakeField{Shape: `{"tag":"select","name":"brand",` +
		`"options":[{"value":"visa","text":"Visa"},{"value":"mc","text":"Mastercard"}]}`}
	fake := a.onFields(t, map[string]*browser.FakeField{"Card type": field})

	out, _, _ := a.tools.locator(t.Context(),
		vaultFillCall("v1", "card", "0042", "expiry", "Card type", ""))
	if !strings.Contains(out.Output, "months") {
		t.Errorf("the refusal does not say what the dropdown holds:\n%s", out.Output)
	}
	for _, call := range fake.Last().Calls() {
		if strings.Contains(call, "selectOption") {
			t.Errorf("an option was chosen in a dropdown of card brands: %s", call)
		}
	}
}

func TestTheExpiryIsWrittenIntoTheFieldAtAnAddressAndReadBackFromIt(t *testing.T) {
	a, held := vaultUnder(t)
	cardWithExpiry(t, held, "09/27")
	field := &browser.FakeField{Shape: `{"tag":"input","maxLength":4}`, Max: 4}
	fake := a.onFields(t, map[string]*browser.FakeField{"card-exp": field})

	out, _, _ := a.tools.locator(t.Context(),
		vaultFillCall("v1", "card", "0042", "expiry", "", "id=card-exp"))
	if got := field.Held(); got != "0927" {
		t.Errorf("the field at its address holds %q", got)
	}
	if !strings.Contains(out.Output, "reads back as the expiry on file") {
		t.Errorf("the field at an address was not read back:\n%s", out.Output)
	}
	_ = fake
}
