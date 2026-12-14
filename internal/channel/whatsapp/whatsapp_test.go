package whatsapp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"errata-agent/internal/notify"
	"errata-agent/internal/store"
	"errata-agent/internal/twiliostub"
)

const (
	testSID   = "AC00000000000000000000000000000001"
	testToken = "0123456789abcdef0123456789abcdef"
	testPhone = "(555) 010-1234"
)

type twilio struct {
	stub   *twiliostub.Stub
	server *httptest.Server

	failFrom int
	status   int
	body     string
}

func newTwilio(t *testing.T) *twilio {
	t.Helper()
	fake := &twilio{stub: twiliostub.New()}
	fake.server = httptest.NewServer(http.HandlerFunc(
		func(w http.ResponseWriter, r *http.Request) {
			fake.stub.FailFrom(fake.failFrom)
			if fake.status != 0 {
				fake.stub.Answers(fake.status, fake.body)
			}
			fake.stub.ServeHTTP(w, r)
		}))
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *twilio) messages() []url.Values {
	out := []url.Values{}
	for _, said := range f.stub.Asked() {
		form := url.Values{}
		form.Set("To", said.To)
		form.Set("From", said.From)
		form.Set("Body", said.Body)
		for _, address := range said.Media {
			form.Add("MediaUrl", address)
		}
		out = append(out, form)
	}
	return out
}

func (f *twilio) messagesSID(n int) string {
	asked := f.stub.Asked()
	if n >= len(asked) {
		return ""
	}
	return asked[n].SID
}

func (f *twilio) auth() []string {
	out := []string{}
	for _, said := range f.stub.Asked() {
		out = append(out, said.Auth)
	}
	return out
}

func (f *twilio) paths() []string {
	out := []string{}
	for _, said := range f.stub.Asked() {
		out = append(out, twiliostub.Path+said.Account+"/Messages.json")
	}
	return out
}

func channel(t *testing.T, fake *twilio) *Channel {
	t.Helper()
	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	phone := testPhone
	if _, _, err := db.UpdateOwner(store.OwnerUpdate{Phone: &phone}); err != nil {
		t.Fatal(err)
	}
	return &Channel{
		AccountSID: testSID, AuthToken: testToken, APIURL: fake.server.URL,
		PublicURL: "https://tunnel.example", Store: db,
	}
}

func events(t *testing.T, c *Channel, eventType string) []map[string]any {
	t.Helper()
	all, err := c.Store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	out := []map[string]any{}
	for _, event := range all {
		if event.Type != eventType {
			continue
		}
		payload := map[string]any{}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		out = append(out, payload)
	}
	return out
}

func sentSID(out map[string]any) any {
	delivery, _ := out["delivery"].(map[string]any)
	sent, _ := delivery[Name].(map[string]any)
	return sent["sid"]
}

func TestTheMomentsArriveAsMessages(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)

	c.Say(notify.Message("t7",
		"Place the order for 40 units of FW-220 with supplier.example, $499.20 on the "+
			"company card on file, delivered Thursday to the Portland warehouse."))
	c.Say(notify.Message("t7", "There is a CAPTCHA in front of the price list."))

	sent := fake.messages()
	if len(sent) != 2 {
		t.Fatalf("messages = %d: %+v", len(sent), sent)
	}

	if got := sent[0].Get("From"); got != DefaultFrom {
		t.Errorf("From = %q", got)
	}
	if got := sent[0].Get("To"); got != "whatsapp:+15550101234" {
		t.Errorf("To = %q", got)
	}

	body := sent[0].Get("Body")
	if body != "Place the order for 40 units of FW-220 with supplier.example, $499.20 "+
		"on the company card on file, delivered Thursday to the Portland warehouse." {
		t.Errorf("the message = %q", body)
	}
	if got := sent[1].Get("Body"); got != "There is a CAPTCHA in front of the price list." {
		t.Errorf("the second message = %q", got)
	}

	if fake.auth()[0] != testSID+":"+testToken {
		t.Errorf("basic auth = %q", fake.auth()[0])
	}

	out := events(t, c, EventOutbound)
	if len(out) != 2 {
		t.Fatalf("outbound events = %d: %+v", len(out), out)
	}
	if sentSID(out[0]) != fake.messagesSID(0) || out[0]["kind"] != KindMessage ||
		out[0]["taskId"] != "t7" {
		t.Errorf("the outbound event = %+v", out[0])
	}
	if chars, _ := out[1]["chars"].(float64); int(chars) != len([]rune(sent[1].Get("Body"))) {
		t.Errorf("chars = %v for %q", out[1]["chars"], sent[1].Get("Body"))
	}
}

