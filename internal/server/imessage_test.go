package server

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/channel/imessage"
	"errata-agent/internal/core"
	"errata-agent/internal/linqstub"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const (
	linqKey     = "linq-key-90210"
	linqChat    = "chat-90210"
	ownerHandle = "+15550101234"
)

var linqSecret = linqstub.Secret("a webhook secret for the suite")

type imessages struct {
	stub   *linqstub.Stub
	server *httptest.Server
}

func imessaging(t *testing.T, rules ...model.MockRule) (*client, *imessages) {
	t.Helper()
	c := newClient(t, append(rules, nothingToDo,
		model.MockRule{Reply: "there is no plan in this reply"})...)
	return c, imessaged(t, c)
}

func imessaged(t *testing.T, c *client) *imessages {
	t.Helper()
	fake := &imessages{stub: linqstub.New()}
	fake.server = httptest.NewServer(fake.stub)
	t.Cleanup(fake.server.Close)

	number := ownerPhone
	if _, _, err := c.store.UpdateOwner(store.OwnerUpdate{Phone: &number}); err != nil {
		t.Fatal(err)
	}
	channel := &imessage.Channel{
		APIKey: linqKey, Secret: linqSecret, APIURL: fake.server.URL, Store: c.store,
	}
	c.server.Context().IMessage = channel
	c.core.Reach(channel)
	return fake
}

func (c *client) webhook(body []byte, header http.Header) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest(http.MethodPost, imessage.Path, bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for name, values := range header {
		req.Header.Set(name, values[0])
	}
	rec := httptest.NewRecorder()
	c.server.ServeHTTP(rec, req)
	return rec
}

func (c *client) linq(body []byte) *httptest.ResponseRecorder {
	c.t.Helper()
	return c.webhook(body, linqstub.Sign(linqSecret, eventIn(c.t, body), time.Now(), body))
}

func eventIn(t *testing.T, body []byte) string {
	t.Helper()
	event, err := imessage.Parse(body)
	if err != nil {
		t.Fatal(err)
	}
	return event.ID
}

func (fake *imessages) told(t *testing.T, c *client, text string) linqstub.Sent {
	t.Helper()
	before := len(fake.stub.Sent())
	c.server.Context().IMessage.Say(notify.Message("t1", text))
	sent := fake.stub.Sent()
	if len(sent) != before+1 {
		t.Fatalf("one message went out as %+v", sent)
	}
	return sent[len(sent)-1]
}

func TestAniMessageFromTheOwnerIsReadAndMarkedRead(t *testing.T) {
	c, fake := imessaging(t)

	body := linqstub.Received("event-1", linqChat, "message-1", ownerHandle,
		"Book me the 9:40 to Boston")
	if rec := c.linq(body); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()

	inbound := c.channelEvents(t, imessage.EventInbound)
	if len(inbound) != 1 || inbound[0]["channel"] != imessage.Name ||
		inbound[0]["text"] != "Book me the 9:40 to Boston" {
		t.Fatalf("the inbound event = %+v", inbound)
	}
	if inbound[0]["sid"] != "message-1" || inbound[0]["kind"] != core.InboundLoop {
		t.Errorf("the inbound event = %+v", inbound[0])
	}

	if reads := fake.stub.Reads(); len(reads) != 1 || reads[0].ChatID != linqChat {
		t.Errorf("the owner's chat was marked read %+v", fake.stub.Reads())
	}
	if typed := fake.stub.Typed(); len(typed) != 0 {
		t.Errorf("typing ran as %+v, but nothing was written to the owner", typed)
	}
	read := c.channelEvents(t, imessage.EventRead)
	if len(read) != 1 || read[0]["by"] != imessage.ByAgent {
		t.Fatalf("the read event = %+v", read)
	}

	rows, err := c.store.Messages("", 10)
	if err != nil {
		t.Fatal(err)
	}
	said := []store.Message{}
	for _, row := range rows {
		if row.Author == store.AuthorOwner {
			said = append(said, row)
		}
	}
	if len(said) != 1 || said[0].Channel != imessage.Name ||
		said[0].Body != "Book me the 9:40 to Boston" {
		t.Fatalf("the said rows = %+v", rows)
	}
}

