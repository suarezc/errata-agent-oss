package owner

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/store"
)

func opened(t *testing.T) *store.Store {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func stored(t *testing.T, db *store.Store) (oneCode, bool) {
	t.Helper()
	value, found, err := db.Setting(SettingCode)
	if err != nil {
		t.Fatal(err)
	}
	if !found || strings.TrimSpace(value) == "" {
		return oneCode{}, false
	}
	var one oneCode
	if err := json.Unmarshal([]byte(value), &one); err != nil {
		t.Fatal(err)
	}
	return one, true
}

func TestACodeIsStoredAsItsHashAndSpentOnce(t *testing.T) {
	db := opened(t)
	code, expires, err := MintCode(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(code) != CodeDigits || TypedCode(code) != code {
		t.Fatalf("the code is %q", code)
	}

	row, found := stored(t, db)
	if !found || row.Hash != hashCode(code) {
		t.Fatalf("the row is %+v", row)
	}
	if strings.Contains(row.Hash, code) {
		t.Fatal("the code is in the row")
	}
	if got := time.Until(expires); got > CodeWindow+time.Minute || got < CodeWindow-time.Minute {
		t.Errorf("the window is %s, want %s", got, CodeWindow)
	}

	events, err := db.EventsOfType(EventCodeMinted, 10)
	if err != nil || len(events) != 1 {
		t.Fatalf("%s = %+v (%v)", EventCodeMinted, events, err)
	}
	payload := string(events[0].Payload)
	if strings.Contains(payload, code) || strings.Contains(payload, hashCode(code)) {
		t.Fatalf("the event carries the code: %s", payload)
	}
	if !strings.Contains(payload, "expires") {
		t.Errorf("the event does not say when it runs out: %s", payload)
	}

	if !SpendCode(db, code) {
		t.Fatal("the code would not spend")
	}
	if _, found := stored(t, db); found {
		t.Error("the code is still on file after being spent")
	}
	if SpendCode(db, code) {
		t.Error("the same code spent twice")
	}
	used, err := db.EventsOfType(EventCodeUsed, 10)
	if err != nil || len(used) != 1 {
		t.Fatalf("%s = %+v (%v)", EventCodeUsed, used, err)
	}
	if strings.Contains(string(used[0].Payload), code) {
		t.Errorf("the record of the use carries the code: %s", used[0].Payload)
	}
}

func TestOneCodeAtATime(t *testing.T) {
	db := opened(t)
	first, _, err := MintCode(db)
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := MintCode(db)
	if err != nil {
		t.Fatal(err)
	}
	if first == second {
		t.Fatal("two asks drew the same code")
	}
	if SpendCode(db, first) {
		t.Error("the first code survived the second")
	}
	if !SpendCode(db, second) {
		t.Error("the second code would not spend")
	}
}

func TestTheCodeWindowAndTheWrongCode(t *testing.T) {
	db := opened(t)
	minted := time.Now()
	code, _, err := MintCodeAt(db, minted)
	if err != nil {
		t.Fatal(err)
	}
	if SpendCodeAt(db, code, minted.Add(CodeWindow+time.Second)) {
		t.Fatal("a code out of time spent")
	}
	if _, found := stored(t, db); found {
		t.Error("a code out of time is still on file")
	}

	again, _, err := MintCodeAt(db, minted)
	if err != nil {
		t.Fatal(err)
	}
	wrong, err := NewCode()
	if err != nil {
		t.Fatal(err)
	}
	if wrong != again && SpendCodeAt(db, wrong, minted) {
		t.Fatal("a code nobody minted spent")
	}
	if SpendCodeAt(db, "", minted) {
		t.Error("an empty code spent")
	}
	if !SpendCodeAt(db, again, minted.Add(CodeWindow-time.Minute)) {
		t.Error("the code was not live a minute before its end")
	}
}

func TestACodeIsReadWithItsSpacesTakenOut(t *testing.T) {
	db := opened(t)
	code, _, err := MintCode(db)
	if err != nil {
		t.Fatal(err)
	}
	typed := code[:4] + " " + code[4:]
	if !SpendCode(db, typed) {
		t.Errorf("%q would not spend against %q", typed, code)
	}
}

func TestTheOwnersAddressCarriesNoKey(t *testing.T) {
	db := opened(t)
	key, err := Key(db)
	if err != nil {
		t.Fatal(err)
	}
	address := URL(db)
	if !strings.HasSuffix(address, Path) {
		t.Fatalf("the address is %q", address)
	}
	if strings.Contains(address, key) {
		t.Errorf("the address carries the owner's secret: %q", address)
	}
	if want := address + VaultPart; VaultURL(db) != want {
		t.Errorf("the vault address is %q, want %q", VaultURL(db), want)
	}
	for _, mine := range []string{Path, Path + "/vault", Path + "/tasks/t1"} {
		if !Owns(mine) {
			t.Errorf("%q is not the owner's", mine)
		}
	}
	for _, theirs := range []string{"/owner", "/o-other", "/home/abc", "/"} {
		if Owns(theirs) {
			t.Errorf("%q was taken for the owner's", theirs)
		}
	}
}

func TestWrongTriesSpendTheCode(t *testing.T) {
	db := opened(t)
	minted := time.Now()
	code, _, err := MintCodeAt(db, minted)
	if err != nil {
		t.Fatal(err)
	}
	wrong := "0" + code[1:]
	if wrong == code {
		wrong = "1" + code[1:]
	}
	for try := 1; try < CodeTries; try++ {
		SpendCodeAt(db, wrong, minted)
		if _, found := stored(t, db); !found {
			t.Fatalf("the code was spent after %d wrong tries", try)
		}
	}
	SpendCodeAt(db, wrong, minted)
	if SpendCodeAt(db, code, minted) {
		t.Errorf("the right code spent after %d wrong tries", CodeTries)
	}
}