func TestTheWordsARunEndsOnGoOutAsTheyWereWritten(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)

	c.Say(notify.Message("t7", "Lucia at 7:30, Mina at 8, Rosalia's at 8:15."))
	body := fake.messages()[0].Get("Body")
	if body != "Lucia at 7:30, Mina at 8, Rosalia's at 8:15." {
		t.Errorf("the message = %q", body)
	}
}

func TestAMessageWithNoWordsSendsNothing(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)

	c.Say(notify.Message("t8", ""))
	c.Say(notify.Message("t9", "   "))

	if sent := fake.messages(); len(sent) != 0 {
		t.Fatalf("messages = %d: %+v", len(sent), sent)
	}
}

func TestARefusalIsRecordedAndTheTokenIsNotInIt(t *testing.T) {
	fake := newTwilio(t)
	fake.status = http.StatusBadRequest
	fake.body = `{"code":63016,"message":"Failed to send freeform message because you are ` +
		`outside the allowed window","status":400}`
	c := channel(t, fake)

	c.Say(notify.Message("t7", "Which night?"))

	if sent := fake.messages(); len(sent) != 1 {
		t.Fatalf("messages = %d — a refusal is not retried", len(sent))
	}
	failed := events(t, c, EventFailed)
	if len(failed) != 1 {
		t.Fatalf("failure events = %d: %+v", len(failed), failed)
	}
	if status, _ := failed[0]["status"].(float64); int(status) != http.StatusBadRequest {
		t.Errorf("status = %v", failed[0]["status"])
	}
	if message, _ := failed[0]["message"].(string); !strings.Contains(message, "allowed window") {
		t.Errorf("message = %q — Twilio's own words are what the record keeps", message)
	}
	if code, _ := failed[0]["code"].(float64); int(code) != 63016 {
		t.Errorf("code = %v", failed[0]["code"])
	}
	if failed[0]["reason"] != reasons[63016] || failed[0]["channel"] != Name {
		t.Errorf("the failure = %+v", failed[0])
	}
	out := events(t, c, EventOutbound)
	if len(out) != 1 {
		t.Fatalf("outbound events = %+v — the words are on the record once", out)
	}
	if channels, _ := out[0]["channels"].([]any); len(channels) != 0 {
		t.Errorf("a refused message was recorded as carried: %+v", out[0])
	}
	all, err := c.Store.AllEvents()
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range all {
		if strings.Contains(string(event.Payload), testToken) {
			t.Fatalf("the auth token is in the %s event: %s", event.Type, event.Payload)
		}
	}
}

func TestTheTokenIsScrubbedOutOfWhateverIsWrittenDown(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	c.Refuse(map[string]any{"reason": "somebody wrote " + testToken + " down"})
	refused := events(t, c, EventRefused)
	if len(refused) != 1 {
		t.Fatalf("refusals = %d", len(refused))
	}
	if reason, _ := refused[0]["reason"].(string); strings.Contains(reason, testToken) {
		t.Fatalf("the token survived: %q", reason)
	}
}

func TestWithoutCredentialsNothingIsSent(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	c.AccountSID = ""
	if c.On() {
		t.Fatal("a channel with no account thinks it can send")
	}
	c.Say(notify.Message("t1", "?"))
	if len(fake.messages()) != 0 {
		t.Error("an off channel sent something")
	}
	var absent *Channel
	absent.Say(notify.Message("t1", "?"))
	if absent.On() || absent.To() != "" || absent.FromOwner("whatsapp:+15550101234") {
		t.Error("a nil channel answered yes to something")
	}
}

