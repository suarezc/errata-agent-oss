package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/owner"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/session"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
	"errata-agent/internal/turnlog"
)

func get(server *Server, path string) *httptest.ResponseRecorder {
	return record(server, authless(http.MethodGet, path))
}

func postTo(server *Server, path string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, path, strings.NewReader(""))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return record(server, req)
}

func typing(server *Server, code string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, owner.Path,
		strings.NewReader("code="+url.QueryEscape(code)))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return record(server, req)
}

func cookieIn(t *testing.T, rec *httptest.ResponseRecorder) *http.Cookie {
	t.Helper()
	for _, cookie := range rec.Result().Cookies() {
		if cookie.Name == session.CookieName {
			return cookie
		}
	}
	t.Fatalf("no session cookie was set: %+v", rec.Result().Cookies())
	return nil
}

func signedIn(t *testing.T, c *client) *http.Cookie {
	t.Helper()
	code, _, err := owner.MintCode(c.store)
	if err != nil {
		t.Fatal(err)
	}
	rec := typing(c.server, code)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("typing the code = %d: %s", rec.Code, rec.Body.String())
	}
	return cookieIn(t, rec)
}

func with(cookie *http.Cookie, method, path string) *http.Request {
	req := authless(method, path)
	req.AddCookie(cookie)
	return req
}

func TestTheOwnersAddressAsksForACodeAndSpendsNothing(t *testing.T) {
	c := newClient(t)
	code, _, err := owner.MintCode(c.store)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{owner.Path, owner.Path + owner.VaultPart,
		owner.Under + "tasks/t1"} {
		rec := get(c.server, path)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s with nothing = %d: %s", path, rec.Code, rec.Body.String())
		}
		body := rec.Body.String()
		for _, want := range []string{"<h1>Sign in</h1>", "Ask your agent to let you in",
			"name=\"code\"", "<form method=\"post\" action=\"" + owner.Path + "\">"} {
			if !strings.Contains(body, want) {
				t.Errorf("the form at %s does not carry %q:\n%s", path, want, body)
			}
		}
		if len(rec.Result().Cookies()) != 0 {
			t.Errorf("a GET set a cookie: %+v", rec.Result().Cookies())
		}
	}
	if !owner.SpendCode(c.store, code) {
		t.Error("looking at the form spent the code")
	}
}

func TestTypingTheCodeSignsThePhoneInOnce(t *testing.T) {
	c := newClient(t)
	code, _, err := owner.MintCode(c.store)
	if err != nil {
		t.Fatal(err)
	}
	rec := typing(c.server, code)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("typing the code = %d: %s", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Location"); got != owner.Path {
		t.Errorf("it landed on %q, want %q", got, owner.Path)
	}
	cookie := cookieIn(t, rec)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode {
		t.Errorf("the cookie is %+v", cookie)
	}

	page := record(c.server, with(cookie, http.MethodGet, owner.Path))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "<h1>Your page</h1>") {
		t.Fatalf("the page with the cookie = %d: %s", page.Code, page.Body.String())
	}
	vault := record(c.server, with(cookie, http.MethodGet, owner.Path+owner.VaultPart))
	if vault.Code != http.StatusOK || !strings.Contains(vault.Body.String(), "<h1>Your vault</h1>") {
		t.Fatalf("the vault with the cookie = %d: %s", vault.Code, vault.Body.String())
	}

	again := typing(c.server, code)
	if again.Code != http.StatusUnauthorized {
		t.Fatalf("the same code a second time = %d", again.Code)
	}
	if len(again.Result().Cookies()) != 0 {
		t.Errorf("a spent code set a cookie: %+v", again.Result().Cookies())
	}

	started, err := c.store.EventsOfType(owner.EventSignedIn, 5)
	if err != nil || len(started) != 1 {
		t.Fatalf("%s = %+v (%v)", owner.EventSignedIn, started, err)
	}
}

