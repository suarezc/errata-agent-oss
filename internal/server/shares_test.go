package server

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/owner"
	"errata-agent/internal/store"
)

func shared(t *testing.T, c *client) (store.Artifact, store.Artifact) {
	t.Helper()
	task, err := c.store.CreateTask("write up the apartments", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	document, err := c.store.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindDraft, Title: "Eight apartments",
		Body: "# Eight apartments\n\n- 210 Alder St — $2,850\n- 44 Maple St — $2,995\n",
	})
	if err != nil {
		t.Fatal(err)
	}
	picture, err := c.store.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindEvidence, Title: "The map",
		Meta: map[string]any{"path": "map.png", "contentType": "image/png"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(c.dir, "map.png"), []byte("PNG-MAP"), 0o600); err != nil {
		t.Fatal(err)
	}
	return document, picture
}

func (c *client) mint(artifactID string, body map[string]any) (string, string) {
	c.t.Helper()
	var made struct {
		ID  string `json:"id"`
		URL string `json:"url"`
	}
	c.do(http.MethodPost, "/artifacts/"+artifactID+"/share", body, http.StatusOK, &made)
	return made.ID, made.URL
}

func pathOf(t *testing.T, address string) string {
	t.Helper()
	cut := strings.Index(address, owner.SharePath)
	if cut < 0 {
		t.Fatalf("%q is not a share address", address)
	}
	return address[cut:]
}

func TestASharedArtifactIsAPageAndAFile(t *testing.T) {
	c := newClient(t)
	document, picture := shared(t, c)

	_, address := c.mint(document.ID, map[string]any{})
	page := c.page(pathOf(t, address))
	if page.Code != http.StatusOK {
		t.Fatalf("the shared page = %d: %s", page.Code, page.Body.String())
	}
	body := page.Body.String()
	for _, want := range []string{"Eight apartments", "210 Alder St — $2,850"} {
		if !strings.Contains(body, want) {
			t.Errorf("the shared page does not carry %q:\n%s", want, body)
		}
	}

	if !strings.Contains(body, "<pre") || strings.Contains(body, "<h1># ") {
		t.Errorf("the body was rendered rather than shown:\n%s", body)
	}
	if strings.Contains(body, testToken) || strings.Contains(body, "<script") {
		t.Errorf("the shared page carries the token or a script:\n%s", body)
	}

	_, fileAddress := c.mint(picture.ID, nil)
	file := c.page(pathOf(t, fileAddress))
	if file.Code != http.StatusOK || file.Body.String() != "PNG-MAP" {
		t.Fatalf("the shared file = %d %q", file.Code, file.Body.String())
	}
	if got := file.Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("the shared file's content type = %q", got)
	}

	if rec := c.page(owner.SharePath + strings.Repeat("0", 32)); rec.Code != http.StatusNotFound {
		t.Errorf("an unknown key = %d", rec.Code)
	}

	c.do(http.MethodPost, "/artifacts/aNope/share", nil, http.StatusNotFound, nil)
}

func TestASharedWrittenThingAnswersWithItsBytes(t *testing.T) {
	c := newClient(t)
	document, picture := shared(t, c)

	_, address := c.mint(document.ID, nil)
	raw := c.page(pathOf(t, address) + "?" + owner.Raw + "=1")
	if raw.Code != http.StatusOK {
		t.Fatalf("the raw share = %d: %s", raw.Code, raw.Body.String())
	}
	if got := raw.Header().Get("Content-Type"); got != "text/plain; charset=utf-8" {
		t.Errorf("the raw share's content type = %q", got)
	}
	body := raw.Body.String()
	if strings.Contains(body, "<pre") || !strings.HasPrefix(body, "# Eight apartments") {
		t.Errorf("the raw share was a page:\n%s", body)
	}

	_, fileAddress := c.mint(picture.ID, nil)
	file := c.page(pathOf(t, fileAddress) + "?" + owner.Raw + "=1")
	if file.Code != http.StatusOK || file.Body.String() != "PNG-MAP" {
		t.Fatalf("the raw shared file = %d %q", file.Code, file.Body.String())
	}
	if got := file.Header().Get("Content-Type"); got != "image/png" {
		t.Errorf("the raw shared file's content type = %q", got)
	}
}