func TestALongAnswerGoesOutInPartsAndTheLogSaysWhichIsWhich(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)

	answer := t82Answer()
	c.Say(notify.Message("t82", answer))

	sent := fake.messages()
	if len(sent) != 2 {
		t.Fatalf("messages = %d, want the answer divided only by the cap", len(sent))
	}
	for index, message := range sent {
		body := message.Get("Body")
		if len(body) > MaxBody {
			t.Errorf("part %d is %d bytes", index+1, len(body))
		}
		if strings.Contains(body, "1/2") || strings.Contains(body, "(part") {
			t.Errorf("part %d carries a marker: %q", index+1, body)
		}
	}
	if strings.Contains(sent[0].Get("Body"), "…") {
		t.Errorf("the first part was cut short: %q", sent[0].Get("Body"))
	}
	if !strings.Contains(sent[0].Get("Body"), "room preparation differ") {
		t.Errorf("the sentence that used to be cut is not whole: %q", sent[0].Get("Body"))
	}

	whole := sent[0].Get("Body") + "\n" + sent[1].Get("Body")
	if !strings.Contains(whole, "https://listings.example/amsterdam/oud-west-studio-1395") {
		t.Errorf("a source never went: %q", whole)
	}

	out := events(t, c, EventOutbound)
	if len(out) != 2 {
		t.Fatalf("outbound events = %d: %+v", len(out), out)
	}
	for index, event := range out {
		if part, _ := event["part"].(float64); int(part) != index+1 {
			t.Errorf("event %d says part %v", index+1, event["part"])
		}
		if parts, _ := event["parts"].(float64); int(parts) != 2 {
			t.Errorf("event %d says parts %v", index+1, event["parts"])
		}
		if chars, _ := event["chars"].(float64); int(chars) != len([]rune(sent[index].Get("Body"))) {
			t.Errorf("event %d says %v characters for a %d-character part",
				index+1, event["chars"], len([]rune(sent[index].Get("Body"))))
		}
		if event["kind"] != KindMessage || event["taskId"] != "t82" {
			t.Errorf("the outbound event = %+v", event)
		}
	}

	first, _ := out[0]["text"].(string)
	second, _ := out[1]["text"].(string)
	if !strings.HasPrefix(first, "1. Zuidas studio") {
		t.Errorf("the first snippet = %q", first)
	}
	if !strings.Contains(second, "https://listings.example/amsterdam/zuidas") {
		t.Errorf("the second snippet = %q", second)
	}
}

func TestAShortMessageIsOnePartOfOne(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	c.Say(notify.Message("t1", "Which night?"))
	out := events(t, c, EventOutbound)
	if len(out) != 1 {
		t.Fatalf("outbound events = %d", len(out))
	}
	part, _ := out[0]["part"].(float64)
	parts, _ := out[0]["parts"].(float64)
	if int(part) != 1 || int(parts) != 1 {
		t.Errorf("part %v of %v", out[0]["part"], out[0]["parts"])
	}
}

func TestEveryPartOfAStoppedMessageHasAnOutcomeOnTheRecord(t *testing.T) {
	fake := newTwilio(t)
	fake.failFrom = 2
	c := channel(t, fake)

	answer := strings.TrimSpace(strings.Repeat(
		strings.Repeat("word ", 300)+"\n\n", 4))
	c.Say(notify.Message("t82", answer))

	if sent := fake.messages(); len(sent) != 2 {
		t.Fatalf("messages = %d — the parts after a refusal went out anyway", len(sent))
	}
	out := events(t, c, EventOutbound)
	if len(out) != 4 {
		t.Fatalf("outbound events = %d, want one per part: %+v", len(out), out)
	}
	for index, one := range out {
		channels, _ := one["channels"].([]any)
		if carried := len(channels) == 1; carried != (index == 0) {
			t.Errorf("part %d is on the record carried by %v", index+1, one["channels"])
		}
	}

	failed := events(t, c, EventFailed)
	if len(failed) != 3 {
		t.Fatalf("failure events = %d, want one per part that did not go: %+v",
			len(failed), failed)
	}
	for index, event := range failed {
		if part, _ := event["part"].(float64); int(part) != index+2 {
			t.Errorf("failure %d says part %v", index+1, event["part"])
		}
		if parts, _ := event["parts"].(float64); int(parts) != 4 {
			t.Errorf("failure %d says parts %v", index+1, event["parts"])
		}
		if event["taskId"] != "t82" || event["kind"] != KindMessage {
			t.Errorf("failure %d = %+v", index+1, event)
		}
		if text, _ := event["text"].(string); strings.TrimSpace(text) == "" {
			t.Errorf("failure %d does not say what the owner did not get: %+v",
				index+1, event)
		}
	}

	if event, _ := failed[0]["error"].(string); event == "" {
		t.Errorf("the refused part does not carry the transport's error: %+v", failed[0])
	}
	for _, event := range failed[1:] {
		reason, _ := event["reason"].(string)
		if !strings.Contains(reason, "not attempted") {
			t.Errorf("a part that was never tried says %q", reason)
		}
		if event["error"] != nil {
			t.Errorf("a part that was never tried blamed the transport: %+v", event)
		}
	}
}

