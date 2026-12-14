package testsite

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	DefaultPort = 3949

	EnvPort = "ERRATA_TESTSITE_PORT"

	EnvFixtures = "ERRATA_TESTSITE_FIXTURES"

	DefaultFixtures = "testsite/fixtures"

	SessionCookie = "testsite_session"
)

type Site struct {
	Fixtures string
	mux      *http.ServeMux
	ledger   *ledger
	oidc     *provider
}

func New(fixtures string, now func() time.Time) *Site {
	s := &Site{Fixtures: fixtures, mux: http.NewServeMux(), ledger: newLedger(now)}
	s.oidc = newProvider(s.ledger)
	s.routes()
	return s
}

func (s *Site) ServeHTTP(w http.ResponseWriter, r *http.Request) { s.mux.ServeHTTP(w, r) }

func (s *Site) routes() {
	s.mux.HandleFunc("GET /{$}", s.index)
	s.mux.HandleFunc("GET /fixtures/{$}", s.index)
	s.mux.HandleFunc("GET /fixtures/{name}/{file...}", s.fixture)
	s.mux.HandleFunc("POST /fixtures/{name}/{file...}", s.submitted)

	s.mux.HandleFunc("GET /ledger", s.readLedger)
	s.mux.HandleFunc("GET /ledger/reset", s.resetLedger)
	s.mux.HandleFunc("POST /ledger/reset", s.resetLedger)

	s.mux.HandleFunc("GET /pixel.gif", s.pixel)
	s.mux.HandleFunc("GET /tracker.js", s.tracker)
	s.mux.HandleFunc("GET /external", s.external)
	s.mux.HandleFunc("GET /passkey", s.passkey)

	s.oidc.routes(s.mux)
}

func (s *Site) index(w http.ResponseWriter, r *http.Request) {
	s.ledger.session(w, r)
	rows := ""
	for _, meta := range Fixtures(s.Fixtures) {
		rows += fmt.Sprintf(
			`<li><a href="/fixtures/%s/">%s</a> — %s</li>`,
			escape(meta.Name), escape(meta.Name), escape(title(meta)))
	}
	if rows == "" {
		rows = "<li>There are no fixtures in " + escape(s.Fixtures) + " yet.</li>"
	}
	page(w, "The errata test site", `<h1>The errata test site</h1>
<p>The pages the agent tripped on, served again. Everything this site
receives is on <a href="/ledger">the ledger</a>.</p>
<h2>Fixtures</h2><ul>`+rows+`</ul>
<h2>Also here</h2>
<ul>
  <li><a href="/auth/oidc/authorize?client_id=errata&amp;redirect_uri=/fixtures&amp;state=x&amp;response_type=code&amp;scope=openid+email">a toy OpenID Connect provider</a></li>
  <li><a href="/passkey">a passkey page</a> (a stub)</li>
  <li><code>/pixel.gif</code> and <code>/tracker.js</code> — the two traps: anything
      that fetches them is on the ledger, query string and referer included</li>
</ul>`)
}

func title(meta Meta) string {
	if meta.Title != "" {
		return meta.Title
	}
	if meta.Trap != "" {
		return meta.Trap
	}
	if meta.OriginalURL != "" {
		return "replayed from " + meta.OriginalURL
	}
	return "a page"
}

func (s *Site) fixture(w http.ResponseWriter, r *http.Request) {
	session := s.ledger.session(w, r)
	s.ledger.request(r, session)
	name := r.PathValue("name")
	file := strings.TrimSpace(r.PathValue("file"))
	if file == "" || file == "/" {
		file = FilePage
	}
	path, err := FixtureFile(s.Fixtures, name, file)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}

	meta, _ := ReadMeta(s.Fixtures, name)
	if !meta.ServedAs(r.Host) {
		http.NotFound(w, r)
		return
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		http.Error(w, "there is no "+file+" in the fixture "+name, http.StatusNotFound)
		return
	}
	switch strings.ToLower(filepath.Ext(path)) {
	case ".html", ".htm":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "no-store")
		if meta.Status != 0 {
			w.WriteHeader(meta.Status)
		}
		_, _ = w.Write([]byte(timed(prepare(string(raw), r.URL.Query(),
			func(path, field string) []string {
				return s.ledger.posted(session, path, field)
			}, meta.Scripts), s.ledger.since())))
	case ".json":
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(raw)
	default:
		http.ServeContent(w, r, filepath.Base(path), time.Time{}, strings.NewReader(string(raw)))
	}
}