func TestSharesAreListedMaskedAndRevocable(t *testing.T) {
	c := newClient(t)
	document, _ := shared(t, c)
	id, address := c.mint(document.ID, nil)

	var listed struct {
		Shares []struct {
			ID, ArtifactID, Key, Title string
			Live                       bool
		} `json:"shares"`
	}
	c.do(http.MethodGet, "/shares", nil, http.StatusOK, &listed)
	if len(listed.Shares) != 1 {
		t.Fatalf("shares = %+v", listed.Shares)
	}
	row := listed.Shares[0]
	if row.ID != id || row.ArtifactID != document.ID || row.Title != "Eight apartments" ||
		!row.Live {
		t.Fatalf("the share row = %+v", row)
	}

	key := strings.TrimPrefix(pathOf(t, address), owner.SharePath)
	if row.Key == key || !strings.HasSuffix(row.Key, "…") {
		t.Errorf("the listed key is %q", row.Key)
	}

	c.do(http.MethodDelete, "/shares/"+id, nil, http.StatusOK, nil)

	rec := c.page(pathOf(t, address))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("a revoked share = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.Contains(rec.Body.String(), "revoked") {
		t.Errorf("the 404 says it was revoked: %s", rec.Body.String())
	}

	c.do(http.MethodGet, "/shares", nil, http.StatusOK, &listed)
	if len(listed.Shares) != 1 || listed.Shares[0].Live {
		t.Errorf("after revoking, shares = %+v", listed.Shares)
	}

	if rec := record(c.server, authless(http.MethodPost,
		"/artifacts/"+document.ID+"/share")); rec.Code != http.StatusUnauthorized {
		t.Errorf("POST /artifacts/{id}/share with no token = %d", rec.Code)
	}
	if rec := record(c.server, authless(http.MethodGet, "/shares")); rec.Code !=
		http.StatusUnauthorized {
		t.Errorf("GET /shares with no token = %d", rec.Code)
	}
}

func TestASharesTimeRunsOut(t *testing.T) {
	c := newClient(t)
	document, _ := shared(t, c)
	_, address := c.mint(document.ID, map[string]any{
		"expiresAt": time.Now().Add(-time.Minute).UTC().Format(time.RFC3339),
	})
	if rec := c.page(pathOf(t, address)); rec.Code != http.StatusNotFound {
		t.Errorf("an expired share = %d: %s", rec.Code, rec.Body.String())
	}
	_, live := c.mint(document.ID, map[string]any{
		"expiresAt": time.Now().Add(time.Hour).UTC().Format(time.RFC3339),
	})
	if rec := c.page(pathOf(t, live)); rec.Code != http.StatusOK {
		t.Errorf("a share with an hour on it = %d", rec.Code)
	}

	var status struct {
		Shares struct {
			Live int `json:"live"`
		} `json:"shares"`
	}
	c.do(http.MethodGet, "/status", nil, http.StatusOK, &status)
	if status.Shares.Live != 1 {
		t.Errorf("status.shares.live = %d, want 1", status.Shares.Live)
	}
}

func TestAStoredFileRunsSandboxed(t *testing.T) {
	c := newClient(t)
	task, err := c.store.CreateTask("save the page", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range []struct{ name, contentType, policy string }{
		{"saved.html", "text/html", "sandbox"},
		{"menu.pdf", "application/pdf", ""},
	} {
		artifact, err := c.store.AddArtifact(store.ArtifactInput{
			TaskID: task.ID, Kind: store.KindEvidence, Title: file.name,
			Meta: map[string]any{"path": file.name, "contentType": file.contentType},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(c.dir, file.name), []byte("<script>1</script>"), 0o600); err != nil {
			t.Fatal(err)
		}
		_, address := c.mint(artifact.ID, map[string]any{})
		rec := c.page(pathOf(t, address))
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d: %s", file.name, rec.Code, rec.Body.String())
		}
		if got := rec.Header().Get("Content-Security-Policy"); got != file.policy {
			t.Errorf("%s policy = %q, want %q", file.name, got, file.policy)
		}
		if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
			t.Errorf("%s nosniff = %q", file.name, got)
		}
	}
}