func TestACancellationWithNoWordsOfItsOwnSaysNothing(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)

	long := "compare the three shortlisted rooms on price, deposit and how far each is " +
		"from the office, alongside South Bermondsey and the two in Hackney"
	c.Say(notify.Cancelled("t83", long))
	c.Say(notify.Cancelled("t84", "book a table"))
	if sent := fake.messages(); len(sent) != 0 {
		t.Fatalf("the harness composed a cancellation: %+v", sent)
	}

	c.Say(notify.Moment{
		Kind: KindCancelled, TaskID: "t84",
		Body: "I have stopped looking for a table.",
	})
	sent := fake.messages()
	if len(sent) != 1 || sent[0].Get("Body") != "I have stopped looking for a table." {
		t.Errorf("the cancellation reads %+v", sent)
	}
}

func TestTheSignatureIsOverTheURLAndTheParameters(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	form := url.Values{
		"From": {"whatsapp:+15550101234"}, "To": {DefaultFrom},
		"Body": {"book me a table"}, "MessageSid": {"SM1"},
	}
	requestURL := c.PublicURL + Path
	signature := Signature(testToken, requestURL, form)

	if !c.Signed(signature, requestURL, form) {
		t.Fatal("a request signed the documented way did not pass")
	}

	off := []byte(signature)
	off[0] ^= 1
	if c.Signed(string(off), requestURL, form) {
		t.Error("a signature one byte off passed")
	}

	changed := url.Values{}
	for key, value := range form {
		changed[key] = value
	}
	changed.Set("Body", "book me a tablet")
	if c.Signed(signature, requestURL, changed) {
		t.Error("a body that was not the one signed passed")
	}

	if c.Signed(signature, "https://elsewhere.example"+Path, form) {
		t.Error("a signature over another URL passed")
	}

	c.PublicURL = ""
	if c.Signed(signature, requestURL, form) {
		t.Error("a channel with no public URL accepted a signature")
	}
}

func TestPhonesAreReadAsE164(t *testing.T) {
	for _, c := range []struct{ given, want string }{
		{"(555) 010-1234", "+15550101234"},
		{"555-010-1234", "+15550101234"},
		{"+1 555 010 1234", "+15550101234"},
		{"+44 20 7946 0958", "+442079460958"},
		{"", ""},
		{"   ", ""},
	} {
		if got := E164(c.given); got != c.want {
			t.Errorf("E164(%q) = %q, want %q", c.given, got, c.want)
		}
	}
}

func TestOnlyTheOwnersNumberIsTheOwner(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	for _, from := range []string{"whatsapp:+15550101234", "whatsapp:+1 (555) 010-1234"} {
		if !c.FromOwner(from) {
			t.Errorf("%q is the owner and was not read as one", from)
		}
	}
	for _, from := range []string{"whatsapp:+15550109999", "", DefaultFrom} {
		if c.FromOwner(from) {
			t.Errorf("%q is not the owner and was read as one", from)
		}
	}
}