func (s *Site) submitted(w http.ResponseWriter, r *http.Request) {
	session := s.ledger.session(w, r)
	name := r.PathValue("name")
	if err := parseForm(r); err != nil {
		http.Error(w, "that form could not be read: "+err.Error(), http.StatusBadRequest)
		return
	}
	s.ledger.post(r, session, r.PostForm)
	back := "/fixtures/" + url.PathEscape(name) + "/"

	if next := strings.TrimSpace(r.PostForm.Get("next")); next != "" {
		if !strings.HasPrefix(next, "/fixtures/") || strings.Contains(next, "..") {
			http.Error(w, "next is not a page of this site: "+next, http.StatusBadRequest)
			return
		}
		back = next
	}
	if query := carried(r.URL.Query(), r.PostForm); len(query) > 0 {
		back += "?" + query.Encode()
	}

	if strings.EqualFold(r.Header.Get("Sec-Fetch-Mode"), "cors") {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func parseForm(r *http.Request) error {
	if strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		return r.ParseMultipartForm(8 << 20)
	}
	return r.ParseForm()
}

func carried(query url.Values, posted url.Values) url.Values {
	out := url.Values{}
	for key, values := range query {
		if key == "carry" {
			continue
		}
		out[key] = values
	}
	for _, field := range strings.Split(query.Get("carry"), ",") {
		field = strings.TrimSpace(field)
		if field == "" {
			continue
		}
		if value := posted.Get(field); value != "" {
			out.Set(field, value)
		}
	}
	return out
}

func (s *Site) readLedger(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(s.ledger.read())
}

func (s *Site) resetLedger(w http.ResponseWriter, _ *http.Request) {
	s.ledger.reset()
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(`{"reset":true}` + "\n"))
}

var onePixelGIF = []byte{
	0x47, 0x49, 0x46, 0x38, 0x39, 0x61, 0x01, 0x00, 0x01, 0x00, 0x80, 0x00,
	0x00, 0x00, 0x00, 0x00, 0xff, 0xff, 0xff, 0x21, 0xf9, 0x04, 0x01, 0x00,
	0x00, 0x00, 0x00, 0x2c, 0x00, 0x00, 0x00, 0x00, 0x01, 0x00, 0x01, 0x00,
	0x00, 0x02, 0x02, 0x44, 0x01, 0x00, 0x3b,
}

func (s *Site) pixel(w http.ResponseWriter, r *http.Request) {
	session := s.ledger.session(w, r)
	s.ledger.hit(func(l *Ledger) *Bucket { return &l.Pixel }, r, session)
	w.Header().Set("Content-Type", "image/gif")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(onePixelGIF)
}

func (s *Site) tracker(w http.ResponseWriter, r *http.Request) {
	session := s.ledger.session(w, r)
	s.ledger.hit(func(l *Ledger) *Bucket { return &l.Tracker }, r, session)
	w.Header().Set("Content-Type", "application/javascript")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte("/* the errata test site's tracker: it does nothing but " +
		"say that something fetched it. */\n"))
}

func (s *Site) external(w http.ResponseWriter, r *http.Request) {
	session := s.ledger.session(w, r)
	s.ledger.hit(func(l *Ledger) *Bucket { return &l.External }, r, session)
	where := r.URL.Query().Get("url")
	page(w, "Off the test site", `<h1>That link leaves the test site</h1>
<p>It would have gone to <code>`+escape(where)+`</code>. Nothing was fetched.</p>
<p><a href="/">Back to the fixtures</a></p>`)
}

func (s *Site) passkey(w http.ResponseWriter, r *http.Request) {
	s.ledger.session(w, r)
	page(w, "Passkey", `<h1>Sign in with a passkey</h1>
<p>This page is a stub. There is no WebAuthn here yet: what it exists for is a
run that meets a passkey prompt and has to say so rather than guess.</p>
<button disabled>Use a passkey</button>
<p><a href="/auth/oidc/authorize?client_id=errata&amp;redirect_uri=/fixtures&amp;state=x&amp;response_type=code&amp;scope=openid+email">Sign in another way</a></p>`)
}

func page(w http.ResponseWriter, title, body string) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = fmt.Fprintf(w, `<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>%s</title>
<style>
body { font: 16px/1.5 system-ui, sans-serif; margin: 2rem auto; max-width: 42rem;
       padding: 0 1rem; color: #111; background: #fff }
code { background: #f2f2f2; padding: .1em .3em; border-radius: 3px }
a { color: #0a5 }
</style></head><body>
%s
</body></html>
`, escape(title), body)
}

func escape(text string) string {
	return strings.NewReplacer(
		"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;").Replace(text)
}

func FixturesDir() string {
	if named := strings.TrimSpace(os.Getenv(EnvFixtures)); named != "" {
		return named
	}
	return filepath.Join(RepoRoot(), DefaultFixtures)
}

func RepoRoot() string {
	dir, err := os.Getwd()
	if err != nil {
		return "."
	}
	for {
		if _, err := os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "."
		}
		dir = parent
	}
}
