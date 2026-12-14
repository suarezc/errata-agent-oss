package server

import (
	"net/http"
	"strings"

	"errata-agent/internal/owner"
	"errata-agent/internal/store"
	"errata-agent/internal/vault"
)

func (s *Server) ownerVaultPage(w http.ResponseWriter, r *http.Request) {
	if !s.ownerIn(w, r) {
		return
	}
	held, err := s.held().All()
	if err != nil {
		writePage(w, http.StatusInternalServerError,
			ownerNote("That could not be read", esc(err.Error())))
		return
	}
	groups := groupsOf(held, "", "")
	if listed := shownIn(groups); len(listed) > 0 {
		_ = s.ctx.Store.Append(vault.EventShown, store.EventIDs{}, map[string]any{
			"entries": vault.Listing(listed), "where": ownerVaultWhere,
		})
	}
	writePage(w, http.StatusOK, ownerVaultHTML(groups))
}

const ownerVaultWhere = "the owner's own page"

func ownerVaultHTML(groups []shownGroup) string {
	var b strings.Builder
	b.WriteString(pageHeadWide("errata-agent — your vault"))
	b.WriteString("<p><a href=\"" + esc(owner.Path) + "\">← Your page</a></p>\n")
	b.WriteString("<h1>Your vault</h1>\n")
	if len(groups) == 0 {
		b.WriteString("<p class=\"why\">The agent holds nothing for you yet.</p>\n")
		b.WriteString("</main>\n</body>\n</html>\n")
		return b.String()
	}
	b.WriteString("<p class=\"why\">The cards, passwords and everything else the " +
		"agent types on your behalf.</p>\n")
	b.WriteString(onFileHTML(groups, "", "", true))
	b.WriteString("<p class=\"note\">This page is yours to keep. Anyone holding its " +
		"link can read what is on it.</p>\n")
	b.WriteString("</main>\n")
	if anySecret(groups) {
		b.WriteString(eyeScript)
	}
	b.WriteString("</body>\n</html>\n")
	return b.String()
}