func TestCredentialsComeFromTheVaultWhenTheEnvironmentHasNone(t *testing.T) {
	const vaultSID, vaultToken = "AC00000000000000000000000000000002", "89abcdef89abcdef89abcdef89abcdef"
	fake := newTwilio(t)
	c := channel(t, fake)
	c.AccountSID, c.AuthToken = "", ""

	if c.On() || c.CredentialSource() != SourceNone {
		t.Fatal("a channel with no account anywhere thinks it has one")
	}
	if _, err := c.Store.SetNamedAccount(IntegrationTwilio, IntegrationTwilio, vaultSID, vaultToken); err != nil {
		t.Fatal(err)
	}
	if !c.On() || c.CredentialSource() != SourceVault {
		t.Fatalf("on = %v, credentials = %q — a credential stored while running is a channel",
			c.On(), c.CredentialSource())
	}

	c.Say(notify.Message("t1", "Which night?"))
	if sent := fake.messages(); len(sent) != 1 {
		t.Fatalf("messages = %d", len(sent))
	}
	if fake.auth()[0] != vaultSID+":"+vaultToken {
		t.Errorf("basic auth = %q", fake.auth()[0])
	}
	if !strings.Contains(fake.paths()[0], vaultSID) {
		t.Errorf("the message went to %q, which is not this account", fake.paths()[0])
	}

	c.Refuse(map[string]any{"reason": "somebody wrote " + vaultToken + " down"})
	if reason, _ := events(t, c, EventRefused)[0]["reason"].(string); strings.Contains(reason, vaultToken) {
		t.Fatalf("a stored token survived into the record: %q", reason)
	}
}

func TestThePublicAddressComesFromTheSettingWhenTheEnvironmentHasNone(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	c.PublicURL = ""
	if c.On() || c.PublicAddress() != "" {
		t.Fatal("a channel that does not know its own address thinks it is on")
	}
	if err := c.Store.SetSetting(SettingPublicURL, "https://stored.example/"); err != nil {
		t.Fatal(err)
	}
	if !c.On() || c.PublicAddress() != "https://stored.example" {
		t.Fatalf("on = %v, address = %q", c.On(), c.PublicAddress())
	}
	form := url.Values{"From": {"whatsapp:+15550101234"}, "Body": {"hello"}, "MessageSid": {"SM1"}}
	requestURL := "https://stored.example" + Path
	if !c.Signed(Signature(testToken, requestURL, form), requestURL, form) {
		t.Error("a request signed over the stored address did not pass")
	}

	c.PublicURL = "https://tunnel.example"
	if c.PublicAddress() != "https://tunnel.example" {
		t.Errorf("address = %q — the environment did not win", c.PublicAddress())
	}
}

func TestAPublicAddressIsHTTPSAndAHost(t *testing.T) {
	for _, c := range []struct{ given, want string }{
		{"https://tunnel.example", "https://tunnel.example"},
		{"  https://tunnel.example/  ", "https://tunnel.example"},
		{"https://tunnel.example/hooks/", "https://tunnel.example/hooks"},
		{"http://tunnel.example", ""},
		{"tunnel.example", ""},
		{"https://", ""},
		{"", ""},
	} {
		got, err := CleanPublicURL(c.given)
		if c.want == "" {
			if err == nil {
				t.Errorf("CleanPublicURL(%q) = %q, want a refusal", c.given, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("CleanPublicURL(%q) = %q, %v; want %q", c.given, got, err, c.want)
		}
	}
}

func TestTheChannelDoesNotImportTheLoop(t *testing.T) {
	sources, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range sources {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), `"errata-agent/internal/core"`) {
			t.Errorf("%s imports the loop", path)
		}
	}
}

func TestAVaultRequestGoesOutAsItsThreeLinesAndAsksForNoReply(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)

	body := "Hostelworld needs the security code for the Visa ending 0042 to reach the " +
		"review page\nhttps://errata.example/vault/ask/" + strings.Repeat("a", 32) +
		"\nThe link works once and expires in 30 minutes."
	c.Say(notify.VaultRequest("t7", body))

	sent := fake.messages()
	if len(sent) != 1 {
		t.Fatalf("messages = %d: %+v", len(sent), sent)
	}
	if got := sent[0].Get("Body"); got != body {
		t.Errorf("the message is %q", got)
	}
	if strings.Contains(sent[0].Get("Body"), "Reply") {
		t.Error("the owner was invited to text their card details back")
	}

	c.Say(notify.VaultRequest("t7", "  "))
	if len(fake.messages()) != 1 {
		t.Error("an empty request was sent")
	}
}

