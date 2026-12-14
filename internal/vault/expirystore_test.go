package vault

import (
	"strings"
	"testing"
)

func TestWhatGoesOnFileIsTwoNumbersWhateverTheOwnerWrote(t *testing.T) {
	for _, written := range []string{"9/27", "09/2027", "0927", "September 2027"} {
		v := vaultUnder(t)
		if _, err := v.Put(KindCard, "", map[string]string{
			"number": cardNumber, "expiry": written,
		}); err != nil {
			t.Fatalf("%q: %v", written, err)
		}
		fields, found, err := v.Store.VaultFields(KindCard, "0042")
		if err != nil || !found {
			t.Fatalf("%q: the card is not on file: %v", written, err)
		}
		if fields[ExpiryMonthField] != "9" || fields[ExpiryYearField] != "2027" {
			t.Errorf("%q went on file as month %q and year %q",
				written, fields[ExpiryMonthField], fields[ExpiryYearField])
		}
		if held, still := fields[ExpiryField]; still {
			t.Errorf("%q left a written form on file as well: %q", written, held)
		}
	}
}

func TestAnExpiryTheOwnerCannotWriteAsAMonthAndAYearIsRefused(t *testing.T) {
	v := vaultUnder(t)
	_, err := v.Put(KindCard, "", map[string]string{
		"number": cardNumber, "expiry": "sometime next year",
	})
	if err == nil {
		t.Fatal("anything at all went on file as an expiry")
	}
	if !strings.Contains(err.Error(), "month") {
		t.Errorf("the owner is not told what to write: %v", err)
	}
}

func TestACardWrittenBeforeThisChangeIsStillReadWithoutAnyRepair(t *testing.T) {
	v := vaultUnder(t)
	if _, err := v.Store.SetVaultItem(KindCard, "0042", map[string]string{
		"number": cardNumber, "expiry": "09/27", "brand": "Visa",
	}); err != nil {
		t.Fatal(err)
	}

	expiry, on := v.Expiry("0042")
	if !on {
		t.Fatal("a card written as one string has no expiry to read")
	}
	if expiry != (Expiry{Month: 9, Year: 2027}) {
		t.Errorf("the old row reads as %d/%d", expiry.Month, expiry.Year)
	}
	if value, held := v.Value(KindCard, "0042", ExpiryField); !held || value != "09/27" {
		t.Errorf("the old row shows as %q, held %v", value, held)
	}
	if !v.Has(KindCard, "0042", ExpiryField) {
		t.Error("the owner would be asked again for an expiry already on file")
	}
	views, err := v.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 1 || !strings.Contains(views[0].Line, "exp 09/27") {
		t.Errorf("the list line for the old row is %q", views[0].Line)
	}
}

func TestTheNextWriteOfAnOldCardLeavesOnlyTheTwoNumbers(t *testing.T) {
	v := vaultUnder(t)
	if _, err := v.Store.SetVaultItem(KindCard, "0042", map[string]string{
		"number": cardNumber, "expiry": "09/27",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Put(KindCard, "0042", map[string]string{"expiry": "10/2029"}); err != nil {
		t.Fatal(err)
	}
	fields, _, err := v.Store.VaultFields(KindCard, "0042")
	if err != nil {
		t.Fatal(err)
	}
	if _, still := fields[ExpiryField]; still {
		t.Errorf("the written form outlived the write: %v", fields)
	}
	if fields[ExpiryMonthField] != "10" || fields[ExpiryYearField] != "2029" {
		t.Errorf("the new expiry is month %q year %q",
			fields[ExpiryMonthField], fields[ExpiryYearField])
	}
}

func TestWritingAnEmptyExpiryLeavesWhatIsAlreadyOnFile(t *testing.T) {
	v := vaultUnder(t)
	if _, err := v.Put(KindCard, "", map[string]string{
		"number": cardNumber, "expiry": "09/27",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Put(KindCard, "0042", map[string]string{
		"expiry": "", "brand": "Visa",
	}); err != nil {
		t.Fatal(err)
	}
	expiry, on := v.Expiry("0042")
	if !on || expiry != (Expiry{Month: 9, Year: 2027}) {
		t.Errorf("an empty box in the form erased the expiry: %+v, on %v", expiry, on)
	}
}

func TestACardWithNoExpiryAtAllHasNothingToRead(t *testing.T) {
	v := vaultUnder(t)
	if _, err := v.Put(KindCard, "", map[string]string{"number": cardNumber}); err != nil {
		t.Fatal(err)
	}
	if _, on := v.Expiry("0042"); on {
		t.Error("a card with no expiry read one anyway")
	}
	if v.Has(KindCard, "0042", ExpiryField) {
		t.Error("a card with no expiry says it holds one")
	}
	_, missing := v.Split(KindCard, "0042", []string{ExpiryField})
	if len(missing) != 1 || missing[0] != ExpiryField {
		t.Errorf("the owner would not be asked for the expiry: missing %v", missing)
	}
}