func TestAWebhookWithNoGoodSignatureIsRefused(t *testing.T) {
	c, _ := imessaging(t)
	body := linqstub.Received("event-1", linqChat, "message-1", ownerHandle, "Hello")

	for what, header := range map[string]http.Header{
		"nothing":        {},
		"another secret": linqstub.Sign(linqstub.Secret("another"), "event-1", time.Now(), body),
		"long ago":       linqstub.Sign(linqSecret, "event-1", time.Now().Add(-time.Hour), body),
	} {
		if rec := c.webhook(body, header); rec.Code != http.StatusForbidden {
			t.Errorf("%s answered %d", what, rec.Code)
		}
	}
	c.core.Wait()
	if inbound := c.channelEvents(t, imessage.EventInbound); len(inbound) != 0 {
		t.Fatalf("an unsigned webhook was read: %+v", inbound)
	}
	if refused := c.channelEvents(t, imessage.EventRefused); len(refused) != 3 {
		t.Errorf("the refusals = %+v", refused)
	}
}

func TestAMessageFromAnotherHandleIsRefused(t *testing.T) {
	c, _ := imessaging(t)

	body := linqstub.Received("event-1", linqChat, "message-1", "+15550109999", "Hello")
	if rec := c.linq(body); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d", rec.Code)
	}
	c.core.Wait()

	if inbound := c.channelEvents(t, imessage.EventInbound); len(inbound) != 0 {
		t.Fatalf("it was read: %+v", inbound)
	}
	refused := c.channelEvents(t, imessage.EventRefused)
	if len(refused) != 1 || refused[0]["reason"] != "not the owner's handle" {
		t.Fatalf("the refusal = %+v", refused)
	}
	if refused[0]["from"] != "+•••••••9999" {
		t.Errorf("the refusal keeps the sender as %q", refused[0]["from"])
	}
}

func TestTheSameMessageTwiceIsReadOnce(t *testing.T) {
	c, _ := imessaging(t)

	if rec := c.linq(linqstub.Received("event-1", linqChat, "message-1", ownerHandle,
		"Only once")); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d", rec.Code)
	}
	c.core.Wait()

	if rec := c.linq(linqstub.Received("event-2", linqChat, "message-1", ownerHandle,
		"Only once")); rec.Code != http.StatusNoContent {
		t.Fatalf("the second POST = %d", rec.Code)
	}
	c.core.Wait()

	if inbound := c.channelEvents(t, imessage.EventInbound); len(inbound) != 1 {
		t.Fatalf("the inbound events = %+v", inbound)
	}
}

func TestAnEventTypeThisBuildDoesNotReadIsOnTheRecord(t *testing.T) {
	c, _ := imessaging(t)

	body := linqstub.Receipt(imessage.MessageSent, "event-1", linqChat, "message-1",
		"2026-09-21T15:04:05Z")
	if rec := c.linq(body); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d", rec.Code)
	}
	c.core.Wait()

	skipped := c.channelEvents(t, imessage.EventSkipped)
	if len(skipped) != 1 || skipped[0]["type"] != imessage.MessageSent {
		t.Fatalf("the skipped event = %+v", skipped)
	}
	if inbound := c.channelEvents(t, imessage.EventInbound); len(inbound) != 0 {
		t.Errorf("it reached the loop: %+v", inbound)
	}
}