func TestAWrongCodeSaysNothingAboutWhy(t *testing.T) {
	c := newClient(t)
	if _, _, err := owner.MintCode(c.store); err != nil {
		t.Fatal(err)
	}
	rec := typing(c.server, "00000000")
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("a wrong code = %d", rec.Code)
	}
	body := strings.ToLower(rec.Body.String())
	for _, word := range []string{"expired", "spent", "already", "too short", "no code"} {
		if strings.Contains(body, word) {
			t.Errorf("the refusal says %q: %s", word, rec.Body.String())
		}
	}
	if !strings.Contains(rec.Body.String(), wrongCode) {
		t.Errorf("the refusal is not the one line: %s", rec.Body.String())
	}
}

func TestACodeOutOfTimeDoesNotSignIn(t *testing.T) {
	c := newClient(t)
	code, _, err := owner.MintCodeAt(c.store, time.Now().Add(-owner.CodeWindow-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	rec := typing(c.server, code)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("a code out of time = %d: %s", rec.Code, rec.Body.String())
	}
	if len(rec.Result().Cookies()) != 0 {
		t.Errorf("a code out of time set a cookie: %+v", rec.Result().Cookies())
	}
}

func TestTheSessionOutlivesARestartAndRollsForwardAndRunsOut(t *testing.T) {
	c := newClient(t)
	cookie := signedIn(t, c)

	again := newClientIn(t, c.dir)
	rec := record(again.server, with(cookie, http.MethodGet, owner.Path))
	if rec.Code != http.StatusOK {
		t.Fatalf("the cookie did not outlive a restart: %d", rec.Code)
	}

	old, err := session.MintAt(c.store, time.Now().Add(-2*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	used := record(c.server, with(old, http.MethodGet, owner.Path))
	if used.Code != http.StatusOK {
		t.Fatalf("a two-hour-old cookie = %d", used.Code)
	}
	rolled := cookieIn(t, used)
	if rolled.Value == old.Value {
		t.Error("using the page did not roll the window forward")
	}

	stale, err := session.MintAt(c.store, time.Now().Add(-session.Life-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	out := record(c.server, with(stale, http.MethodGet, owner.Path))
	if out.Code != http.StatusUnauthorized {
		t.Fatalf("a cookie older than thirty days = %d", out.Code)
	}
	if !strings.Contains(out.Body.String(), "<h1>Sign in</h1>") {
		t.Errorf("a stale cookie did not land on the form: %s", out.Body.String())
	}
}

func TestTheOldKeyedAddressesServeNothing(t *testing.T) {
	c := newClient(t)
	waiting(t, c)
	key, err := owner.Key(c.store)
	if err != nil {
		t.Fatal(err)
	}
	cookie := signedIn(t, c)
	for _, path := range []string{
		owner.Under + key,
		owner.Under + key + owner.VaultPart,
		"/login/" + key,
	} {
		rec := record(c.server, with(cookie, http.MethodGet, path))
		if rec.Code == http.StatusOK {
			t.Errorf("GET %s = 200: %s", path, rec.Body.String())
		}
		body := rec.Body.String()
		for _, never := range []string{"<h1>Your page</h1>", "<h1>Your vault</h1>", key} {
			if strings.Contains(body, never) {
				t.Errorf("GET %s carries %q: %s", path, never, body)
			}
		}
	}
}

func TestNoPageAndNoRecordEverCarriesTheSessionToken(t *testing.T) {
	c := newClient(t)
	waiting(t, c)
	cookie := signedIn(t, c)

	for _, path := range []string{owner.Path, owner.Path + owner.VaultPart, "/status", "/state"} {
		body := record(c.server, with(cookie, http.MethodGet, path)).Body.String()
		if strings.Contains(body, cookie.Value) {
			t.Errorf("%s carries the session token: %s", path, body)
		}
	}
	events, err := c.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if strings.Contains(string(event.Payload), cookie.Value) {
			t.Errorf("%s carries the session token: %s", event.Type, event.Payload)
		}
	}
}

func TestTheCookieAdmitsEverythingOnThisOrigin(t *testing.T) {
	c := newClient(t)
	cookie := signedIn(t, c)

	for _, path := range []string{"/status", "/vault", "/state", "/tasks"} {
		if rec := record(c.server, with(cookie, http.MethodGet, path)); rec.Code != http.StatusOK {
			t.Errorf("GET %s with the cookie = %d: %s", path, rec.Code, rec.Body.String())
		}
	}

	if rec := record(c.server, with(cookie, http.MethodGet, "/home")); rec.Code != http.StatusOK {
		t.Errorf("GET /home with the cookie = %d: %s", rec.Code, rec.Body.String())
	}

	if rec := get(c.server, "/vault"); rec.Code != http.StatusUnauthorized {
		t.Errorf("GET /vault with nothing = %d", rec.Code)
	}

	same := with(cookie, http.MethodPost, "/vault/items")
	same.Header.Set("Sec-Fetch-Site", "same-origin")
	same.Header.Set("Content-Type", "application/json")
	same.Body = http.NoBody
	same = jsonBody(same, `{"kind":"address","name":"home","fields":{"line1":"1 Rata Ave"}}`)
	if rec := record(c.server, same); rec.Code != http.StatusOK {
		t.Errorf("a same-origin POST with the cookie = %d: %s", rec.Code, rec.Body.String())
	}
	cross := jsonBody(with(cookie, http.MethodPost, "/vault/items"),
		`{"kind":"address","name":"theirs","fields":{"line1":"2 Rata Ave"}}`)
	cross.Header.Set("Sec-Fetch-Site", "cross-site")
	cross.Header.Set("Origin", "https://elsewhere.example")
	if rec := record(c.server, cross); rec.Code != http.StatusUnauthorized {
		t.Errorf("a cross-site POST with the cookie = %d: %s", rec.Code, rec.Body.String())
	}
}

func jsonBody(req *http.Request, body string) *http.Request {
	out := httptest.NewRequest(req.Method, req.URL.String(), strings.NewReader(body))
	out.Header = req.Header.Clone()
	out.Header.Set("Content-Type", "application/json")
	return out
}

func TestWhoMayMakeThisRequest(t *testing.T) {
	c := newClient(t)
	cookie := signedIn(t, c)

	for _, one := range []struct {
		name    string
		build   func() *http.Request
		wantOK  bool
		revoked bool
	}{
		{"the bearer token", func() *http.Request {
			return newRequest(http.MethodGet, "/status")
		}, true, false},
		{"a cookie on a GET from anywhere", func() *http.Request {
			req := with(cookie, http.MethodGet, "/status")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
			return req
		}, true, false},
		{"a cookie on a cross-site POST", func() *http.Request {
			req := with(cookie, http.MethodPost, "/tasks")
			req.Header.Set("Sec-Fetch-Site", "cross-site")
			return req
		}, false, false},
		{"a cookie on a POST from another origin, with no fetch metadata",
			func() *http.Request {
				req := with(cookie, http.MethodPost, "/tasks")
				req.Header.Set("Origin", "https://elsewhere.example")
				return req
			}, false, false},
		{"a cookie on a same-origin POST", func() *http.Request {
			req := jsonBody(with(cookie, http.MethodPost, "/tasks"), `{"goal":"say hello"}`)
			req.Header.Set("Sec-Fetch-Site", "same-origin")
			return req
		}, true, false},
		{"a cookie on a POST whose Origin is this host", func() *http.Request {
			req := jsonBody(with(cookie, http.MethodPost, "/tasks"), `{"goal":"say hello"}`)
			req.Header.Set("Origin", "http://"+req.Host)
			return req
		}, true, false},
		{"neither a cookie nor a token", func() *http.Request {
			return authless(http.MethodGet, "/status")
		}, false, false},
		{"a cookie after every session was revoked", func() *http.Request {
			return with(cookie, http.MethodGet, "/status")
		}, false, true},
	} {
		t.Run(one.name, func(t *testing.T) {
			if one.revoked {
				if _, err := session.Revoke(c.store); err != nil {
					t.Fatal(err)
				}
			}
			rec := record(c.server, one.build())
			refused := rec.Code == http.StatusUnauthorized
			if refused == one.wantOK {
				t.Fatalf("= %d: %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func TestRevokingEverySessionTakesTheTokenOnly(t *testing.T) {
	c := newClient(t)
	cookie := signedIn(t, c)

	refused := with(cookie, http.MethodPost, RevokePath)
	refused.Header.Set("Sec-Fetch-Site", "same-origin")
	if rec := record(c.server, refused); rec.Code != http.StatusUnauthorized {
		t.Fatalf("POST %s with the cookie = %d", RevokePath, rec.Code)
	}
	if rec := record(c.server, with(cookie, http.MethodGet, "/status")); rec.Code != http.StatusOK {
		t.Fatalf("the refused revoke revoked anyway: /status = %d", rec.Code)
	}
	if events, err := c.store.EventsOfType(session.EventRevoked, 5); err != nil ||
		len(events) != 0 {
		t.Fatalf("%s = %+v (%v)", session.EventRevoked, events, err)
	}

	var out struct {
		Revoked bool `json:"revoked"`
	}
	c.do(http.MethodPost, RevokePath, nil, http.StatusOK, &out)
	if !out.Revoked {
		t.Fatalf("the call answered %+v", out)
	}
	events, err := c.store.EventsOfType(session.EventRevoked, 5)
	if err != nil || len(events) != 1 {
		t.Fatalf("%s = %+v (%v)", session.EventRevoked, events, err)
	}
	for _, path := range []string{"/status", "/vault", "/state"} {
		if rec := record(c.server, with(cookie, http.MethodGet, path)); rec.Code !=
			http.StatusUnauthorized {
			t.Errorf("GET %s with the revoked cookie = %d", path, rec.Code)
		}
	}

	if rec := record(c.server, with(cookie, http.MethodGet, owner.Path)); rec.Code !=
		http.StatusUnauthorized {
		t.Errorf("the owner page after a revoke = %d", rec.Code)
	}
}

func TestTheOwnerPageSaysWhereTheRestIs(t *testing.T) {
	c := newClient(t)
	waiting(t, c)
	cookie := signedIn(t, c)

	rec := record(c.server, with(cookie, http.MethodGet, owner.Path))
	if rec.Code != http.StatusOK {
		t.Fatalf("the page with the cookie = %d", rec.Code)
	}
	for _, link := range []string{
		"<a href=\"/\">Approve</a>", "<a href=\"/vault.html\">Vault</a>",
		"<a href=\"/metrics.html\">Metrics</a>", "<a href=\"/graph.html\">Graph</a>",
	} {
		if !strings.Contains(rec.Body.String(), link) {
			t.Errorf("the signed-in page does not carry %s", link)
		}
	}
}

func TestNothingMintsACodeOnItsOwn(t *testing.T) {
	c := newClient(t)
	waiting(t, c)
	for _, path := range []string{"/status", "/state", "/"} {
		rec := c.page(path)
		if strings.Contains(rec.Body.String(), "make_login_code") {
			t.Errorf("%s carries a code: %s", path, rec.Body.String())
		}
	}
	events, err := c.store.EventsOfType(owner.EventCodeMinted, 5)
	if err != nil || len(events) != 0 {
		t.Fatalf("%s = %+v (%v)", owner.EventCodeMinted, events, err)
	}
	if _, found, err := c.store.Setting(owner.SettingCode); err != nil || found {
		t.Errorf("a code was stored by nobody: found=%v (%v)", found, err)
	}
}

func TestTheCookieIsSecureOnlyOverHttps(t *testing.T) {
	for _, one := range []struct {
		name   string
		public string
		want   bool
	}{
		{"a tunnel", "https://agent.example", true},
		{"the LAN", "http://192.168.1.43:3839", false},
	} {
		t.Run(one.name, func(t *testing.T) {
			c := newClient(t)
			if err := c.store.SetSetting("whatsapp.public_url", one.public); err != nil {
				t.Fatal(err)
			}
			cookie := signedIn(t, c)
			if cookie.Secure != one.want {
				t.Errorf("over %s the cookie's Secure is %v", one.public, cookie.Secure)
			}
		})
	}
}

func routerCalls(tool, _ string) []model.MockRule {
	return []model.MockRule{
		{When: workerMarker, Times: 1, Call: model.Calls(tool, `{}`)},
		{When: workerMarker, Reply: "Sent — tap it and you're in, it lasts ten minutes."},
	}
}

func routerTurns(t *testing.T, c *client) []turnlog.Turn {
	t.Helper()
	turns, err := turnlog.Read(c.store.DataDir(), turnlog.ChannelPath("loop"))
	if err != nil {
		t.Fatal(err)
	}
	return turns
}

func TestTheDeadLinkToolAnswersAsUnknownAndMintsNothing(t *testing.T) {
	c, fake := texting(t, routerCalls("send_page_link", "send me my page"))
	if rec := c.text(ownerFrom, "send me my page", "SM1"); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()

	if events, err := c.store.EventsOfType(owner.EventCodeMinted, 5); err != nil ||
		len(events) != 0 {
		t.Fatalf("%s = %+v (%v)", owner.EventCodeMinted, events, err)
	}
	if _, found, err := c.store.Setting(owner.SettingCode); err != nil || found {
		t.Errorf("a code was stored: found=%v (%v)", found, err)
	}
	for _, said := range fake.said() {
		if strings.Contains(said, "/login/") {
			t.Errorf("a message carries a link: %q", said)
		}
	}
	answered := ""
	for _, turn := range routerTurns(t, c) {
		if turn.ToolName == "send_page_link" {
			answered = turn.ToolOutput
		}
	}
	if !strings.Contains(answered, tools.NoSuchTool) {
		t.Errorf("the dead tool was answered %q, want the unknown-name answer", answered)
	}
}

func TestTheToolEndsEverySession(t *testing.T) {
	c, _ := texting(t, routerCalls(schema.RevokeSession, "sign me out of everything"))
	cookie := signedIn(t, c)
	if rec := record(c.server, with(cookie, http.MethodGet, "/status")); rec.Code != http.StatusOK {
		t.Fatalf("the cookie did not work before the revoke: %d", rec.Code)
	}

	if rec := c.text(ownerFrom, "sign me out of everything", "SM1"); rec.Code !=
		http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()

	if tasks, err := c.store.ListTasks(); err != nil || len(tasks) != 1 {
		t.Fatalf("tasks = %+v (%v) — the loop opens a span on its first call", tasks, err)
	}
	events, err := c.store.EventsOfType(session.EventRevoked, 5)
	if err != nil || len(events) != 1 {
		t.Fatalf("%s = %+v (%v)", session.EventRevoked, events, err)
	}
	if !strings.Contains(string(events[0].Payload), tools.ViaLoop) {
		t.Errorf("%s = %s, want the door it came through", session.EventRevoked,
			events[0].Payload)
	}
	for _, path := range []string{"/status", "/vault", "/state"} {
		if rec := record(c.server, with(cookie, http.MethodGet, path)); rec.Code !=
			http.StatusUnauthorized {
			t.Errorf("GET %s with the revoked cookie = %d", path, rec.Code)
		}
	}

	told := ""
	for _, turn := range routerTurns(t, c) {
		if turn.ToolName == schema.RevokeSession {
			told = turn.ToolOutput
		}
	}
	if told != schema.Answer(schema.RevokeResult{Status: schema.StatusOK}) {
		t.Errorf("the model was told %q", told)
	}
}

func TestTheOwnerAsksToGetInAndTheAgentSeatLetsThem(t *testing.T) {
	c, fake := texting(t, []model.MockRule{
		{When: workerMarker, Times: 1, Call: model.Calls(schema.LoginCode, `{}`)},
		{When: workerMarker, Times: 1, Call: model.Calls(schema.TellTool,
			`{"messages":[{"text":"Type this at your page. It lasts five minutes.",`+
				`"attach":null}]}`)},
		{When: workerMarker, Reply: "Sent."},
	})
	aCard(t, c, "4111111111110042", "09/27", askedCVV)

	if rec := c.text(ownerFrom, "let me into my page", "SM1"); rec.Code !=
		http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()

	answered := ""
	for _, turn := range routerTurns(t, c) {
		if turn.ToolName == schema.LoginCode {
			answered = turn.ToolOutput
		}
	}
	var told schema.LoginCodeResult
	if err := json.Unmarshal([]byte(answered), &told); err != nil {
		t.Fatalf("the seat was answered %q: %v", answered, err)
	}
	if told.Status != schema.StatusOK || len(told.Code) != owner.CodeDigits {
		t.Fatalf("the seat was answered %+v", told)
	}
	if !strings.HasSuffix(told.Page, owner.Path) || told.Minutes != 5 {
		t.Fatalf("the seat was told to send %q for %d minutes", told.Page, told.Minutes)
	}
	fake.saidSomethingLike(t, "Type this at your page")

	minted, err := c.store.EventsOfType(owner.EventCodeMinted, 5)
	if err != nil || len(minted) != 1 {
		t.Fatalf("%s = %+v (%v)", owner.EventCodeMinted, minted, err)
	}
	if strings.Contains(string(minted[0].Payload), told.Code) {
		t.Errorf("the record of the mint carries the code: %s", minted[0].Payload)
	}

	rec := typing(c.server, told.Code)
	if rec.Code != http.StatusSeeOther {
		t.Fatalf("the code the seat gave = %d: %s", rec.Code, rec.Body.String())
	}
	cookie := cookieIn(t, rec)
	page := record(c.server, with(cookie, http.MethodGet, owner.Path+owner.VaultPart))
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), "<h1>Your vault</h1>") {
		t.Fatalf("the vault after signing in = %d: %s", page.Code, page.Body.String())
	}
	if !strings.Contains(page.Body.String(), "<h2>"+CardsGroup+"</h2>") {
		t.Errorf("the vault does not carry the card:\n%s", page.Body.String())
	}

	events, err := c.store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		if strings.Contains(string(event.Payload), cookie.Value) {
			t.Errorf("%s carries the session token: %s", event.Type, event.Payload)
		}
	}
	for _, turn := range routerTurns(t, c) {
		if strings.Contains(turn.ToolOutput, cookie.Value) {
			t.Errorf("%s was handed the session token: %s", turn.ToolName, turn.ToolOutput)
		}
	}
}

func workerCalls(tool string) []model.MockRule {
	return []model.MockRule{
		{When: "You are errata-agent", Times: 1, Call: model.Calls(tool, `{}`)},
		{When: "You are errata-agent", Reply: "Sent."},
	}
}

func texting(t *testing.T, rules []model.MockRule) (*client, *texts) {
	t.Helper()
	c := newClient(t, rules...)
	if err := c.store.SetSetting(whatsapp.SettingPublicURL, publicURL); err != nil {
		t.Fatal(err)
	}
	fake := reachable(t, c, &whatsapp.Channel{
		AccountSID: twilioSID, AuthToken: twilioToken, PublicURL: publicURL,
	})
	return c, fake
}

func TestAnOrdinaryTaskMintsNoCode(t *testing.T) {
	c, _ := texting(t, []model.MockRule{
		{When: "You are errata-agent", Reply: "The balance is $40."},
	})
	task := c.ingest("log in to my bank and check the balance")
	c.waitFor(task.ID, "the task to close", func(th core.Thread) bool {
		return th.Task.Status == store.TaskClosed
	})

	if events, err := c.store.EventsOfType(owner.EventCodeMinted, 5); err != nil ||
		len(events) != 0 {
		t.Fatalf("%s = %+v (%v)", owner.EventCodeMinted, events, err)
	}
	if _, found, err := c.store.Setting(owner.SettingCode); err != nil || found {
		t.Errorf("a code was stored: found=%v (%v)", found, err)
	}
}

func TestTheOwnersFormsRefuseAnotherSite(t *testing.T) {
	c := newClient(t)
	cookie := signedIn(t, c)
	task, err := c.store.CreateTask("pick the parts", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	for _, action := range []string{"answer", "cancel"} {
		req := with(cookie, http.MethodPost, owner.Under+"tasks/"+task.ID+"/"+action)
		req.Header.Set("Sec-Fetch-Site", "same-site")
		req.Header.Set("Origin", "https://demo.errata.example")
		if rec := record(c.server, req); rec.Code != http.StatusForbidden {
			t.Errorf("a same-site POST to %s with the cookie = %d: %s", action, rec.Code, rec.Body.String())
		}
	}
}
