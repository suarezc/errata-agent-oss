package store

import "testing"

func TestALoginFromBeforeNamesIsNamedBySiteAndUsername(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	with, err := s.SetNamedAccount("x", "wanderlog.com", "agent@errata.example", "pw-1")
	if err != nil {
		t.Fatal(err)
	}
	bare, err := s.SetNamedAccount("y", "uber.com", "", "pw-2")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.Exec(`UPDATE accounts SET name = ''`); err != nil {
		t.Fatal(err)
	}
	if err := s.nameAccounts(); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{
		with.ID: "wanderlog.com (agent@errata.example)", bare.ID: "uber.com",
	} {
		login, found, err := s.NamedLogin(want)
		if err != nil || !found || login.ID != id {
			t.Errorf("%s: %+v, %v, %v", want, login, found, err)
		}
	}
}

func TestALoginIsFoundByItsIDAsWellAsItsName(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	account, err := s.SetNamedAccount("wanderlog.com (agent login)", "wanderlog.com",
		"agent@errata.example", "pw")
	if err != nil {
		t.Fatal(err)
	}
	login, found, err := s.NamedLogin(account.ID)
	if err != nil || !found || login.Name != "wanderlog.com (agent login)" {
		t.Errorf("%+v, %v, %v", login, found, err)
	}
	if _, found, _ := s.NamedLogin("nobody"); found {
		t.Error("a name nobody holds was found")
	}
}

func TestASiteIsReadTheSameWhetherItComesAsAHostOrAURL(t *testing.T) {
	for raw, want := range map[string][2]string{
		"accounts.google.com":                             {"accounts.google.com", "google.com"},
		"https://accounts.google.com":                     {"accounts.google.com", "google.com"},
		"https://www.Accounts.Google.com:443/v3/signin?x": {"accounts.google.com", "google.com"},
		"console.cloud.google.com/apis/credentials":       {"console.cloud.google.com", "google.com"},
		"www.bbc.co.uk":                                   {"bbc.co.uk", "bbc.co.uk"},
		"login.twilio.com.":                               {"login.twilio.com", "twilio.com"},
		"127.0.0.1:3949":                                  {"127.0.0.1", "127.0.0.1"},
	} {
		if host, site := SiteHost(raw), LoginSite(raw); host != want[0] || site != want[1] {
			t.Errorf("%q reads as host %q, site %q; want %v", raw, host, site, want)
		}
	}
}

func TestALoginStoredUnderAURLIsStoredByItsHost(t *testing.T) {
	db := accountStore(t)
	login, err := db.SetNamedAccount("google.com (alex@errata.example)",
		"https://accounts.google.com", "alex@errata.example", "pw")
	if err != nil {
		t.Fatal(err)
	}
	if login.Host != "accounts.google.com" {
		t.Errorf("the login's site is %q", login.Host)
	}
}

func TestOpeningRewritesEachSiteAsItsHost(t *testing.T) {
	s := accountStore(t)
	google, err := s.SetNamedAccount("y", "accounts.google.com", "alex@errata.example", "pw")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.q.Exec(`UPDATE accounts SET host = 'https://accounts.google.com/signin'
		WHERE id = ?`, google.ID); err != nil {
		t.Fatal(err)
	}
	if err := s.nameAccounts(); err != nil {
		t.Fatal(err)
	}
	if login, _, _ := s.NamedLogin(google.ID); login.Host != "accounts.google.com" {
		t.Errorf("the site was left as %q", login.Host)
	}
}
