package server

import (
	"crypto/subtle"
	"fmt"
	"html"
	"net/http"
	"sort"
	"strings"

	"errata-agent/internal/google"
	"errata-agent/internal/home"
	"errata-agent/internal/store"
)

func (s *Server) homeByKey(w http.ResponseWriter, r *http.Request) {
	want, err := home.Key(s.ctx.Store)
	if err != nil || want == "" {
		writeError(w, http.StatusNotFound, "this server has no homepage")
		return
	}
	given := r.PathValue("key")
	if subtle.ConstantTimeCompare([]byte(given), []byte(want)) != 1 {

		writeError(w, http.StatusNotFound, "no such page")
		return
	}
	s.writeHome(w)
}

func (s *Server) homePage(w http.ResponseWriter, _ *http.Request) {
	s.writeHome(w)
}

func (s *Server) writeHome(w http.ResponseWriter) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(s.homeHTML()))
}

type homeLinksBody struct {
	Links []home.Link `json:"links"`
}

func (s *Server) setHomeLinks(r *http.Request) (any, error) {
	var body homeLinksBody
	if err := readJSON(r, &body); err != nil {
		return nil, err
	}
	kept, err := home.SetLinks(s.ctx.Store, body.Links)
	if err != nil {
		return nil, err
	}
	return map[string]any{"links": kept}, nil
}

func (s *Server) homeStatus() map[string]any {
	return map[string]any{"url": home.URL(s.ctx.Store)}
}

// signInLinks is keyed by registered domain.
var signInLinks = map[string][]home.Link{
	"google.com":     googlePlaces,
	"googleapis.com": googlePlaces,
}

var googlePlaces = []home.Link{
	{Title: "Gmail", URL: "https://mail.google.com/"},
	{Title: "Google Calendar", URL: "https://calendar.google.com/"},
}

func (s *Server) homeHTML() string {
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"en\">\n<head>\n" +
		"<meta charset=\"utf-8\">\n" +
		"<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n" +
		"<title>errata-agent — home</title>\n" +
		"<style>\n" +
		"body { font: 16px/1.5 system-ui, sans-serif; margin: 2rem auto; max-width: 46rem;\n" +
		"       padding: 0 1.5rem; color: #17181c; background: #fff; }\n" +
		"h1 { font-size: 1.4rem; margin: 0 0 .25rem; }\n" +
		"h2 { font-size: 1.05rem; margin: 2rem 0 .5rem; }\n" +
		"p.who { color: #5a5f6b; margin: 0 0 1rem; }\n" +
		"ul { margin: 0; padding-left: 1.2rem; }\n" +
		"li { margin: .35rem 0; }\n" +
		"span.as { color: #5a5f6b; }\n" +
		"</style>\n</head>\n<body>\n")

	fmt.Fprintf(&b, "<h1>%s</h1>\n", esc(s.agentName()))
	fmt.Fprintf(&b, "<p class=\"who\">%s</p>\n", esc(s.agentLine()))

	b.WriteString("<h2>Accounts</h2>\n")
	b.WriteString(s.accountsHTML())

	b.WriteString("<h2>Standing documents</h2>\n")
	b.WriteString(s.standingHTML())

	b.WriteString("<h2>Common links</h2>\n")
	b.WriteString(linksHTML(home.Links(s.ctx.Store)))

	b.WriteString("</body>\n</html>\n")
	return b.String()
}

func (s *Server) agentName() string { return "errata-agent" }

func (s *Server) agentLine() string {
	parts := []string{}
	if credential, found := google.Stored(s.ctx.Store, google.Agent); found &&
		credential.Account != "" {
		parts = append(parts, "signed in as "+credential.Account)
	}
	if owner, err := s.ctx.Store.GetOwner(); err == nil && strings.TrimSpace(owner.Name) != "" {
		parts = append(parts, "working for "+strings.TrimSpace(owner.Name))
	}
	if len(parts) == 0 {
		return "This is the agent's own browser. Everything below is somewhere it can go."
	}
	return strings.Join(parts, " · ") +
		". This is the agent's own browser; everything below is somewhere it can go."
}

func (s *Server) accountsHTML() string {
	accounts, err := s.ctx.Store.ListAccounts()
	if err != nil || len(accounts) == 0 {
		return "<p>No accounts on file yet.</p>\n"
	}

	rows := make([]store.Account, 0, len(accounts))
	for _, account := range accounts {
		if strings.TrimSpace(account.Host) == "" {
			continue
		}
		rows = append(rows, account)
	}
	sort.SliceStable(rows, func(i, j int) bool {
		left, right := strings.TrimSpace(rows[i].Host), strings.TrimSpace(rows[j].Host)
		if left != right {
			return left < right
		}
		return strings.TrimSpace(rows[i].Username) < strings.TrimSpace(rows[j].Username)
	})

	var b strings.Builder
	b.WriteString("<ul>\n")
	for _, account := range rows {
		as := ""
		if username := strings.TrimSpace(account.Username); username != "" {
			as = fmt.Sprintf(" <span class=\"as\">as %s</span>", esc(username))
		}
		for _, link := range placesFor(strings.TrimSpace(account.Host)) {
			fmt.Fprintf(&b, "<li><a href=\"%s\">%s</a>%s</li>\n",
				esc(link.URL), esc(link.Title), as)
		}
	}
	b.WriteString("</ul>\n")
	return b.String()
}

func placesFor(host string) []home.Link {
	if known, found := signInLinks[store.LoginSite(host)]; found {
		return known
	}
	return []home.Link{{Title: host, URL: "https://" + host + "/"}}
}

func (s *Server) standingHTML() string {
	documents, err := s.ctx.Store.StandingWindow(store.StandingWindowSize)
	if err != nil || len(documents) == 0 {
		return "<p>Nothing standing yet.</p>\n"
	}
	var b strings.Builder
	b.WriteString("<ul>\n")
	for _, document := range documents {
		fmt.Fprintf(&b, "<li>%s</li>\n", esc(document.Title))
	}
	b.WriteString("</ul>\n")
	return b.String()
}

func linksHTML(links []home.Link) string {
	if len(links) == 0 {
		return "<p>None yet.</p>\n"
	}
	var b strings.Builder
	b.WriteString("<ul>\n")
	for _, link := range links {
		fmt.Fprintf(&b, "<li><a href=\"%s\">%s</a></li>\n", esc(link.URL), esc(link.Title))
	}
	b.WriteString("</ul>\n")
	return b.String()
}

func esc(text string) string { return html.EscapeString(text) }
