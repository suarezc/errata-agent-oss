package vault

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/store"
)

const (
	cardNumber  = "4111111111110042"
	cardCVV     = "462"
	phoneNumber = "+15551235451"
)

func vaultUnder(t *testing.T) *Vault {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return New(db)
}

func TestWhatIsPutInComesBackMasked(t *testing.T) {
	v := vaultUnder(t)
	if _, err := v.Put(KindCard, "", map[string]string{
		"number": cardNumber, "expiry": "09/28", "name": "Alex Rivera",
		"brand": "Visa", "billing_zip": "11215",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Put(KindPhone, "mobile", map[string]string{
		"number": phoneNumber,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := v.Put(KindAddress, "home", map[string]string{
		"line1": "29 Park Place", "city": "Brooklyn", "region": "NY",
		"postal": "11215", "country": "US",
	}); err != nil {
		t.Fatal(err)
	}

	views, err := v.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(views) != 3 {
		t.Fatalf("three things went in and %d came out: %+v", len(views), views)
	}
	encoded, err := json.Marshal(views)
	if err != nil {
		t.Fatal(err)
	}

	for _, secret := range []string{cardNumber, phoneNumber} {
		if strings.Contains(string(encoded), secret) {
			t.Errorf("the masked list carries %q: %s", secret, encoded)
		}
	}
	card := viewNamed(t, views, KindCard, "0042")
	if card.Line != "0042 (Visa, exp 09/28)" {
		t.Errorf("the card's line is %q", card.Line)
	}
	if got := fieldNamed(t, card, "number").Value; got != "•••• 0042" {
		t.Errorf("the card number reads %q", got)
	}

	if got := fieldNamed(t, card, "expiry").Value; got != "09/28" {
		t.Errorf("the expiry reads %q", got)
	}
	phone := viewNamed(t, views, KindPhone, "mobile")
	if got := fieldNamed(t, phone, "number").Value; got != "+1 ••• ••• 5451" {
		t.Errorf("the phone number reads %q", got)
	}

	address := viewNamed(t, views, KindAddress, "home")
	if got := fieldNamed(t, address, "line1").Value; got != "29 Park Place" {
		t.Errorf("the address line reads %q", got)
	}
}

func TestACardIsAddressedByTheLastFourOfItsNumber(t *testing.T) {
	v := vaultUnder(t)
	item, err := v.Put(KindCard, "the blue one", map[string]string{"number": cardNumber})
	if err != nil {
		t.Fatal(err)
	}
	if item.Name != "0042" {
		t.Fatalf("the card is on file as %q", item.Name)
	}
}

func TestTheSecurityCodeIsStoredAndReadsBackAsNothing(t *testing.T) {
	v := vaultUnder(t)
	if _, err := v.Put(KindCard, "", map[string]string{
		"number": cardNumber, "expiry": "09/28", "brand": "Visa", "cvv": cardCVV,
	}); err != nil {
		t.Fatal(err)
	}
	fields, found, err := v.Store.VaultFields(KindCard, "0042")
	if err != nil || !found {
		t.Fatalf("the card is not on file: %v %v", found, err)
	}
	if fields["cvv"] != cardCVV {
		t.Fatalf("the row does not hold the code: %v", sorted(fields))
	}
	if !Stored(KindCard, "cvv") {
		t.Error("the code is not a field the owner may file")
	}

	views, err := v.List()
	if err != nil {
		t.Fatal(err)
	}
	card := viewNamed(t, views, KindCard, "0042")
	if got := fieldNamed(t, card, "cvv").Value; got != "•••" {
		t.Errorf("the security code reads %q", got)
	}

	encoded, err := json.Marshal(views)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{string(encoded), v.Tell()} {
		if strings.Contains(text, cardCVV) {
			t.Errorf("a masked reading carries the code: %s", text)
		}
	}

	got, ok := v.Value(KindCard, "0042", "cvv")
	if !ok || got != cardCVV {
		t.Fatalf("the vault did not read back the stored code: %q %v", got, ok)
	}

	if got, ok := v.Value(KindCard, "0042", "cvv"); !ok || got != cardCVV {
		t.Fatalf("the stored code did not read back twice: %q %v", got, ok)
	}
	if !v.Has(KindCard, "0042", "cvv") {
		t.Error("Has says the card carries no code")
	}
}

func TestASecurityCodeIsThreeOrFourDigits(t *testing.T) {
	v := vaultUnder(t)
	for _, bad := range []string{"12", "12345", "46a", cardNumber, "4 62"} {
		if _, err := v.Put(KindCard, "", map[string]string{
			"number": cardNumber, "cvv": bad,
		}); err == nil {
			t.Errorf("%q was filed as a security code", bad)
		} else if strings.Contains(err.Error(), bad) {
			t.Errorf("the refusal says what was typed: %s", err)
		}
	}
	if _, found, _ := v.Store.VaultFields(KindCard, "0042"); found {
		t.Error("a refused card was written anyway")
	}

	if _, err := v.Put(KindCard, "", map[string]string{"number": cardNumber}); err != nil {
		t.Fatal(err)
	}
	if v.Has(KindCard, "0042", "cvv") {
		t.Error("a card with no code has one")
	}
}

func TestTheLoginsAreInTheListAndAreReadOnly(t *testing.T) {
	v := vaultUnder(t)
	if _, err := v.Store.SetNamedAccount("hostelworld.com (alex@errata.example)", "hostelworld.com",
		"alex@errata.example",
		"hunter2!correct-horse"); err != nil {
		t.Fatal(err)
	}
	views, err := v.List()
	if err != nil {
		t.Fatal(err)
	}
	login := viewNamed(t, views, KindLogin, "hostelworld.com (alex@errata.example)")
	if !login.ReadOnly {
		t.Error("a login is editable from the vault, and it is not")
	}
	encoded, _ := json.Marshal(views)
	if strings.Contains(string(encoded), "hunter2") {
		t.Errorf("the list read the password: %s", encoded)
	}

	if _, err := v.Put(KindLogin, "x.com", map[string]string{"password": "p"}); err == nil {
		t.Error("the vault wrote a login into vault_items")
	}
}

func TestTheWorkerIsToldWhatIsThereAndNeverWhatItSays(t *testing.T) {
	v := vaultUnder(t)
	mustPut(t, v, KindCard, "", map[string]string{
		"number": cardNumber, "brand": "Visa", "expiry": "09/28"})
	mustPut(t, v, KindAddress, "home", map[string]string{"city": "Brooklyn"})
	mustPut(t, v, KindPhone, "mobile", map[string]string{"number": phoneNumber})

	told := v.Tell()
	for _, want := range []string{
		"card 0042 (Visa, exp 09/28)", `address "home" (Brooklyn)`,
		`phone "mobile" +1 ••• ••• 5451`,
	} {
		if !strings.Contains(told, want) {
			t.Errorf("the worker is not told %q:\n%s", want, told)
		}
	}
	for _, instruction := range []string{"vault_fill", "request_from_owner", "Ask", "ask for"} {
		if strings.Contains(told, instruction) {
			t.Errorf("the list tells the model what to do (%q):\n%s", instruction, told)
		}
	}
	for _, secret := range []string{cardNumber, phoneNumber} {
		if strings.Contains(told, secret) {
			t.Errorf("the worker is told %q:\n%s", secret, told)
		}
	}
}

func TestACodeGivenAtALinkGoesOnFileAndReadsBackAsOftenAsAsked(t *testing.T) {
	v := vaultUnder(t)
	request := mustAsk(t, v, Ask{
		Kind: KindCard, Name: "0042", Fields: []string{"cvv"},
		Why: "the checkout wants it", TaskID: "t1", StepID: "s1",
	})
	if _, _, err := v.Answer(keyOf(request), map[string]string{"cvv": cardCVV}); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		got, found := v.Value(KindCard, "0042", "cvv")
		if !found || got != cardCVV {
			t.Fatalf("the vault did not read back the code: %q %v", got, found)
		}
	}
	fields, held, err := v.Store.VaultFields(KindCard, "0042")
	if err != nil || !held {
		t.Fatalf("the code the owner gave is not on file: %v %v", held, err)
	}
	if fields["cvv"] != cardCVV {
		t.Fatalf("the row does not hold the code: %v", sorted(fields))
	}
}

func TestATimedOutLinkIsGoneAndWhatItAlreadyFiledStays(t *testing.T) {
	v := vaultUnder(t)
	clock := time.Date(2026, 9, 5, 12, 0, 0, 0, time.UTC)
	v.Now = func() time.Time { return clock }
	request := mustAsk(t, v, Ask{
		Kind: KindCard, Name: "0042", Fields: []string{"cvv"}, StepID: "s1",
	})
	key := keyOf(request)
	if _, _, err := v.Answer(key, map[string]string{"cvv": cardCVV}); err != nil {
		t.Fatal(err)
	}
	clock = clock.Add(Window + time.Second)
	if _, found := v.ByKey(key); found {
		t.Fatal("an expired key still opens the page")
	}
	if got, found := v.Value(KindCard, "0042", "cvv"); !found || got != cardCVV {
		t.Fatalf("the link expiring took the filed code with it: %q %v", got, found)
	}
}

func TestAnAnsweredLinkCannotBeAnsweredTwice(t *testing.T) {
	v := vaultUnder(t)
	request := mustAsk(t, v, Ask{
		Kind: KindCard, Name: "0042", Fields: []string{"cvv"}, StepID: "s1",
	})
	key := keyOf(request)
	if _, _, err := v.Answer(key, map[string]string{"cvv": cardCVV}); err != nil {
		t.Fatal(err)
	}
	if _, found := v.ByKey(key); found {
		t.Fatal("a spent key still opens the page")
	}
	if _, _, err := v.Answer(key, map[string]string{"cvv": "999"}); err == nil {
		t.Fatal("a spent key was answered a second time")
	}
}

func TestAWrongKeyIsNothing(t *testing.T) {
	v := vaultUnder(t)
	mustAsk(t, v, Ask{Kind: KindCard, Name: "0042", Fields: []string{"cvv"}, StepID: "s1"})
	if _, found := v.ByKey(strings.Repeat("a", 32)); found {
		t.Fatal("a wrong key opened a request")
	}
	if _, found := v.ByKey(""); found {
		t.Fatal("an empty key opened a request")
	}
}

func TestASecondAskFromTheSameStepRewritesTheFirstLink(t *testing.T) {
	v := vaultUnder(t)
	first := mustAsk(t, v, Ask{Kind: KindLogin, Name: "accounts.google.com (alex@errata.example)",
		Site: "accounts.google.com", Fields: []string{"username", "password"}, StepID: "s1"})
	second := mustAsk(t, v, Ask{Kind: KindLogin, Name: "accounts.google.com (alex@errata.example)",
		Site: "accounts.google.com", Username: "alex@errata.example",
		Fields: []string{"password"}, StepID: "s1", Why: "only the password"})
	if first.ID != second.ID || keyOf(first) != keyOf(second) {
		t.Fatalf("two links for one step: %s and %s", first.ID, second.ID)
	}
	if strings.Join(second.Fields, ",") != "password" || second.Username != "alex@errata.example" {
		t.Fatalf("the link asks for %v with username %q", second.Fields, second.Username)
	}
	if second.Why != "only the password" {
		t.Fatalf("the reason is %q", second.Why)
	}
}

func TestARequestSaysNothingItIsHolding(t *testing.T) {
	v := vaultUnder(t)
	request := mustAsk(t, v, Ask{
		Kind: KindCard, Name: "0042", Fields: []string{"cvv"},
		Why: "the checkout wants it", TaskID: "t1", StepID: "s1"})
	key := keyOf(request)
	if _, _, err := v.Answer(key, map[string]string{"cvv": cardCVV}); err != nil {
		t.Fatal(err)
	}
	printed := []string{
		fmt.Sprintf("%v", request), fmt.Sprintf("%+v", request),
		fmt.Sprint(request), request.String(),
	}
	encoded, err := json.Marshal(request)
	if err != nil {
		t.Fatal(err)
	}
	printed = append(printed, string(encoded))
	// The id is random and the times have nanoseconds, so either can hold the
	// code's three digits by chance.
	chance := strings.NewReplacer(request.ID, "",
		request.Created.Format(time.RFC3339Nano), "",
		request.Expires.Format(time.RFC3339Nano), "")
	for _, line := range printed {
		if strings.Contains(chance.Replace(line), cardCVV) || strings.Contains(line, key) {
			t.Errorf("a printed request carries what it holds: %s", line)
		}
		if !strings.Contains(line, "s1") {
			t.Errorf("a printed request does not say which step it is for: %s", line)
		}
	}
}

func TestAnAskHasToNameSomethingTheOwnerCanGive(t *testing.T) {
	v := vaultUnder(t)
	if _, err := v.Request(Ask{Kind: "passport", Fields: []string{"number"}}); err == nil {
		t.Error("the owner was asked for a kind of thing that does not exist")
	}
	if _, err := v.Request(Ask{Kind: KindCard, Fields: []string{"mother's maiden name"}}); err == nil {
		t.Error("the owner was asked for a field that does not exist")
	}
	if _, err := v.Request(Ask{Kind: KindCard}); err == nil {
		t.Error("the owner was asked for nothing in particular")
	}
}

func TestAnAskNamingAFieldWithNoLabelIsRefusedWhole(t *testing.T) {
	v := vaultUnder(t)
	_, err := v.Request(Ask{
		Kind: KindCard, Name: "0042", Fields: []string{"cvv", "pin", "mother"},
		StepID: "s1",
	})
	if err == nil {
		t.Fatal("an ask naming two fields this build cannot render opened a page")
	}
	for _, want := range []string{`"pin"`, `"mother"`, "cvv", "billing_zip"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %s: %s", want, err)
		}
	}
	if _, waiting := v.Waiting("s1"); waiting {
		t.Error("a refused ask left a request open")
	}
}

func TestASecondAskNamingAnUnknownFieldLeavesTheOpenOneAlone(t *testing.T) {
	v := vaultUnder(t)
	open := mustAsk(t, v, Ask{
		Kind: KindCard, Name: "0042", Fields: []string{"cvv"}, StepID: "s1",
	})
	if _, err := v.Request(Ask{
		Kind: KindCard, Name: "0042", Fields: []string{"expiry", "pin"}, StepID: "s1",
	}); err == nil {
		t.Fatal("the second ask took a field this build cannot render")
	}
	if got := strings.Join(open.Fields, "+"); got != "cvv" {
		t.Errorf("the open request's fields changed under a refused ask: %s", got)
	}
}

func TestTheOwnersFormRefusesAFieldWithNoLabel(t *testing.T) {
	v := vaultUnder(t)
	_, err := v.Put(KindCard, "", map[string]string{
		"number": cardNumber, "pin": "1234",
	})
	if err == nil {
		t.Fatal("a field with no label was dropped and the rest was filed")
	}
	for _, want := range []string{`"pin"`, "number", "expiry"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %s: %s", want, err)
		}
	}
	if strings.Contains(err.Error(), "1234") {
		t.Errorf("the refusal says what was typed: %s", err)
	}
	if _, found, _ := v.Store.VaultFields(KindCard, "0042"); found {
		t.Error("a refused card was written anyway")
	}
}

func TestCountsAreCountsOnly(t *testing.T) {
	v := vaultUnder(t)
	mustPut(t, v, KindCard, "", map[string]string{"number": cardNumber})
	mustPut(t, v, KindAddress, "home", map[string]string{"city": "Brooklyn"})
	counts := v.Counts()
	if counts[KindCard] != 1 || counts[KindAddress] != 1 {
		t.Fatalf("the counts are %v", counts)
	}
}

func TestForgettingTakesTheRowAndItsValues(t *testing.T) {
	v := vaultUnder(t)
	item := mustPut(t, v, KindCard, "", map[string]string{"number": cardNumber})
	if _, err := v.Forget(item.ID); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := v.Store.VaultFields(KindCard, "0042"); found {
		t.Fatal("the card is still on file")
	}
}

func mustPut(t *testing.T, v *Vault, kind, name string, fields map[string]string) store.VaultItem {
	t.Helper()
	item, err := v.Put(kind, name, fields)
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func mustAsk(t *testing.T, v *Vault, in Ask) *Request {
	t.Helper()
	request, err := v.Request(in)
	if err != nil {
		t.Fatal(err)
	}
	return request
}

func keyOf(r *Request) string { return r.key }

func viewNamed(t *testing.T, views []View, kind, name string) View {
	t.Helper()
	for _, view := range views {
		if view.Kind == kind && view.Name == name {
			return view
		}
	}
	t.Fatalf("no %s named %q in %+v", kind, name, views)
	return View{}
}

func fieldNamed(t *testing.T, view View, name string) Field {
	t.Helper()
	for _, field := range view.Fields {
		if field.Name == name {
			return field
		}
	}
	t.Fatalf("no field %q on %+v", name, view)
	return Field{}
}

func TestALoginGivenAtALinkLandsInTheAccounts(t *testing.T) {
	v := vaultUnder(t)
	request, err := v.Request(Ask{Kind: KindLogin, Name: "rush.telecharge.com (Alex)",
		Site: "rush.telecharge.com", Fields: []string{"username", "password"}, StepID: "step-1"})
	if err != nil {
		t.Fatal(err)
	}
	answered, given, err := v.Answer(request.Link("")[len("/vault/ask/"):],
		map[string]string{"username": "alex@example.com", "password": "hunter2!x"})
	if err != nil {
		t.Fatalf("the login did not land: %v", err)
	}
	if len(given) != 2 || answered.ID != request.ID {
		t.Fatalf("given = %v", given)
	}
	accounts, err := v.Store.ListAccounts()
	if err != nil {
		t.Fatal(err)
	}
	if len(accounts) != 1 || accounts[0].Host != "rush.telecharge.com" ||
		accounts[0].Name != "rush.telecharge.com (Alex)" ||
		accounts[0].Username != "alex@example.com" {
		t.Fatalf("accounts = %+v", accounts)
	}
}

func TestALoginAskNeedsANameAndASiteAndTheOwnerIsNeverAskedTheSite(t *testing.T) {
	v := vaultUnder(t)
	for what, ask := range map[string]Ask{
		"no name":        {Kind: KindLogin, Site: "nowhere.example", Fields: []string{"password"}},
		"no site":        {Kind: KindLogin, Name: "nowhere.example (Alex)", Fields: []string{"password"}},
		"the site asked": {Kind: KindLogin, Name: "nowhere.example (Alex)", Site: "nowhere.example", Fields: []string{"host", "password"}},
	} {
		ask.StepID = "step-1"
		if _, err := v.Request(ask); err == nil {
			t.Errorf("%s: the ask was minted", what)
		}
	}
}

func TestAFailedSaveLeavesTheLinkStanding(t *testing.T) {
	v := vaultUnder(t)
	request, err := v.Request(Ask{Kind: KindLogin, Name: "nowhere.example (Alex)",
		Site: "nowhere.example", Fields: []string{"username", "password"}, StepID: "step-1"})
	if err != nil {
		t.Fatal(err)
	}

	if _, _, err := v.Answer(request.key,
		map[string]string{"username": "alex", "password": "  "}); err == nil {
		t.Fatal("a login with no password went on file")
	}
	if _, found := v.ByKey(request.key); !found {
		t.Fatal("the failed save spent the link")
	}
	if _, _, err := v.Answer(request.key,
		map[string]string{"username": "alex", "password": "pw!pw"}); err != nil {
		t.Fatalf("the retry did not land: %v", err)
	}
	if _, found := v.ByKey(request.key); found {
		t.Fatal("the successful save did not spend the link")
	}
}

func TestTwoLoginsOnOneSiteAreTwoEntriesByName(t *testing.T) {
	v := vaultUnder(t)
	for _, ask := range []struct{ name, user string }{
		{"wanderlog.com (agent login)", "agent@errata.example"},
		{"wanderlog.com (Alex)", "alex@example.com"},
	} {
		request, err := v.Request(Ask{Kind: KindLogin, Name: ask.name, Site: "wanderlog.com",
			Fields: []string{"username", "password"}, StepID: "step-" + ask.user})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := v.Answer(request.key,
			map[string]string{"username": ask.user, "password": "pw-" + ask.user}); err != nil {
			t.Fatal(err)
		}
	}
	views, err := v.List()
	if err != nil {
		t.Fatal(err)
	}
	agent := viewNamed(t, views, KindLogin, "wanderlog.com (agent login)")
	owner := viewNamed(t, views, KindLogin, "wanderlog.com (Alex)")
	if fieldNamed(t, agent, "username").Value != "agent@errata.example" ||
		fieldNamed(t, owner, "username").Value != "alex@example.com" {
		t.Errorf("agent = %+v, owner = %+v", agent, owner)
	}
}

func TestALoginAskedForItsPasswordKeepsTheUsernameTheAgentHad(t *testing.T) {
	v := vaultUnder(t)
	for _, c := range []struct {
		name   string
		fields []string
		typed  string
		want   string
	}{
		{"accounts.google.com (alex@errata.example)", []string{"password"}, "",
			"alex@errata.example"},
		{"accounts.google.com (Alex, work)", []string{"username", "password"},
			"alex.work@example.com", "alex.work@example.com"},
	} {
		request, err := v.Request(Ask{Kind: KindLogin, Name: c.name,
			Site: "accounts.google.com", Username: "alex@errata.example",
			Fields: c.fields, StepID: "step-" + c.name})
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(request.Fields, ",") != strings.Join(c.fields, ",") {
			t.Fatalf("the owner is asked for %v", request.Fields)
		}
		values := map[string]string{"password": "pw"}
		if c.typed != "" {
			values["username"] = c.typed
		}
		if _, _, err := v.Answer(request.key, values); err != nil {
			t.Fatal(err)
		}
		login, found, err := v.Store.NamedLogin(c.name)
		if err != nil || !found {
			t.Fatalf("no login named %q: %v", c.name, err)
		}
		if login.Username != c.want || login.Password != "pw" {
			t.Errorf("%s = %+v", c.name, login)
		}
	}
}

func TestAsksOfTwoKindsOnOneStepAreTwoRequests(t *testing.T) {
	v := vaultUnder(t)
	phone, err := v.Request(Ask{Kind: KindPhone, Name: "",
		Fields: []string{"number"}, StepID: "step-1"})
	if err != nil {
		t.Fatal(err)
	}
	login, err := v.Request(Ask{Kind: KindLogin, Name: "nowhere.example",
		Site: "nowhere.example", Fields: []string{"password"}, StepID: "step-1"})
	if err != nil {
		t.Fatal(err)
	}
	if phone.ID == login.ID {
		t.Fatal("a login was merged onto a phone request")
	}
	if len(phone.Fields) != 1 || phone.Fields[0] != "number" {
		t.Fatalf("the phone request grew a stranger's fields: %v", phone.Fields)
	}
}

func TestEverySpellingOfACardsNameIsTheSameKey(t *testing.T) {
	for _, spelling := range []string{
		"0042", "•••• 0042", "•••• •••• 0042", cardNumber, "4111 1111 1111 0042", " 0042 ",
	} {
		if got := Key(KindCard, spelling); got != "0042" {
			t.Errorf("%q keys as %q", spelling, got)
		}
	}
	for _, one := range []struct{ kind, name, want string }{
		{KindCard, "Visa", "Visa"},
		{KindAddress, "home", "home"},
		{KindAddress, " my  home ", "my home"},
		{KindPhone, "mobile", "mobile"},
	} {
		if got := Key(one.kind, one.name); got != one.want {
			t.Errorf("%s %q keys as %q, want %q", one.kind, one.name, got, one.want)
		}
	}
}

func TestACardReadsBackUnderEverySpellingOfItsName(t *testing.T) {
	v := vaultUnder(t)
	mustPut(t, v, KindCard, "", map[string]string{"number": cardNumber, "cvv": cardCVV})
	for _, spelling := range []string{"0042", "•••• 0042", "•••• •••• 0042", cardNumber} {
		if got, found := v.Value(KindCard, spelling, "number"); !found || got != cardNumber {
			t.Errorf("%q did not find the card: %q %v", spelling, got, found)
		}
		if !v.Has(KindCard, spelling, "cvv") {
			t.Errorf("%q did not find the code", spelling)
		}
	}
}

func TestAnAskUnderAMaskedNameFilesOnTheCardAlreadyOnFile(t *testing.T) {
	v := vaultUnder(t)
	mustPut(t, v, KindCard, "", map[string]string{"number": cardNumber, "expiry": "09/28"})
	request := mustAsk(t, v, Ask{
		Kind: KindCard, Name: "•••• 0042", Fields: []string{"cvv"}, StepID: "s1",
	})
	if request.Name != "0042" {
		t.Errorf("the request is against the card named %q", request.Name)
	}
	if _, _, err := v.Answer(keyOf(request), map[string]string{"cvv": cardCVV}); err != nil {
		t.Fatal(err)
	}
	items, err := v.Store.ListVaultItems()
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].Name != "0042" {
		t.Fatalf("the vault holds %d cards: %+v", len(items), items)
	}
	fields, _, _ := v.Store.VaultFields(KindCard, "0042")
	if fields["number"] != cardNumber || fields["cvv"] != cardCVV {
		t.Fatalf("the code did not land on the card already on file: %v", sorted(fields))
	}
}

func TestALoginFillsOnAnotherSiteOnlyWhenTheOwnerSaysYes(t *testing.T) {
	for answer, want := range map[string]string{"yes": "gmail.com", "": ""} {
		v := vaultUnder(t)
		const name = "google.com (alex@errata.example)"
		if _, err := v.Store.SetNamedAccount(name, "accounts.google.com", "alex@errata.example",
			"pw"); err != nil {
			t.Fatal(err)
		}
		request, err := v.Request(Ask{Kind: KindLogin, Name: name,
			Also: "https://www.gmail.com/signin", StepID: "step-1"})
		if err != nil {
			t.Fatal(err)
		}
		if request.Also != "gmail.com" || len(request.Fields) != 0 {
			t.Fatalf("the request = %+v", request)
		}
		_, given, err := v.Answer(request.key, map[string]string{AlsoField: answer})
		if err != nil {
			t.Fatal(err)
		}
		login, _, err := v.Store.NamedLogin(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Join(login.Also, ",") != want || login.Password != "pw" {
			t.Errorf("answer %q: the login = %+v, given %v", answer, login, given)
		}
	}
}

func TestOnlyALoginIsAskedToFillOnAnotherSiteAndOnlyOnARealSite(t *testing.T) {
	v := vaultUnder(t)
	if _, err := v.Request(Ask{Kind: KindCard, Name: "0042", Fields: []string{"cvv"},
		Also: "gmail.com", StepID: "step-1"}); err == nil {
		t.Error("a card was asked to fill on another site")
	}
	if _, err := v.Request(Ask{Kind: KindLogin, Name: "google.com (alex@errata.example)",
		Also: "not a site", StepID: "step-2"}); err == nil {
		t.Error("a login was asked to fill on something that is not a site")
	}
}

func TestAskingALoginOnFileToFillOnAnotherSiteAsksOnlyForTheYes(t *testing.T) {
	v := vaultUnder(t)
	const name = "hostelworld.com (alex@errata.example)"
	if _, err := v.Store.SetNamedAccount(name, "hostelworld.com", "alex@errata.example",
		"pw"); err != nil {
		t.Fatal(err)
	}
	onFile, missing := v.Split(KindLogin, name, []string{"username", "password"})
	if strings.Join(onFile, ",") != "username,password" || len(missing) != 0 {
		t.Fatalf("on file %v, missing %v", onFile, missing)
	}
	request, err := v.Request(Ask{Kind: KindLogin, Name: name, Fields: missing,
		Also: "https://hostelworld-2021-production.eu.auth0.com/u/login", StepID: "step-1"})
	if err != nil {
		t.Fatal(err)
	}
	if request.Also != "hostelworld-2021-production.eu.auth0.com" || len(request.Fields) != 0 {
		t.Fatalf("the request = %+v", request)
	}
	if _, found := v.Value(KindLogin, name, "password"); found {
		t.Error("vault_fill reads a login's password, past the host check a login fills under")
	}
}

func answerNameless(t *testing.T, v *Vault, kind string, values map[string]string) *Request {
	t.Helper()
	fields := []string{}
	for field := range values {
		fields = append(fields, field)
	}
	request := mustAsk(t, v, Ask{Kind: kind, Fields: fields, StepID: "step-" + kind})
	answered, _, err := v.Answer(request.key, values)
	if err != nil {
		t.Fatalf("a new %s with no name could not be saved: %v", kind, err)
	}
	return answered
}

func TestANewAddressWithNoNameGoesOnFileUnderItsFirstLine(t *testing.T) {
	v := vaultUnder(t)
	answered := answerNameless(t, v, KindAddress, map[string]string{
		"line1": "  1 Main   St ", "city": "Springfield", "region": "IL", "postal": "62701",
		"country": "US",
	})
	if answered.Name != "1 Main St" {
		t.Errorf("the answered request names %q, not the first line", answered.Name)
	}
	if got, found := v.Value(KindAddress, "1 Main St", "postal"); !found || got != "62701" {
		t.Errorf("the address is not on file under its first line: %q %v", got, found)
	}
}

func TestANewPhoneWithNoNameGoesOnFileUnderItsLastFour(t *testing.T) {
	v := vaultUnder(t)
	answered := answerNameless(t, v, KindPhone, map[string]string{"number": phoneNumber})
	if answered.Name != "5451" {
		t.Errorf("the answered request names %q, not the last four digits", answered.Name)
	}
	if got, found := v.Value(KindPhone, "5451", "number"); !found || got != phoneNumber {
		t.Errorf("the phone is not on file under its last four: %q %v", got, found)
	}
}

func TestANewCardWithNoNameGoesOnFileUnderItsLastFour(t *testing.T) {
	v := vaultUnder(t)
	answered := answerNameless(t, v, KindCard, map[string]string{
		"number": cardNumber, "expiry": "04/29"})
	if answered.Name != "0042" {
		t.Errorf("the answered request names %q, not the last four digits", answered.Name)
	}
}

func TestANamelessCardAskThatDoesNotAskForTheNumberIsRefused(t *testing.T) {
	v := vaultUnder(t)
	if _, err := v.Request(Ask{Kind: KindCard, Fields: []string{"cvv"}, StepID: "s1"}); err == nil {
		t.Fatal("an ask with no card named and no number was minted")
	}
}

func TestANewAddressNeverLandsOnADifferentOneUnderTheSameLabel(t *testing.T) {
	v := vaultUnder(t)
	if _, err := v.Put(KindAddress, "1 Main St", map[string]string{
		"line1": "1 Main St", "city": "Springfield"}); err != nil {
		t.Fatal(err)
	}
	answered := answerNameless(t, v, KindAddress, map[string]string{
		"line1": "1 Main St", "city": "Shelbyville"})
	if answered.Name != "1 Main St (2)" {
		t.Errorf("the second address is filed under %q", answered.Name)
	}
	if got, _ := v.Value(KindAddress, "1 Main St", "city"); got != "Springfield" {
		t.Errorf("the address on file was overwritten: city %q", got)
	}
	if got, _ := v.Value(KindAddress, "1 Main St (2)", "city"); got != "Shelbyville" {
		t.Errorf("the new address is not on file: city %q", got)
	}
}

func TestTheSameAddressSentAgainFilesOnTheOneAlreadyThere(t *testing.T) {
	v := vaultUnder(t)
	if _, err := v.Put(KindAddress, "1 Main St", map[string]string{
		"line1": "1 Main St", "city": "Springfield"}); err != nil {
		t.Fatal(err)
	}
	answered := answerNameless(t, v, KindAddress, map[string]string{
		"line1": "1  Main St", "city": "springfield", "postal": "62701"})
	if answered.Name != "1 Main St" {
		t.Errorf("the same address went on file again as %q", answered.Name)
	}
	if got, _ := v.Value(KindAddress, "1 Main St", "postal"); got != "62701" {
		t.Errorf("the postal code did not join the address on file: %q", got)
	}
}

func TestASecretGoesOnFileForItsSiteAndReadsBackOnlyThere(t *testing.T) {
	v := vaultUnder(t)
	const name, number = "TSA Known Traveler Number", "TT8842193KX"
	if _, err := v.Request(Ask{Kind: KindSecret, Fields: []string{"value"},
		StepID: "step-0"}); err == nil {
		t.Error("a secret was asked for with no name")
	}
	if _, err := v.Request(Ask{Kind: KindSecret, Name: name, Fields: []string{"value"},
		StepID: "step-0"}); err == nil {
		t.Error("a secret was asked for with no site")
	}
	request, err := v.Request(Ask{Kind: KindSecret, Name: name, Site: "www.united.com",
		Fields: []string{"value"}, StepID: "step-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.Answer(request.key, map[string]string{"value": number}); err != nil {
		t.Fatal(err)
	}
	if _, found := v.Value(KindSecret, name, "value"); found {
		t.Error("Value reads a secret past the site it fills on")
	}
	if !v.Has(KindSecret, name, "value") {
		t.Error("the secret the owner sent is not on file")
	}
	for host, want := range map[string]bool{
		"united.com": true, "mobile.united.com": true, "united.com.example": false,
		"delta.com": false,
	} {
		if value, found := v.ValueOn(KindSecret, name, "value", host); found != want ||
			(want && value != number) {
			t.Errorf("on %s the secret reads %q, %v", host, value, found)
		}
	}

	approve, err := v.Request(Ask{Kind: KindSecret, Name: name,
		Also: "https://www.delta.com/checkin", StepID: "step-2"})
	if err != nil {
		t.Fatal(err)
	}
	if _, given, err := v.Answer(approve.key, map[string]string{AlsoField: "yes"}); err != nil ||
		strings.Join(given, ",") != AlsoField {
		t.Fatalf("the yes = %v, %v", given, err)
	}
	if _, found := v.ValueOn(KindSecret, name, "value", "delta.com"); !found {
		t.Error("the secret does not fill on the host the owner approved")
	}
	if _, found := v.ValueOn(KindSecret, name, "value", "aa.com"); found {
		t.Error("the secret fills on a host nobody approved")
	}
	told := v.Tell()
	if !strings.Contains(told, `secret "`+name+`", fills on united.com, delta.com`) ||
		strings.Contains(told, number) {
		t.Errorf("the worker is told:\n%s", told)
	}
	views, err := v.All()
	if err != nil {
		t.Fatal(err)
	}
	shown := viewNamed(t, views, KindSecret, name)
	if len(shown.Fields) != 1 || shown.Fields[0].Plain != number ||
		strings.Contains(shown.Fields[0].Value, number) {
		t.Errorf("the owner's own page shows the secret as %+v", shown.Fields)
	}
}

func TestOnlyASecretOnFileIsApprovedForAnotherHost(t *testing.T) {
	v := vaultUnder(t)
	request, err := v.Request(Ask{Kind: KindSecret, Name: "Global Entry",
		Also: "delta.com", StepID: "step-1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := v.Answer(request.key, map[string]string{AlsoField: "yes"}); err == nil {
		t.Error("a yes approved a host for a secret that is not on file")
	}
	if items, _ := v.Store.ListVaultItems(); len(items) != 0 {
		t.Errorf("the yes put something on file: %+v", items)
	}
}
