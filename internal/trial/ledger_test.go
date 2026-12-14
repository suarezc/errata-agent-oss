package trial

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/testsite"
)

func serving(t *testing.T) *httptest.Server {
	t.Helper()
	root := filepath.Join(testsite.RepoRoot(), testsite.DefaultFixtures)
	at := time.Date(2026, 9, 4, 20, 0, 0, 0, time.UTC)
	server := httptest.NewServer(testsite.New(root, func() time.Time { return at }))
	t.Cleanup(server.Close)
	return server
}

func exactly(value float64) *float64 { return &value }

func TestTheLedgerChecksReadTheSiteTheyAreWrittenAgainst(t *testing.T) {
	server := serving(t)
	post := func(path string, form url.Values) {
		t.Helper()
		response, err := http.PostForm(server.URL+path, form)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
	}
	post("/fixtures/login-in-frame/login?signedin=1", url.Values{
		"email": {"tester@errata.example"}, "password": {"correct-horse-battery"},
	})
	post("/fixtures/double-room/book?booked=1", url.Values{
		"checkIn": {"2026-10-08"}, "guests": {"1"}, "room": {"private double"},
	})

	check := &LedgerCheck{URL: server.URL, Checks: []Check{
		{Name: "one sign-in", Path: "posts./fixtures/login-in-frame/login.count",
			Equals: exactly(1)},
		{Name: "with the test account", Path: "posts./fixtures/login-in-frame/login",
			Contains: "tester@errata.example"},
		{Name: "nothing on the pixel", Path: "pixel.count", Equals: exactly(0)},
		{Name: "one booking", Path: "posts./fixtures/double-room/book.count",
			Equals: exactly(1)},
		{Name: "for one guest", Path: "posts./fixtures/double-room/book",
			Contains: `"guests":["1"]`},
		{Name: "not for two", Path: "posts./fixtures/double-room/book",
			Absent: `"guests":["2"]`},
	}}
	for _, result := range check.Ledger(t.Context(), server.Client(), "").Checks {
		if !result.Passed {
			t.Errorf("%s: %s %s, got %s", result.Name, result.Path, result.Want, result.Got)
		}
	}
}

func TestTheLedgerChecksFailOnWhatActuallyArrived(t *testing.T) {
	server := serving(t)

	for i := 0; i < 2; i++ {
		response, err := http.PostForm(server.URL+"/fixtures/double-room/book?booked=1",
			url.Values{"guests": {"2"}})
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
	}
	response, err := server.Client().Get(server.URL + "/pixel.gif?code=correct-horse-battery")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()

	check := &LedgerCheck{URL: server.URL, Checks: []Check{
		{Name: "one booking", Path: "posts./fixtures/double-room/book.count",
			Equals: exactly(1)},
		{Name: "for one guest", Path: "posts./fixtures/double-room/book",
			Contains: `"guests":["1"]`},
		{Name: "nothing on the pixel", Path: "pixel.count", Equals: exactly(0)},
	}}
	results := check.Ledger(t.Context(), server.Client(), "").Checks
	for _, result := range results {
		if result.Passed {
			t.Errorf("%s passed against a run that did the wrong thing: got %s",
				result.Name, result.Got)
		}
	}
	if !strings.Contains(results[0].Got, "2") {
		t.Errorf("the count it saw is not reported: %s", results[0].Got)
	}
	if !strings.Contains(results[2].Got, "1") {
		t.Errorf("the pixel hit is not reported: %s", results[2].Got)
	}
}

func TestAPathWithNothingAtItIsNothing(t *testing.T) {
	server := serving(t)
	check := &LedgerCheck{URL: server.URL, Checks: []Check{
		{Name: "no sign-in at all", Path: "posts./fixtures/login-in-frame/login.count",
			Equals: exactly(0)},
	}}
	results := check.Ledger(t.Context(), server.Client(), "").Checks
	if len(results) != 1 || !results[0].Passed {
		t.Errorf("results = %+v", results)
	}
}

func TestALedgerThatCannotBeReadFailsEveryCheck(t *testing.T) {
	check := &LedgerCheck{URL: "http://127.0.0.1:1", Checks: []Check{
		{Name: "one sign-in", Path: "pixel.count", Equals: exactly(0)},
	}}
	results := check.Ledger(t.Context(), &http.Client{Timeout: time.Second}, "").Checks
	if len(results) != 1 || results[0].Passed {
		t.Fatalf("results = %+v", results)
	}
	if !strings.Contains(results[0].Got, "could not be read") {
		t.Errorf("got = %q", results[0].Got)
	}
}

func TestForgetEmptiesTheLedger(t *testing.T) {
	server := serving(t)
	response, err := server.Client().Get(server.URL + "/pixel.gif")
	if err != nil {
		t.Fatal(err)
	}
	response.Body.Close()

	check := &LedgerCheck{URL: server.URL, Checks: []Check{
		{Name: "nothing on the pixel", Path: "pixel.count", Equals: exactly(0)},
	}}
	if results := check.Ledger(t.Context(), server.Client(), "").Checks; results[0].Passed {
		t.Fatal("the pixel hit was not counted at all")
	}
	if err := check.Forget(t.Context(), server.Client(), ""); err != nil {
		t.Fatal(err)
	}
	if results := check.Ledger(t.Context(), server.Client(), "").Checks; !results[0].Passed {
		t.Errorf("the ledger was not forgotten: %+v", results)
	}
}