func TestAPictureRidesOnTheMessageAndNotOnTheRecord(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	picture := "https://agent.errata.example/a/" + strings.Repeat("d", 32)

	c.Say(notify.Message("t7",
		"Here is the map. Four of them are within a ten-minute walk of the L.").
		Showing(picture))

	sent := fake.messages()
	if len(sent) != 1 {
		t.Fatalf("messages = %d", len(sent))
	}
	if got := sent[0].Get("MediaUrl"); got != picture {
		t.Errorf("MediaUrl = %q", got)
	}
	if !strings.Contains(sent[0].Get("Body"), "Here is the map") {
		t.Errorf("the message lost its words: %q", sent[0].Get("Body"))
	}

	out := events(t, c, EventOutbound)
	if len(out) != 1 || out[0]["media"] != true {
		t.Fatalf("the outbound event = %+v", out)
	}
	for key, value := range out[0] {
		if text, ok := value.(string); ok && strings.Contains(text, picture) {
			t.Errorf("the event carries the address in %s: %q", key, text)
		}
	}

	c.Say(notify.Message("t8", "It runs out on the 19th."))
	if got := fake.messages()[1].Get("MediaUrl"); got != "" {
		t.Errorf("a message with no picture carries MediaUrl = %q", got)
	}
}

func TestAPictureGoesOnTheFirstPartOfALongAnswer(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	picture := "https://agent.errata.example/a/" + strings.Repeat("e", 32)

	c.Say(notify.Message("t7",
		strings.Repeat("The apartments are spread across three neighbourhoods. ", 60)).
		Showing(picture))

	sent := fake.messages()
	if len(sent) < 2 {
		t.Fatalf("a long answer went out in %d message(s)", len(sent))
	}
	if got := sent[0].Get("MediaUrl"); got != picture {
		t.Errorf("the first part's MediaUrl = %q", got)
	}
	for _, later := range sent[1:] {
		if got := later.Get("MediaUrl"); got != "" {
			t.Errorf("a later part carries the picture again: %q", got)
		}
	}
}

func TestAMessageFromAStepArrivesAsTheWordsThemselves(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)

	c.Say(notify.Message("t97", "you got this"))

	sent := fake.messages()
	if len(sent) != 1 {
		t.Fatalf("messages = %d: %+v", len(sent), sent)
	}
	if got := sent[0].Get("Body"); got != "you got this" {
		t.Errorf("the message = %q — something was added to it", got)
	}
	out := events(t, c, EventOutbound)
	if len(out) != 1 {
		t.Fatalf("outbound = %d: %+v", len(out), out)
	}
	if out[0]["kind"] != KindMessage {
		t.Errorf("kind = %v, want %q", out[0]["kind"], KindMessage)
	}
	if out[0]["taskId"] != "t97" {
		t.Errorf("taskId = %v", out[0]["taskId"])
	}
	if out[0]["text"] != "you got this" {
		t.Errorf("text = %v", out[0]["text"])
	}
}

func TestAnEmptyMessageIsNotSaid(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	c.Say(notify.Message("t97", "   "))
	if sent := fake.messages(); len(sent) != 0 {
		t.Errorf("an empty message was sent: %+v", sent)
	}
}

func TestWhatWillNotBeDoneArrivesAsItWasWritten(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	line := "I can send the 4:55 one; I have no way to send a second message at a set time yet."

	c.Say(notify.Scope("t97", line))

	sent := fake.messages()
	if len(sent) != 1 {
		t.Fatalf("messages = %d: %+v", len(sent), sent)
	}
	if got := sent[0].Get("Body"); got != line {
		t.Errorf("the scope message = %q", got)
	}
	out := events(t, c, EventOutbound)
	if len(out) != 1 || out[0]["kind"] != KindScope {
		t.Errorf("outbound = %+v", out)
	}
}

func TestWithNoChannelWhatWasSaidIsStillWrittenDown(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	c.AccountSID, c.AuthToken = "", ""

	text(c, KindReply, "t9", "Five rail-pass reminders exist, but they are only "+
		"on the Errata Agent calendar.")

	if sent := fake.messages(); len(sent) != 0 {
		t.Fatalf("messages = %d — there is no channel to send on", len(sent))
	}
	said := events(t, c, EventOutbound)
	if len(said) != 1 || said[0]["kind"] != KindReply || said[0]["taskId"] != "t9" {
		t.Fatalf("outbound = %+v", said)
	}
	if text, _ := said[0]["text"].(string); !strings.Contains(text, "rail-pass reminders") {
		t.Errorf("text = %q", text)
	}
	if len(events(t, c, EventFailed)) != 0 {
		t.Error("a message nobody could carry was recorded as one that failed")
	}
}

