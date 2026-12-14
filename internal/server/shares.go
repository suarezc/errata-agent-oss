package server

import (
	"fmt"
	"mime"
	"net/http"
	"strings"
	"time"

	"errata-agent/internal/owner"
	"errata-agent/internal/store"
)

type shareBody struct {
	ExpiresAt string `json:"expiresAt"`
	Public    bool   `json:"public"`
}

// A public share always expires.
func (s *Server) shareArtifact(r *http.Request) (any, error) {
	var body shareBody
	if err := readJSONAllowingEmpty(r, &body); err != nil {
		return nil, err
	}
	mint := owner.Private
	if body.Public {
		mint = owner.Public
	}
	share, err := mint(s.ctx.Store, r.PathValue("id"), body.ExpiresAt)
	if err != nil {
		return nil, err
	}
	return shareMade(s.ctx.Store, share), nil
}

func shareMade(db *store.Store, share store.Share) map[string]any {
	out := map[string]any{
		"id": share.ID, "artifactId": share.ArtifactID, "scope": share.Scope,
		"url": owner.ShareURL(db, share.Key), "createdAt": share.CreatedAt,
	}
	if share.ExpiresAt != nil {
		out["expiresAt"] = *share.ExpiresAt
	}
	return out
}

func (s *Server) listShares(*http.Request) (any, error) {
	shares, err := s.ctx.Store.ListShares()
	if err != nil {
		return nil, err
	}
	out := make([]map[string]any, 0, len(shares))
	for _, share := range shares {
		row := map[string]any{
			"id": share.ID, "artifactId": share.ArtifactID, "scope": share.Scope,
			"key": share.Masked(), "createdAt": share.CreatedAt, "live": share.Live(time.Now()),
		}
		if artifact, err := s.ctx.Store.GetArtifact(share.ArtifactID); err == nil {
			row["title"] = artifact.Title
			row["kind"] = string(artifact.Kind)
		}
		if share.ExpiresAt != nil {
			row["expiresAt"] = *share.ExpiresAt
		}
		if share.RevokedAt != nil {
			row["revokedAt"] = *share.RevokedAt
		}
		out = append(out, row)
	}
	return map[string]any{"shares": out}, nil
}

func (s *Server) revokeShare(r *http.Request) (any, error) {
	share, err := owner.Revoke(s.ctx.Store, r.PathValue("id"), "route")
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"id": share.ID, "artifactId": share.ArtifactID, "revokedAt": share.RevokedAt,
	}, nil
}

func (s *Server) shareStatus() map[string]any {
	return map[string]any{"live": s.ctx.Store.LiveShares()}
}

func (s *Server) sharedArtifact(w http.ResponseWriter, r *http.Request) {
	share, artifact, found := s.ctx.Store.ShareByKey(r.PathValue("key"))
	if !found {
		writeError(w, http.StatusNotFound, "no such page")
		return
	}
	if share.Signed() {
		if !s.ownerIn(w, r) {
			return
		}
		w.Header().Set("Cache-Control", "private, no-store")
	}
	// HEAD sends no body, so it does not use up a once share.
	if r.Method != http.MethodHead {
		if _, took := s.ctx.Store.TakeShare(share.ID); !took {
			writeError(w, http.StatusNotFound, "no such page")
			return
		}
	}
	_ = s.ctx.Store.Append(owner.EventShareOpened, store.EventIDs{ArtifactID: share.ArtifactID},
		map[string]any{"share": share.ID, "scope": share.Scope, "method": r.Method})
	if path, _ := artifact.Meta["path"].(string); strings.TrimSpace(path) != "" {
		contentType, _ := artifact.Meta["contentType"].(string)
		if name, _ := artifact.Meta["name"].(string); strings.TrimSpace(name) != "" {
			w.Header().Set("Content-Disposition",
				mime.FormatMediaType("inline", map[string]string{"filename": name}))
		}
		s.serveDataFile(w, path, contentType)
		return
	}

	if r.URL.Query().Get(owner.Raw) != "" {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		fmt.Fprint(w, strings.TrimSpace(artifact.Body)+"\n")
		return
	}
	writePage(w, http.StatusOK, sharedHTML(artifact))
}

func sharedHTML(artifact store.Artifact) string {
	title := strings.TrimSpace(artifact.Title)
	if title == "" {
		title = "Shared"
	}
	var b strings.Builder
	b.WriteString(pageHeadWide(title))
	fmt.Fprintf(&b, "<h1>%s</h1>\n", esc(title))
	fmt.Fprintf(&b, "<pre class=\"answer\">%s</pre>\n", esc(strings.TrimSpace(artifact.Body)))
	b.WriteString("<p class=\"note\">Shared by an errata-agent.</p>\n")
	b.WriteString("</main>\n</body>\n</html>\n")
	return b.String()
}