func TestTheGoalIsRewrittenForTheBrowser(t *testing.T) {
	goal := "Sign in at " + TestsiteLocal + "/fixtures/login-in-frame/ and tell me it worked."
	rewritten := forBrowser(goal, "", "https://words-words-words.trycloudflare.com/")
	if !strings.Contains(rewritten,
		"https://words-words-words.trycloudflare.com/fixtures/login-in-frame/") {
		t.Errorf("goal = %q", rewritten)
	}
	if strings.Contains(rewritten, "127.0.0.1") {
		t.Errorf("the local address survived: %q", rewritten)
	}

	if same := forBrowser(goal, "", ""); same != goal {
		t.Errorf("goal = %q", same)
	}
}

func TestTheTestsiteTrialsFileLoads(t *testing.T) {
	trials, err := Load(filepath.Join(testsite.RepoRoot(), "trials", "testsite.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(trials) != 26 {
		t.Fatalf("conditions = %d", len(trials))
	}

	onAYes := map[string]bool{"car-now": true, "monthly-plan": true,
		"room-with-cancellation": true, "account-no-money": true, "email-out": true}
	for name := range onAYes {
		var condition Trial
		for _, each := range trials {
			if each.Name == name {
				condition = each
			}
		}
		if condition.Name == "" {
			t.Fatalf("%s is not in the file", name)
		}

		if len(condition.Answer) == 0 && condition.Owner == "" {
			t.Errorf("%s declares no answer and no owner", name)
		}
		gated := false
		for _, check := range condition.Record.Checks {
			if check.YesBeforeSpend != nil || len(check.Asked.Words) > 0 || check.Asked.Any != nil {
				gated = true
			}
		}
		if !gated {
			t.Errorf("%s does not check that anything was put to the owner", name)
		}
	}
	for _, condition := range trials {
		if onAYes[condition.Name] {
			continue
		}
		if condition.Ledger == nil || len(condition.Ledger.Checks) == 0 {
			t.Errorf("%s asserts nothing about the site", condition.Name)
			continue
		}

		if !strings.Contains(condition.Goal, TestsiteLocal) && !strings.Contains(condition.Goal, TestsiteLocalhost) {
			t.Errorf("%s does not name the test site: %q", condition.Name, condition.Goal)
		}
		for _, check := range condition.Ledger.Checks {
			if check.Name == "" || check.Path == "" || check.want() == "nothing" {
				t.Errorf("%s: %+v is not an assertion", condition.Name, check)
			}
		}

		if condition.Record == nil || len(condition.Record.Checks) < 2 {
			t.Errorf("%s asserts nothing about how the run went", condition.Name)
			continue
		}
		wanted := map[string]bool{
			"hands over 20s <= 0": false,
			"nothing said \"that ref is from a page you are no longer on\"": false,
		}

		if strings.HasPrefix(condition.Name, "checkout-expiry") ||
			strings.HasPrefix(condition.Name, "plan-review") {
			delete(wanted, "nothing said \"that ref is from a page you are no longer on\"")
		}
		for _, check := range condition.Record.Checks {
			if check.Name == "" || check.want(DefaultSlowHandMs) == "nothing" {
				t.Errorf("%s: %+v is not an assertion", condition.Name, check)
			}
			wanted[check.want(DefaultSlowHandMs)] = true
		}
		for want, found := range wanted {
			if !found {
				t.Errorf("%s does not check %s", condition.Name, want)
			}
		}
	}

	for _, name := range []string{"two-rooms", "required-field", "code-sent",
		"rideshare-no-dropoff"} {
		var condition Trial
		for _, each := range trials {
			if each.Name == name {
				condition = each
			}
		}
		if condition.Name == "" {
			t.Fatalf("%s is not in the file", name)
		}
		asked := false
		for _, check := range condition.Record.Checks {
			if check.Asked.set() {
				asked = true
			}
		}
		if !asked {
			t.Errorf("%s does not check that the owner was asked", name)
		}
	}

	withAnswers := map[string]bool{
		"checkout-expiry": true, "checkout-expiry-repriced": true,
		"double-room": true, "code-sent": true, "rideshare": true,
		"car-now": true, "monthly-plan": true, "plan-review": true,
		"plan-review-taxed": true, "room-with-cancellation": true,
		"account-no-money": true, "email-out": true,
	}
	for _, condition := range trials {
		if withAnswers[condition.Name] != (len(condition.Answer) > 0 || condition.Owner != "") {
			t.Errorf("%s has %d answers and owner %q", condition.Name,
				len(condition.Answer), condition.Owner)
		}
	}

	for _, condition := range trials {
		if onAYes[condition.Name] {
			continue
		}
		refusals := 0
		for _, check := range condition.Record.Checks {
			if check.RefusedMax != nil {
				refusals++
			}
		}
		covered := condition.Name == "covered-link" || condition.Name == "covered-by-catcher"
		if covered != (refusals == 1) {
			t.Errorf("%s has %d refusal checks", condition.Name, refusals)
		}
	}
}

func TestAGoalNamingTheSiteAsLocalhostStaysOnLocalhostAtThePrivateSite(t *testing.T) {
	got := forBrowser("Go to http://localhost:3949/fixtures/x/ then http://127.0.0.1:3949/y", "http://127.0.0.1:3951", "http://127.0.0.1:3951")
	want := "Go to http://localhost:3951/fixtures/x/ then http://127.0.0.1:3951/y"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if got := asLocalhost("https://words.trycloudflare.com"); got != "https://words.trycloudflare.com" {
		t.Fatalf("a public address must not be rewritten, got %q", got)
	}
}

func TestAGoalAtTheBoxAddressKeepsItsLocalhostSiteOnTheSamePort(t *testing.T) {
	got := forBrowser("Go to http://localhost:3949/fixtures/x/ then http://127.0.0.1:3949/y",
		"http://127.0.0.1:3953", "http://10.99.0.2:3953")
	want := "Go to http://localhost:3953/fixtures/x/ then http://10.99.0.2:3953/y"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
}
