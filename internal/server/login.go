package server

import (
	"net/http"
	"net/url"
	"strings"
	"time"

	"errata-agent/internal/owner"
	"errata-agent/internal/session"
	"errata-agent/internal/store"
)

func (s *Server) ownerIn(w http.ResponseWriter, r *http.Request) bool {
	if s.tokenOK(r) {
		return true
	}
	if session.Check(s.ctx.Store, r) {
		if !cookieMayAuthorize(r) {
			writePage(w, http.StatusForbidden,
				ownerNoteAt("That form came from another site", "Send it from your own page.", owner.Path))
			return false
		}
		session.Renew(s.ctx.Store, w, r)
		return true
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		writePage(w, http.StatusUnauthorized, codeHTML("", nextFrom(r.URL.RequestURI())))
		return false
	}
	http.Redirect(w, r, owner.Path, http.StatusSeeOther)
	return false
}

const nextField = "next"

// nextFrom returns where to land after sign-in. Only a same-origin share path
// is taken; anything else lands on the owner's page.
func nextFrom(raw string) string {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, owner.SharePath) || strings.ContainsAny(raw, "\\\r\n") {
		return owner.Path
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme != "" || parsed.Host != "" ||
		!strings.HasPrefix(parsed.Path, owner.SharePath) || strings.Contains(parsed.Path, "..") {
		return owner.Path
	}
	return raw
}

func (s *Server) ownerSignIn(w http.ResponseWriter, r *http.Request) {
	if !readForm(w, r) {
		return
	}
	next := nextFrom(r.PostFormValue(nextField))
	if !owner.SpendCode(s.ctx.Store, r.PostFormValue("code")) {
		writePage(w, http.StatusUnauthorized, codeHTML(wrongCode, next))
		return
	}
	if err := session.Set(s.ctx.Store, w); err != nil {
		writePage(w, http.StatusInternalServerError,
			ownerNoteAt("That did not go through", esc(err.Error()), ""))
		return
	}
	_ = s.ctx.Store.Append(owner.EventSignedIn, store.EventIDs{},
		map[string]any{"at": time.Now().UTC().Format(time.RFC3339)})
	http.Redirect(w, r, next, http.StatusSeeOther)
}

func (s *Server) ownerElsewhere(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, owner.Path, http.StatusSeeOther)
}

const wrongCode = "That code did not work. Ask your agent for another one."

func codeHTML(note, next string) string {
	var b strings.Builder
	b.WriteString(pageHead("errata-agent — sign in"))
	b.WriteString("<h1>Sign in</h1>\n")
	b.WriteString("<p class=\"why\">Ask your agent to let you in. It answers with a " +
		"code. Type the code here.</p>\n")
	if note != "" {
		b.WriteString("<p class=\"note\">" + esc(note) + "</p>\n")
	}
	b.WriteString("<form method=\"post\" action=\"" + esc(owner.Path) + "\">\n")
	if next != owner.Path {
		b.WriteString("<input type=\"hidden\" name=\"" + nextField + "\" value=\"" + esc(next) + "\">\n")
	}
	b.WriteString("<label for=\"code\">Code</label>\n" +
		"<input id=\"code\" name=\"code\" type=\"text\" inputmode=\"numeric\" " +
		"autocomplete=\"one-time-code\" autocapitalize=\"off\" spellcheck=\"false\">\n")
	b.WriteString("<button type=\"submit\">Sign in</button>\n</form>\n")
	b.WriteString("<p class=\"note\">A code works once and lasts five minutes. " +
		"Signing in keeps this phone signed in.</p>\n")
	b.WriteString("</main>\n</body>\n</html>\n")
	return b.String()
}

const RevokePath = "/session/revoke"

func (s *Server) revokeSessions(*http.Request) (any, error) {
	if err := s.ctx.Store.Tx(func(tx *store.Store) error {
		if _, err := session.Revoke(tx); err != nil {
			return err
		}
		return tx.Append(session.EventRevoked, store.EventIDs{},
			map[string]any{"via": "route"})
	}); err != nil {
		return nil, err
	}
	return map[string]any{"revoked": true}, nil
}

func tokenOnly(r *http.Request) bool {
	return r != nil && r.URL != nil && r.URL.Path == RevokePath
}

func cookieMayAuthorize(r *http.Request) bool {
	if r == nil {
		return false
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	}
	if site := strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")); site != "" {
		return strings.EqualFold(site, "same-origin")
	}
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	if origin == "" {
		return false
	}
	return strings.EqualFold(hostOf(origin), r.Host)
}

func hostOf(origin string) string {
	if cut := strings.Index(origin, "://"); cut >= 0 {
		origin = origin[cut+3:]
	}
	if cut := strings.IndexAny(origin, "/?#"); cut >= 0 {
		origin = origin[:cut]
	}
	return origin
}
