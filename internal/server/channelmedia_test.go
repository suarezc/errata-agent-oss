package server

import (
	"bytes"
	"image"
	"image/jpeg"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/core"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
	"errata-agent/internal/twiliostub"
)

func onePixelJPEG(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, image.NewRGBA(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func twilioMedia(t *testing.T, name, kind string, body []byte) string {
	t.Helper()
	stub := twiliostub.New().Under(twilioSID, twilioToken)
	path := stub.Holds(name, kind, body)
	server := httptest.NewServer(stub)
	t.Cleanup(server.Close)
	return server.URL + path
}

func (c *client) picture(from, body, sid, address, kind string) *httptest.ResponseRecorder {
	c.t.Helper()
	form := url.Values{
		"From": {from}, "To": {whatsapp.DefaultFrom}, "Body": {body},
		"MessageSid": {sid}, "NumMedia": {"1"},
		"MediaUrl0": {address}, "MediaContentType0": {kind},
	}
	return c.postForm(form, whatsapp.Signature(twilioToken, publicURL+whatsapp.Path, form))
}

func (c *client) loopTurns(t *testing.T) []turnlog.Turn {
	t.Helper()
	turns, err := turnlog.Read(c.dir, turnlog.ChannelPath("loop"))
	if err != nil {
		t.Fatal(err)
	}
	return turns
}

func TestAPictureWithACaptionReachesTheLoopAsOneItem(t *testing.T) {
	body := onePixelJPEG(t)
	c := newClient(t,

		telling("<image image/jpeg/>", "That is the electricity bill.")[0],
		telling("<image image/jpeg/>", "That is the electricity bill.")[1],
		nothingToDo,
	)
	fake := reachable(t, c, &whatsapp.Channel{
		AccountSID: twilioSID, AuthToken: twilioToken, PublicURL: publicURL,
	})
	held := twilioMedia(t, "bill.jpg", "image/jpeg", body)

	if rec := c.picture(ownerFrom, "what do I owe on this?", "SM40",
		held, "image/jpeg"); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()

	fake.saidSomethingLike(t, "That is the electricity bill.")

	inbound := c.channelEvents(t, whatsapp.EventInbound)
	if len(inbound) != 1 || inbound[0]["pictures"] != float64(1) {
		t.Fatalf("the inbound event = %+v", inbound)
	}
	if kinds, _ := inbound[0]["pictureTypes"].([]any); len(kinds) != 1 ||
		kinds[0] != "image/jpeg" {
		t.Fatalf("the inbound event = %+v", inbound[0])
	}
	ids, _ := inbound[0]["pictureArtifacts"].([]any)
	if len(ids) != 1 {
		t.Fatalf("the inbound event = %+v", inbound[0])
	}
	artifact, err := c.store.GetArtifact(ids[0].(string))
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Kind != store.KindSource || artifact.Meta["contentType"] != "image/jpeg" {
		t.Fatalf("the artifact = %+v", artifact)
	}
	rel, _ := artifact.Meta["path"].(string)
	kept, err := os.ReadFile(filepath.Join(c.dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(kept, body) {
		t.Errorf("the file kept %d bytes, the owner sent %d", len(kept), len(body))
	}

	shown := ""
	for _, turn := range c.loopTurns(t) {
		if turn.Kind == turnlog.KindModel && strings.Contains(turn.Prompt, rel) {
			shown = turn.Prompt
		}
	}
	if shown == "" {
		t.Fatalf("no turn was shown the picture:\n%+v", c.loopTurns(t))
	}
	if !strings.Contains(shown, "what do I owe on this?") {
		t.Errorf("the picture reached the model without its caption:\n%s", shown)
	}
	if strings.Count(shown, `<user image=`) != 1 {
		t.Errorf("the message arrived as more than one item:\n%s", shown)
	}
}

func TestACaptionlessPictureIsReadAndNotRefused(t *testing.T) {
	c := newClient(t,
		telling("<image image/jpeg/>", "That is a parking sign.")[0],
		telling("<image image/jpeg/>", "That is a parking sign.")[1],
		nothingToDo,
	)
	fake := reachable(t, c, &whatsapp.Channel{
		AccountSID: twilioSID, AuthToken: twilioToken, PublicURL: publicURL,
	})
	held := twilioMedia(t, "sign.jpg", "image/jpeg", onePixelJPEG(t))

	if rec := c.picture(ownerFrom, "", "SM41", held, "image/jpeg"); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()

	for _, said := range fake.said() {
		if strings.Contains(said, "I read words") {
			t.Fatalf("a picture was refused for having no words on it: %q", said)
		}
	}
	fake.saidSomethingLike(t, "That is a parking sign.")
	if inbound := c.channelEvents(t, whatsapp.EventInbound); len(inbound) != 1 ||
		inbound[0]["pictures"] != float64(1) {
		t.Fatalf("the inbound event = %+v", inbound)
	}
}

func TestAMessageWithNeitherWordsNorMediaIsStillOnTheRecord(t *testing.T) {
	c, _ := phone(t)
	if rec := c.text(ownerFrom, "", "SM42"); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()

	inbound := c.channelEvents(t, whatsapp.EventInbound)
	if len(inbound) != 1 {
		t.Fatalf("the message was dropped whole: %+v", inbound)
	}
	if text, _ := inbound[0]["text"].(string); text != core.NothingReadable {
		t.Errorf("the record says the message carried %q", text)
	}
}

func TestAPinnedLocationArrivesAsWhatItSays(t *testing.T) {
	c, _ := phone(t)
	form := url.Values{
		"From": {ownerFrom}, "To": {whatsapp.DefaultFrom}, "Body": {""},
		"MessageSid": {"SM43"}, "NumMedia": {"0"},
		"Latitude": {"35.7295"}, "Longitude": {"139.7109"},
		"Label": {"Hotel Ikebukuro Garden"}, "Address": {"1-2-3 Ikebukuro, Toshima"},
	}
	rec := c.postForm(form, whatsapp.Signature(twilioToken, publicURL+whatsapp.Path, form))
	if rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()

	inbound := c.channelEvents(t, whatsapp.EventInbound)
	if len(inbound) != 1 {
		t.Fatalf("the pin was dropped: %+v", inbound)
	}
	text, _ := inbound[0]["text"].(string)
	for _, want := range []string{
		"35.7295", "139.7109", "Hotel Ikebukuro Garden", "1-2-3 Ikebukuro, Toshima",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the pin does not say %q: %q", want, text)
		}
	}
}

func TestMediaThisCannotViewStillArrivesAndTheModelAnswersIt(t *testing.T) {
	const aboutThePDF = "That came through as a PDF, which I cannot read yet."
	const aboutTheHuge = "That picture was too big to come through."
	c := newClient(t,

		telling(`wound=`, aboutTheHuge)[0],
		telling(`wound=`, aboutTheHuge)[1],
		telling(`<arrived kind="application/pdf"`, aboutThePDF)[0],
		telling(`<arrived kind="application/pdf"`, aboutThePDF)[1],
		nothingToDo,
	)
	fake := reachable(t, c, &whatsapp.Channel{
		AccountSID: twilioSID, AuthToken: twilioToken, PublicURL: publicURL,
	})
	oversize := make([]byte, core.ArrivalBytes+1)
	for _, one := range []struct {
		what    string
		sid     string
		kind    string
		address string
		says    string
	}{
		{"a PDF", "SM43", "application/pdf",
			twilioMedia(t, "statement.pdf", "application/pdf", []byte("%PDF-1.4")), aboutThePDF},
		{"a picture past the ceiling", "SM44", "image/jpeg",
			twilioMedia(t, "huge.jpg", "image/jpeg", oversize), aboutTheHuge},
	} {
		before := len(fake.said())
		if rec := c.picture(ownerFrom, "", one.sid, one.address,
			one.kind); rec.Code != http.StatusNoContent {
			t.Fatalf("%s: POST = %d: %s", one.what, rec.Code, rec.Body.String())
		}
		c.core.Wait()

		said := fake.said()
		if len(said) <= before {
			t.Fatalf("%s: nothing was said back", one.what)
		}
		if !strings.Contains(said[before], one.says) {
			t.Errorf("%s: answered with %q", one.what, said[before])
		}
	}

	inbound := c.channelEvents(t, whatsapp.EventInbound)
	if len(inbound) != 2 {
		t.Fatalf("what arrived was not read as a message: %+v", inbound)
	}
	kept, _ := inbound[0]["arrived"].([]any)
	first, _ := kept[0].(map[string]any)
	if len(kept) != 1 || first["kind"] != "application/pdf" || first["artifact"] == "" {
		t.Errorf("the PDF is not on the record as it arrived: %+v", inbound[0])
	}
	hurt, _ := inbound[1]["arrived"].([]any)
	second, _ := hurt[0].(map[string]any)
	if len(hurt) != 1 || second["wound"] == "" {
		t.Errorf("the picture that never came did not arrive as the wound: %+v", inbound[1])
	}
}
