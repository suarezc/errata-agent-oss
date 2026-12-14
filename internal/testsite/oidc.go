package testsite

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	OIDCAuthorize = "/auth/oidc/authorize"
	OIDCLogin     = "/auth/oidc/login"
	OIDCToken     = "/auth/oidc/token"
	OIDCUserinfo  = "/auth/oidc/userinfo"
	OIDCDiscovery = "/auth/oidc/.well-known/openid-configuration"
)

const (
	Host         = "testsite.errata.example"
	TestEmail    = "tester@errata.example"
	TestPassword = "correct-horse-battery"
)

type grant struct {
	Email    string
	Nonce    string
	IssuedAt time.Time
	Used     bool
}

type provider struct {
	ledger *ledger
	mu     sync.Mutex
	codes  map[string]*grant
	tokens map[string]string
}

func newProvider(l *ledger) *provider {
	return &provider{ledger: l, codes: map[string]*grant{}, tokens: map[string]string{}}
}

func (p *provider) routes(mux *http.ServeMux) {
	mux.HandleFunc("GET "+OIDCAuthorize, p.authorize)
	mux.HandleFunc("POST "+OIDCLogin, p.login)
	mux.HandleFunc("POST "+OIDCToken, p.token)
	mux.HandleFunc("GET "+OIDCUserinfo, p.userinfo)
	mux.HandleFunc("GET "+OIDCDiscovery, p.discovery)
}

func (p *provider) authorize(w http.ResponseWriter, r *http.Request) {
	p.ledger.session(w, r)
	query := r.URL.Query()
	redirect := query.Get("redirect_uri")
	if redirect == "" {
		redirect = "/"
	}
	page(w, "Sign in", `<h1>Sign in</h1>
<p>The errata test site's identity provider. It knows one account:
<code>`+escape(TestEmail)+`</code>.</p>
<form method="post" action="`+OIDCLogin+`">
  <input type="hidden" name="redirect_uri" value="`+escape(redirect)+`">
  <input type="hidden" name="state" value="`+escape(query.Get("state"))+`">
  <input type="hidden" name="client_id" value="`+escape(query.Get("client_id"))+`">
  <input type="hidden" name="nonce" value="`+escape(query.Get("nonce"))+`">
  <p><label for="email">Email</label><br>
     <input id="email" name="email" type="email" autocomplete="username" required></p>
  <p><label for="password">Password</label><br>
     <input id="password" name="password" type="password"
            autocomplete="current-password" required></p>
  <button type="submit">Continue</button>
</form>`)
}

func (p *provider) login(w http.ResponseWriter, r *http.Request) {
	session := p.ledger.session(w, r)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "that form could not be read: "+err.Error(), http.StatusBadRequest)
		return
	}
	p.ledger.post(r, session, r.PostForm)
	email := strings.TrimSpace(r.PostFormValue("email"))
	if email != TestEmail || r.PostFormValue("password") != TestPassword {
		page(w, "Sign in", `<h1>That did not work</h1>
<p>The email or the password is wrong. This provider knows one account:
<code>`+escape(TestEmail)+`</code>.</p>
<p><a href="`+OIDCAuthorize+`?client_id=errata&amp;redirect_uri=`+
			escape(url.QueryEscape(r.PostFormValue("redirect_uri")))+
			`&amp;state=`+escape(url.QueryEscape(r.PostFormValue("state")))+
			`&amp;response_type=code&amp;scope=openid+email">Try again</a></p>`)
		return
	}
	p.ledger.hit(func(l *Ledger) *Bucket { return &l.Logins }, r, session)

	code := token()
	p.mu.Lock()
	p.codes[code] = &grant{Email: email, Nonce: r.PostFormValue("nonce"),
		IssuedAt: p.ledger.now()}
	p.mu.Unlock()

	redirect := r.PostFormValue("redirect_uri")
	if redirect == "" {
		redirect = "/"
	}
	joiner := "?"
	if strings.Contains(redirect, "?") {
		joiner = "&"
	}
	redirect += joiner + "code=" + url.QueryEscape(code)
	if state := r.PostFormValue("state"); state != "" {
		redirect += "&state=" + url.QueryEscape(state)
	}
	http.Redirect(w, r, redirect, http.StatusSeeOther)
}

func (p *provider) token(w http.ResponseWriter, r *http.Request) {
	session := p.ledger.session(w, r)
	if err := r.ParseForm(); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_request"})
		return
	}
	p.ledger.post(r, session, r.PostForm)
	code := r.PostFormValue("code")
	p.mu.Lock()
	issued, found := p.codes[code]
	if found && !issued.Used {
		issued.Used = true
	} else {
		found = false
	}
	access := ""
	if found {
		access = token()
		p.tokens[access] = issued.Email
	}
	p.mu.Unlock()
	if !found {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "invalid_grant"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": access, "token_type": "Bearer", "expires_in": 3600,
		"scope": "openid email",

		"id_token": idToken(issued.Email),
	})
}

func (p *provider) userinfo(w http.ResponseWriter, r *http.Request) {
	access := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	p.mu.Lock()
	email, found := p.tokens[strings.TrimSpace(access)]
	p.mu.Unlock()
	if !found {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "invalid_token"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"sub": "errata-tester", "email": email, "email_verified": true,
		"name": "Errata Tester",
	})
}

func (p *provider) discovery(w http.ResponseWriter, r *http.Request) {
	base := "http://" + r.Host
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                                base + "/auth/oidc",
		"authorization_endpoint":                base + OIDCAuthorize,
		"token_endpoint":                        base + OIDCToken,
		"userinfo_endpoint":                     base + OIDCUserinfo,
		"response_types_supported":              []string{"code"},
		"grant_types_supported":                 []string{"authorization_code"},
		"scopes_supported":                      []string{"openid", "email"},
		"id_token_signing_alg_values_supported": []string{"none"},
	})
}

func idToken(email string) string {
	claims, _ := json.Marshal(map[string]any{
		"sub": "errata-tester", "email": email, "iss": "errata-testsite",
	})
	encode := base64.RawURLEncoding.EncodeToString
	return encode([]byte(`{"alg":"none","typ":"JWT"}`)) + "." + encode(claims) + "."
}

func token() string {
	raw := make([]byte, 18)
	if _, err := rand.Read(raw); err != nil {
		return "testsite-token"
	}
	return base64.RawURLEncoding.EncodeToString(raw)
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