func TestTheReceiptsForWhatWeSentAreOnTheRecord(t *testing.T) {
	c, fake := imessaging(t)

	fake.told(t, c, "The chat is open.")
	sent := fake.told(t, c, "The 9:40 to Boston is booked.")
	if sent.ID == "" {
		t.Fatalf("the send answered no message id: %+v", sent)
	}

	const at = "2026-09-21T15:04:05Z"
	if rec := c.linq(linqstub.Receipt(imessage.MessageDelivered, "event-1",
		sent.ChatID, sent.ID, at)); rec.Code != http.StatusNoContent {
		t.Fatalf("the delivered POST = %d", rec.Code)
	}
	if rec := c.linq(linqstub.Receipt(imessage.MessageRead, "event-2",
		sent.ChatID, sent.ID, at)); rec.Code != http.StatusNoContent {
		t.Fatalf("the read POST = %d", rec.Code)
	}
	if rec := c.linq(linqstub.Failed("event-3", sent.ChatID, sent.ID, 4006, 100001,
		"Message send timed out")); rec.Code != http.StatusNoContent {
		t.Fatalf("the failed POST = %d", rec.Code)
	}
	c.core.Wait()

	delivered := c.channelEvents(t, imessage.EventDelivered)
	if len(delivered) != 1 || delivered[0]["messageId"] != sent.ID ||
		delivered[0]["at"] != at {
		t.Fatalf("the delivered event = %+v", delivered)
	}
	owner := []map[string]any{}
	for _, one := range c.channelEvents(t, imessage.EventRead) {
		if one["by"] == imessage.ByOwner {
			owner = append(owner, one)
		}
	}
	if len(owner) != 1 || owner[0]["at"] != at {
		t.Fatalf("the read events = %+v", c.channelEvents(t, imessage.EventRead))
	}
	if owner[0]["text"] != "The 9:40 to Boston is booked." {
		t.Errorf("the read event names no message of ours: %+v", owner[0])
	}
	failed := c.channelEvents(t, imessage.EventFailed)
	if len(failed) != 1 {
		t.Fatalf("the failed events = %+v", failed)
	}
	if code, _ := failed[0]["code"].(float64); int(code) != 4006 {
		t.Errorf("the failure = %+v", failed[0])
	}
	if inbound := c.channelEvents(t, imessage.EventInbound); len(inbound) != 0 {
		t.Errorf("a receipt reached the loop: %+v", inbound)
	}
}

func TestATapbackFromTheOwnerRidesIntoTheLoop(t *testing.T) {
	c, fake := imessaging(t)

	fake.told(t, c, "The chat is open.")
	sent := fake.told(t, c, "The 9:40 to Boston is booked.")

	body := linqstub.Reaction(imessage.ReactionAdded, "event-1", sent.ChatID, sent.ID,
		ownerHandle, imessage.TapbackLove, "", false)
	if rec := c.linq(body); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d", rec.Code)
	}
	c.core.Wait()

	reaction := c.channelEvents(t, imessage.EventReaction)
	if len(reaction) != 1 || reaction[0]["by"] != imessage.ByOwner ||
		reaction[0]["tapback"] != imessage.TapbackLove ||
		reaction[0]["operation"] != imessage.OperationAdd {
		t.Fatalf("the reaction event = %+v", reaction)
	}
	inbound := c.channelEvents(t, imessage.EventInbound)
	if len(inbound) != 1 {
		t.Fatalf("the inbound events = %+v", inbound)
	}
	text, _ := inbound[0]["text"].(string)
	if !strings.Contains(text, "Tapback: love") ||
		!strings.Contains(text, "The 9:40 to Boston is booked.") {
		t.Fatalf("the owner's tapback reached the loop as %q", text)
	}
	if inbound[0]["sid"] != nil {
		t.Errorf("a tapback was filed as a message of its own: %+v", inbound[0])
	}
}

func TestOurOwnTapbackDoesNotComeBackIntoTheLoop(t *testing.T) {
	c, _ := imessaging(t)

	body := linqstub.Reaction(imessage.ReactionAdded, "event-1", linqChat, "message-1",
		"+12025551234", imessage.TapbackLike, "", true)
	if rec := c.linq(body); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d", rec.Code)
	}
	c.core.Wait()

	reaction := c.channelEvents(t, imessage.EventReaction)
	if len(reaction) != 1 || reaction[0]["by"] != imessage.ByAgent {
		t.Fatalf("the reaction event = %+v", reaction)
	}
	if inbound := c.channelEvents(t, imessage.EventInbound); len(inbound) != 0 {
		t.Fatalf("our own tapback reached the loop: %+v", inbound)
	}
}