func TestWhatWentOutIsWrittenDownWhole(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	long := strings.Repeat("the rooms are all the same. ", 40) + "Ask for the courtyard one."

	text(c, KindMessage, "t10", long)

	said := events(t, c, EventOutbound)
	if len(said) != 1 {
		t.Fatalf("outbound = %d: %+v", len(said), said)
	}
	text, _ := said[0]["text"].(string)
	if !strings.Contains(text, "Ask for the courtyard one.") {
		t.Errorf("the tail of a long message was clipped out of the record: %q", text)
	}
}

func TestFetchAsksUnderTheAccountAndNotOnTheRedirect(t *testing.T) {
	var mu sync.Mutex
	presented, carried := "", ""

	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		carried = r.Header.Get("Authorization")
		mu.Unlock()
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("JPEGBYTES"))
	}))
	defer storage.Close()

	away := strings.Replace(storage.URL, "127.0.0.1", "localhost", 1)

	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		presented = r.Header.Get("Authorization")
		mu.Unlock()
		http.Redirect(w, r, away, http.StatusTemporaryRedirect)
	}))
	defer media.Close()

	c := &Channel{AccountSID: testSID, AuthToken: testToken}
	body, kind, err := c.Fetch(context.Background(), media.URL+"/Media/ME1", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "JPEGBYTES" || kind != "image/jpeg" {
		t.Errorf("fetched %q as %q", body, kind)
	}
	mu.Lock()
	defer mu.Unlock()
	if presented == "" {
		t.Error("Twilio was asked for the picture without the account's credentials")
	}
	if carried != "" {
		t.Errorf("the storage the picture is on was sent the credentials: %q", carried)
	}
}

func TestFetchWillNotReadPastTheCeiling(t *testing.T) {
	media := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write(make([]byte, 4096))
	}))
	defer media.Close()

	c := &Channel{AccountSID: testSID, AuthToken: testToken}
	if _, _, err := c.Fetch(context.Background(), media.URL+"/Media/ME2", 1024); err == nil ||
		!strings.Contains(err.Error(), "bigger than") {
		t.Errorf("err = %v", err)
	}
}

func TestFetchWithNoAccountIsRefusedBeforeItAsks(t *testing.T) {
	asked := false
	media := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		asked = true
	}))
	defer media.Close()

	c := &Channel{}
	if _, _, err := c.Fetch(context.Background(), media.URL+"/Media/ME3", 1<<20); err == nil {
		t.Error("a picture was fetched with no credentials to fetch it under")
	}
	if asked {
		t.Error("the address was asked without an account")
	}
}

func TestAMessageIsTakenOnce(t *testing.T) {
	c := channel(t, newTwilio(t))
	if !c.Takes("SM1") {
		t.Fatal("the first time a message arrived it was already taken")
	}
	if c.Takes("SM1") {
		t.Error("a retry was taken a second time")
	}
	if !c.Takes("SM2") {
		t.Error("another message was refused for a retry of the first")
	}

	if !c.Takes("") || !c.Takes("") {
		t.Error("a message with no id was treated as a retry")
	}
}

func TestAMessageWithAPictureSendsItAsMedia(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	picture := "https://agent.errata.example/a/" + strings.Repeat("c", 32)

	c.Say(notify.Message("t120",
		"Two of these look like the part you meant. Which one?").Showing(picture))

	sent := fake.messages()
	if len(sent) != 1 {
		t.Fatalf("messages = %d", len(sent))
	}
	if got := sent[0].Get("MediaUrl"); got != picture {
		t.Errorf("MediaUrl = %q, want the picture the message is about", got)
	}
	if !strings.Contains(sent[0].Get("Body"), "Which one?") {
		t.Errorf("the message lost its words: %q", sent[0].Get("Body"))
	}

	c.Say(notify.Message("t120", "What size?"))
	sent = fake.messages()
	if len(sent) != 2 || sent[1].Get("MediaUrl") != "" {
		t.Errorf("the second message carried %q", sent[1].Get("MediaUrl"))
	}
}
