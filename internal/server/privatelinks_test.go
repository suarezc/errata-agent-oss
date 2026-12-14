package server

import (
	"errors"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/owner"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

// attachClient is a loop client whose model attaches a PDF already on the
// record when the owner says "send me the rooms".
func attachClient(t *testing.T) (*client, *texts, store.Artifact) {
	t.Helper()
	dir := t.TempDir()
	db, err := store.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	task, err := db.CreateTask("print the two rooms", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	pdf, err := db.AddArtifact(store.ArtifactInput{
		TaskID: task.ID, Kind: store.KindPDF, Title: "The two rooms",
		Meta: map[string]any{"path": "rooms.pdf", "contentType": "application/pdf"},
	})
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := os.WriteFile(filepath.Join(dir, "rooms.pdf"), []byte("%PDF-ROOMS"), 0o600); err != nil {
		t.Fatal(err)
	}

	c := newClientIn(t, dir,
		model.DeskWrites(map[string]string{"$DOC": "A day."}),
		model.MockRule{
			When: "send me the rooms", Unless: "<call_output>", Times: 1,
			Call: model.Calls(schema.TellTool,
				`{"messages":[{"text":"Here are the two rooms.","attach":"`+pdf.ID+`"}]}`),
		},
		model.MockRule{When: "send me the rooms", Times: 1, Reply: ""})
	phone := reachable(t, c, &whatsapp.Channel{
		AccountSID: twilioSID, AuthToken: twilioToken, PublicURL: publicURL,
	})
	return c, phone, pdf
}

func TestATellAttachLinkOpensOnlyForTheSignedInOwner(t *testing.T) {
	c, phone, pdf := attachClient(t)
	c.say("send me the rooms")
	c.core.Wait()

	media := c.channelEvents(t, notify.EventMedia)
	if len(media) != 1 {
		t.Fatalf("%s = %+v", notify.EventMedia, media)
	}
	id, _ := media[0]["share"].(string)
	private, err := c.store.GetShare(id)
	if err != nil {
		t.Fatalf("the owner's link %q: %v", id, err)
	}
	if private.Scope != store.ShareOwner || private.ArtifactID != pdf.ID {
		t.Fatalf("the owner's link = %+v", private)
	}
	for _, shown := range phone.showed() {
		if strings.Contains(shown, private.Key) {
			t.Errorf("the carrier was handed the owner's link: %s", shown)
		}
	}

	path := owner.SharePath + private.Key
	anonymous := record(c.server, authless(http.MethodGet, path))
	if anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("the owner's link with no sign-in = %d", anonymous.Code)
	}
	if strings.Contains(anonymous.Body.String(), "%PDF-ROOMS") {
		t.Fatal("the owner's link served the file with no sign-in")
	}
	if !strings.Contains(anonymous.Body.String(), `name="code"`) {
		t.Errorf("the owner's link with no sign-in did not ask for the code:\n%s",
			anonymous.Body.String())
	}

	signed := c.page(path)
	if signed.Code != http.StatusOK || signed.Body.String() != "%PDF-ROOMS" {
		t.Fatalf("the owner's link signed in = %d %q", signed.Code, signed.Body.String())
	}
	if got := signed.Header().Get("Cache-Control"); !strings.Contains(got, "no-store") {
		t.Errorf("the owner's link is cacheable: %q", got)
	}
}

func TestTheCarrierFetchesTheAttachmentWithinItsWindowAndEachFetchIsRecorded(t *testing.T) {
	c, phone, pdf := attachClient(t)
	c.say("send me the rooms")
	c.core.Wait()

	shown := phone.showed()
	if len(shown) != 1 {
		t.Fatalf("Twilio was handed %v", shown)
	}
	media := c.channelEvents(t, notify.EventMedia)
	carrierID, _ := media[0]["carrier"].(string)
	carrier, err := c.store.GetShare(carrierID)
	if err != nil || carrier.Scope != store.ShareCarrier || carrier.ExpiresAt == nil {
		t.Fatalf("the carrier's address = %+v (%v)", carrier, err)
	}
	if !strings.Contains(shown[0], carrier.Key) {
		t.Fatalf("Twilio was handed %q, not the carrier's address", shown[0])
	}

	fetched := record(c.server, authless(http.MethodGet, pathOf(t, shown[0])))
	if fetched.Code != http.StatusOK || fetched.Body.String() != "%PDF-ROOMS" {
		t.Fatalf("the carrier's fetch = %d %q", fetched.Code, fetched.Body.String())
	}
	opened, err := c.store.EventsOfType(owner.EventShareOpened, 10)
	if err != nil || len(opened) != 1 {
		t.Fatalf("%s = %+v (%v)", owner.EventShareOpened, opened, err)
	}
	if opened[0].ArtifactID == nil || *opened[0].ArtifactID != pdf.ID || !strings.Contains(string(opened[0].Payload), carrier.ID) {
		t.Errorf("the fetch was recorded as %+v", opened[0])
	}
	if strings.Contains(string(opened[0].Payload), carrier.Key) {
		t.Errorf("the fetch's record carries the key: %s", opened[0].Payload)
	}

	was := owner.Now
	owner.Now = func() time.Time { return time.Now().Add(-owner.CarrierWindow - time.Minute) }
	stale, err := owner.Carrier(c.store, pdf.ID)
	owner.Now = was
	if err != nil {
		t.Fatal(err)
	}
	late := record(c.server, authless(http.MethodGet,
		pathOf(t, owner.ShareRawURL(c.store, stale.Key))))
	if late.Code != http.StatusNotFound || strings.Contains(late.Body.String(), "%PDF-ROOMS") {
		t.Errorf("a carrier's address past its window = %d %q", late.Code, late.Body.String())
	}
	if opened, _ := c.store.EventsOfType(owner.EventShareOpened, 10); len(opened) != 1 {
		t.Errorf("a refused fetch was recorded as opened: %+v", opened)
	}
}

func typingFrom(server *Server, code, next string) *httptest.ResponseRecorder {
	form := url.Values{"code": {code}, "next": {next}}
	req := httptest.NewRequest(http.MethodPost, owner.Path, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return record(server, req)
}

func TestSigningInFromAPrivateLinkLandsBackOnIt(t *testing.T) {
	c := newClient(t)
	_, picture := shared(t, c)
	link, err := owner.Private(c.store, picture.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	path := owner.SharePath + link.Key + "?" + owner.Raw + "=1"

	asked := get(c.server, path)
	if asked.Code != http.StatusUnauthorized {
		t.Fatalf("the private link with no sign-in = %d", asked.Code)
	}
	found := regexp.MustCompile(`name="next" value="([^"]*)"`).FindStringSubmatch(asked.Body.String())
	if found == nil || html.UnescapeString(found[1]) != path {
		t.Fatalf("the sign-in form does not return to the link:\n%s", asked.Body.String())
	}
	next := html.UnescapeString(found[1])

	wrong := typingFrom(c.server, "000000", next)
	if wrong.Code != http.StatusUnauthorized || !strings.Contains(wrong.Body.String(), `name="next"`) {
		t.Errorf("a wrong code dropped the way back: %d\n%s", wrong.Code, wrong.Body.String())
	}

	code, _, err := owner.MintCode(c.store)
	if err != nil {
		t.Fatal(err)
	}
	in := typingFrom(c.server, code, next)
	if in.Code != http.StatusSeeOther || in.Header().Get("Location") != path {
		t.Fatalf("signing in landed on %q (%d), want %q", in.Header().Get("Location"), in.Code, path)
	}
	opened := record(c.server, with(cookieIn(t, in), http.MethodGet, in.Header().Get("Location")))
	if opened.Code != http.StatusOK || opened.Body.String() != "PNG-MAP" {
		t.Errorf("the link after signing in = %d %q", opened.Code, opened.Body.String())
	}

	for _, elsewhere := range []string{"https://evil.example/a/x", "//evil.example/a/x",
		"/o/vault", "/a/../o/vault", "/vault", "/a/\\evil.example", "a/x", ""} {
		code, _, err := owner.MintCode(c.store)
		if err != nil {
			t.Fatal(err)
		}
		rec := typingFrom(c.server, code, elsewhere)
		if got := rec.Header().Get("Location"); rec.Code != http.StatusSeeOther || got != owner.Path {
			t.Errorf("next %q landed on %q (%d), want %q", elsewhere, got, rec.Code, owner.Path)
		}
	}
}

func TestAPublicShareAlwaysExpires(t *testing.T) {
	c := newClient(t)
	document, _ := shared(t, c)

	var made struct {
		Scope     string `json:"scope"`
		ExpiresAt string `json:"expiresAt"`
		URL       string `json:"url"`
	}
	c.do(http.MethodPost, "/artifacts/"+document.ID+"/share",
		map[string]any{"public": true}, http.StatusOK, &made)
	if made.Scope != store.SharePublic || made.ExpiresAt == "" {
		t.Fatalf("a public share = %+v", made)
	}
	until, err := time.Parse(time.RFC3339, made.ExpiresAt)
	if err != nil || time.Until(until) > owner.PublicWindow ||
		time.Until(until) < owner.PublicWindow-time.Hour {
		t.Errorf("a public share with no expiry named lasts until %s", made.ExpiresAt)
	}
	if rec := record(c.server, authless(http.MethodGet, pathOf(t, made.URL))); rec.Code != http.StatusOK {
		t.Errorf("a public share with no sign-in = %d", rec.Code)
	}

	c.do(http.MethodPost, "/artifacts/"+document.ID+"/share", nil, http.StatusOK, &made)
	if made.Scope != store.ShareOwner {
		t.Errorf("a share with nothing asked = %+v, want the owner's", made)
	}
	if rec := record(c.server, authless(http.MethodGet, pathOf(t, made.URL))); rec.Code != http.StatusUnauthorized {
		t.Errorf("a share with nothing asked, with no sign-in = %d", rec.Code)
	}

	if _, err := c.store.AddShare(document.ID, strings.Repeat("e", 32), store.SharePublic, ""); !errors.Is(err, store.ErrShareNeedsExpiry) {
		t.Errorf("a public share with no expiry was answered %v", err)
	}
}

// Linq checks a media address with HEAD before it fetches it.
func TestTheCarrierAddressAnswersHeadWithNoSignIn(t *testing.T) {
	c, phone, _ := attachClient(t)
	c.say("send me the rooms")
	c.core.Wait()

	shown := phone.showed()
	if len(shown) != 1 {
		t.Fatalf("Twilio was handed %v", shown)
	}
	path := pathOf(t, shown[0])
	checked := record(c.server, authless(http.MethodHead, path))
	if checked.Code != http.StatusOK {
		t.Fatalf("HEAD on the carrier's address = %d %q", checked.Code, checked.Body.String())
	}
	if got := checked.Header().Get("Content-Type"); got != "application/pdf" {
		t.Errorf("HEAD on the carrier's address names %q", got)
	}
	fetched := record(c.server, authless(http.MethodGet, path))
	if fetched.Code != http.StatusOK || fetched.Body.String() != "%PDF-ROOMS" {
		t.Fatalf("the fetch after HEAD = %d %q", fetched.Code, fetched.Body.String())
	}
	opened, err := c.store.EventsOfType(owner.EventShareOpened, 10)
	if err != nil || len(opened) != 2 {
		t.Fatalf("%s = %+v (%v)", owner.EventShareOpened, opened, err)
	}

	media := c.channelEvents(t, notify.EventMedia)
	id, _ := media[0]["share"].(string)
	private, err := c.store.GetShare(id)
	if err != nil {
		t.Fatal(err)
	}
	if rec := record(c.server, authless(http.MethodHead, owner.SharePath+private.Key)); rec.Code != http.StatusUnauthorized {
		t.Errorf("HEAD on the owner's link with no sign-in = %d", rec.Code)
	}
}

func TestHeadDoesNotUseUpAOnceShare(t *testing.T) {
	c := newClient(t)
	_, picture := shared(t, c)
	until := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	once, err := c.store.AddShareOnce(picture.ID, strings.Repeat("f", 32), until)
	if err != nil {
		t.Fatal(err)
	}
	path := owner.SharePath + once.Key + "?" + owner.Raw + "=1"
	if rec := record(c.server, authless(http.MethodHead, path)); rec.Code != http.StatusOK {
		t.Fatalf("HEAD on a once share = %d", rec.Code)
	}
	if rec := record(c.server, authless(http.MethodGet, path)); rec.Code != http.StatusOK || rec.Body.String() != "PNG-MAP" {
		t.Fatalf("GET after HEAD on a once share = %d %q", rec.Code, rec.Body.String())
	}
	if rec := record(c.server, authless(http.MethodGet, path)); rec.Code != http.StatusNotFound {
		t.Errorf("a second GET on a once share = %d", rec.Code)
	}
}