func TestAPictureOnAniMessageArrivesForTheModel(t *testing.T) {
	const answer = "That is the electricity bill."
	c := newClient(t,
		telling("<image image/jpeg/>", answer)[0],
		telling("<image image/jpeg/>", answer)[1],
		nothingToDo,
	)
	fake := imessaged(t, c)
	held := fake.server.URL + fake.stub.Holds("bill.jpg", "image/jpeg", onePixelJPEG(t))

	body := linqstub.Received("event-1", linqChat, "message-1", ownerHandle, "What do I owe?",
		linqstub.Part{URL: held, Value: "image/jpeg"})
	if rec := c.linq(body); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()

	inbound := c.channelEvents(t, imessage.EventInbound)
	if len(inbound) != 1 || inbound[0]["pictures"] != float64(1) {
		t.Fatalf("the inbound event = %+v", inbound)
	}
	if kinds, _ := inbound[0]["pictureTypes"].([]any); len(kinds) != 1 ||
		kinds[0] != "image/jpeg" {
		t.Fatalf("the inbound event = %+v", inbound[0])
	}
	if text, _ := inbound[0]["text"].(string); text != "What do I owe?" {
		t.Errorf("the caption = %q", text)
	}
	if answered := linqstub.Bodies(fake.stub.Sent()); len(answered) == 0 ||
		!strings.Contains(strings.Join(answered, "\n"), answer) {
		t.Errorf("what went back = %q", answered)
	}
}

func TestAVideoPastThePictureLimitArrivesWholeForTheOwner(t *testing.T) {
	const answer = "That is the clip from the ad."
	clip := bytes.Repeat([]byte{0, 0, 0, 0x20, 'f', 't', 'y', 'p'}, 6<<20/8)
	seen := fmt.Sprintf(`<arrived kind="video/mp4" bytes="%d"`, len(clip))
	c := newClient(t, telling(seen, answer)[0], telling(seen, answer)[1], nothingToDo)
	fake := imessaged(t, c)
	held := fake.server.URL + fake.stub.Holds("ad.mp4", "video/mp4", clip)

	body := linqstub.Received("event-1", linqChat, "message-1", ownerHandle, "Watch this",
		linqstub.Part{URL: held, Value: "video/mp4"})
	if rec := c.linq(body); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()

	if answered := linqstub.Bodies(fake.stub.Sent()); len(answered) == 0 ||
		!strings.Contains(strings.Join(answered, "\n"), answer) {
		t.Errorf("what went back = %q", answered)
	}
}

func TestTheWebhookIsNotThereWithNoChannel(t *testing.T) {
	c := newClient(t, nothingToDo)
	body := linqstub.Received("event-1", linqChat, "message-1", ownerHandle, "Hello")
	rec := c.webhook(body, linqstub.Sign(linqSecret, "event-1", time.Now(), body))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("POST = %d", rec.Code)
	}
}

func TestABodyThatIsNotAWebhookIsRefusedAsOne(t *testing.T) {
	c, _ := imessaging(t)
	body := []byte(`{"api_version":"v3"}`)
	rec := c.webhook(body, linqstub.Sign(linqSecret, "event-9", time.Now(), body))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("POST = %d", rec.Code)
	}
	if refused := c.channelEvents(t, imessage.EventRefused); len(refused) != 1 {
		t.Fatalf("the refusals = %+v", refused)
	}
}

func TestAnEditedMessageReachesTheLoopAsTheNewWording(t *testing.T) {
	c, _ := imessaging(t)

	if rec := c.linq(linqstub.Received("event-1", linqChat, "message-1", ownerHandle,
		"Book me the 9:40 to Boston")); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d", rec.Code)
	}
	c.core.Wait()

	if rec := c.linq(linqstub.Edited("event-2", linqChat, "message-1", ownerHandle,
		"Book me the 10:40 instead", 0, false)); rec.Code != http.StatusNoContent {
		t.Fatalf("the edit POST = %d", rec.Code)
	}
	c.core.Wait()

	edited := c.channelEvents(t, imessage.EventEdited)
	if len(edited) != 1 || edited[0]["messageId"] != "message-1" ||
		edited[0]["by"] != imessage.ByOwner {
		t.Fatalf("the edited event = %+v", edited)
	}
	if edited[0]["text"] != "Book me the 10:40 instead" ||
		edited[0]["was"] != "Book me the 9:40 to Boston" {
		t.Fatalf("the edited event = %+v", edited[0])
	}
	inbound := c.channelEvents(t, imessage.EventInbound)
	if len(inbound) != 2 {
		t.Fatalf("the inbound events = %+v", inbound)
	}
	text, _ := inbound[1]["text"].(string)
	if !strings.Contains(text, "Book me the 10:40 instead") ||
		!strings.Contains(text, "Book me the 9:40 to Boston") {
		t.Fatalf("the edit reached the loop as %q", text)
	}
	if inbound[1]["sid"] != nil {
		t.Errorf("an edit was filed as a message of its own: %+v", inbound[1])
	}
	if skipped := c.channelEvents(t, imessage.EventSkipped); len(skipped) != 0 {
		t.Errorf("the edit was skipped: %+v", skipped)
	}
}

