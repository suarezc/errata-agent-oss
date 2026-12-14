package access

import (
	"encoding/json"
	"testing"

	"errata-agent/internal/prompts/parse"
	"errata-agent/internal/store"
)

func declaration(t *testing.T, kind string, needs ...parse.Need) store.Event {
	t.Helper()
	payload, err := json.Marshal(Of(needs))
	if err != nil {
		t.Fatal(err)
	}
	return store.Event{Type: kind, Payload: payload}
}

func TestWhatATaskReachedForIsEveryRowOnItsRecord(t *testing.T) {
	events := []store.Event{
		declaration(t, EventPlan,
			parse.Need{Domain: "hostelworld.com", Class: parse.AccessRead, Resource: "the room"},
			parse.Need{Domain: "hostelworld.com", Class: parse.AccessWrite, Resource: "the form"}),
		{Type: "step.began"},
		declaration(t, EventDerived,
			parse.Need{Domain: "hostelworld.com", Class: parse.AccessRead, Resource: "again"},
			parse.Need{Domain: "hostelworld.com", Class: parse.AccessPay, Resource: "the booking"}),
	}
	declared := Declared(events)
	if len(declared) != 3 {
		t.Fatalf("declared %d rows: %+v", len(declared), declared)
	}
	if declared[2].Class != parse.AccessPay {
		t.Errorf("the derived row is %+v", declared[2])
	}
}

func TestWhatOneGrantCovers(t *testing.T) {
	needs := []parse.Need{
		{Domain: "hostelworld.com", Class: parse.AccessPay, Resource: "the booking"},
		{Domain: "accounts.google.com", Class: parse.AccessPay, Resource: "the subscription"},
		{Domain: parse.AccessWeb, Class: parse.AccessPay, Resource: "somewhere"},
		{Domain: "resy.com", Class: parse.AccessRead, Resource: "the table"},
	}
	for _, want := range []struct {
		host  string
		pays  bool
		about string
	}{
		{"hostelworld.com", true, "the host it was declared on"},
		{"www.hostelworld.com", true, "the same host, spelled with www."},
		{"HostelWorld.com", true, "the same host, shouted"},
		{"gmail.com", true, "another host of the same account family"},
		{"secure.hostelworld.com", false, "a subdomain is a site of its own"},
		{"stripe.com", false, "the payment provider the merchant embeds"},
		{"resy.com", false, "a site declared, but not for money"},
		{"", false, "a page that would not say where it was"},
	} {
		if got := Covers(needs, parse.AccessPay, want.host); got != want.pays {
			t.Errorf("%q (%s) is covered = %v", want.host, want.about, got)
		}
	}

	if Covers(needs, parse.AccessPay, parse.AccessWeb) {
		t.Error("a `web` need covers a card")
	}
	if got := Hosts(needs, parse.AccessPay); len(got) != 3 || got[0] != "hostelworld.com" {
		t.Errorf("the pay hosts are %v", got)
	}
}

func TestTheHostOfAPage(t *testing.T) {
	for address, want := range map[string]string{
		"https://www.hostelworld.com/pwa/checkout?a=1": "hostelworld.com",
		"https://hostelworld.example:8443/checkout":    "hostelworld.example",
		"http://Localhost/x":                           "localhost",
		"not a url":                                    "",
		"":                                             "",
	} {
		if got := HostOf(address); got != want {
			t.Errorf("the host of %q is %q, not %q", address, got, want)
		}
	}
}