func TestOurOwnEditDoesNotComeBackIntoTheLoop(t *testing.T) {
	c, _ := imessaging(t)

	if rec := c.linq(linqstub.Edited("event-1", linqChat, "message-1", "+12025551234",
		"The 10:40 is booked.", 0, true)); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d", rec.Code)
	}
	c.core.Wait()

	if inbound := c.channelEvents(t, imessage.EventInbound); len(inbound) != 0 {
		t.Fatalf("our own edit reached the loop: %+v", inbound)
	}
	skipped := c.channelEvents(t, imessage.EventSkipped)
	if len(skipped) != 1 || skipped[0]["reason"] != "this line edited it" {
		t.Fatalf("the skipped event = %+v", skipped)
	}
}

func TestAMessageInAGroupChatIsReadAndTheGroupIsNotMarkedRead(t *testing.T) {
	c, fake := imessaging(t)

	body := linqstub.ReceivedOn("event-1", "group-1", "message-1", ownerHandle,
		"Anyone free Friday?", linqstub.Chat{Group: true})
	if rec := c.linq(body); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d", rec.Code)
	}
	c.core.Wait()

	if inbound := c.channelEvents(t, imessage.EventInbound); len(inbound) != 1 {
		t.Fatalf("the group message was dropped: %+v", inbound)
	}
	if reads := fake.stub.Reads(); len(reads) != 0 {
		t.Fatalf("the group chat was marked read: %+v", reads)
	}
	if read := c.channelEvents(t, imessage.EventRead); len(read) != 0 {
		t.Fatalf("the record says the group chat was read: %+v", read)
	}
	skipped := c.channelEvents(t, imessage.EventSkipped)
	if len(skipped) != 1 || skipped[0]["group"] != true {
		t.Fatalf("the skipped event = %+v", skipped)
	}
}

func TestABodyThatCannotBeReadAsksLinqToTryAgain(t *testing.T) {
	c, _ := imessaging(t)

	req := httptest.NewRequest(http.MethodPost, imessage.Path, brokenBody{})
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	c.server.ServeHTTP(rec, req)

	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("POST = %d, and Linq retries nothing else", rec.Code)
	}
	refused := c.channelEvents(t, imessage.EventRefused)
	if len(refused) != 1 || refused[0]["reason"] != "the request body could not be read" {
		t.Fatalf("the refusals = %+v", refused)
	}
}

type brokenBody struct{}

func (brokenBody) Read([]byte) (int, error) { return 0, errors.New("the wire went away") }

func TestAReplyToTheOwnerTypesUntilItIsDelivered(t *testing.T) {
	c, fake := imessaging(t,
		model.MockRule{When: "Book me the 9:40", Times: 1, Call: model.Calls(schema.TellTool,
			`{"messages":[{"text":"Booked the 9:40 to Boston.","attach":null}]}`)},
		model.MockRule{When: "Book me the 9:40", Times: 1, Reply: ""})

	body := linqstub.Received("event-1", linqChat, "message-1", ownerHandle,
		"Book me the 9:40 to Boston")
	if rec := c.linq(body); rec.Code != http.StatusNoContent {
		t.Fatalf("POST = %d: %s", rec.Code, rec.Body.String())
	}
	c.core.Wait()

	typed := fake.stub.Typed()
	if len(typed) != 1 || typed[0].ChatID != linqChat || typed[0].Stopped {
		t.Fatalf("typing ran as %+v, want one start that the message clears", typed)
	}
	if sent := fake.stub.Sent(); len(sent) != 1 {
		t.Fatalf("sent = %+v", sent)
	}
	started := c.channelEvents(t, imessage.EventTypingStarted)
	if len(started) != 1 || started[0]["why"] != notify.TypingTellStreaming ||
		started[0]["chatId"] != linqChat {
		t.Errorf("%s = %+v", imessage.EventTypingStarted, started)
	}
	stopped := c.channelEvents(t, imessage.EventTypingStopped)
	if len(stopped) != 1 || stopped[0]["why"] != notify.TypingDelivered {
		t.Errorf("%s = %+v", imessage.EventTypingStopped, stopped)
	}
}
