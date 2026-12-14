package imessage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"errata-agent/internal/linqstub"
	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

const (
	testKey   = "linq-key-90210"
	testPhone = "(555) 010-1234"
	ownerE164 = "+15550101234"
)

var testSecret = linqstub.Secret("thirty-two-bytes-of-webhook-secret")

type linq struct {
	stub   *linqstub.Stub
	server *httptest.Server
}

func newLinq(t *testing.T) *linq {
	t.Helper()
	fake := &linq{stub: linqstub.New()}
	fake.server = httptest.NewServer(fake.stub)
	t.Cleanup(fake.server.Close)
	return fake
}

func channel(t *testing.T, fake *linq) *Channel {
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
	return &Channel{APIKey: testKey, Secret: testSecret, APIURL: fake.server.URL, Store: db}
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

func TestTheFirstMessageOpensTheChatAndTheNextJoinsIt(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	c.Say(notify.Message("t7", "The 9:40 to Boston is booked."))
	c.Say(notify.Message("t7", "The receipt is in your mail."))

	sent := fake.stub.Sent()
	if len(sent) != 2 {
		t.Fatalf("sent = %d: %+v", len(sent), sent)
	}
	if len(sent[0].To) != 1 || sent[0].To[0] != ownerE164 {
		t.Errorf("the first message went to %v", sent[0].To)
	}
	if sent[0].Text() != "The 9:40 to Boston is booked." {
		t.Errorf("the first message = %q", sent[0].Text())
	}
	if len(sent[1].To) != 0 {
		t.Errorf("the second message named a recipient again: %v", sent[1].To)
	}
	if sent[1].ChatID != sent[0].ChatID {
		t.Errorf("the second message opened another chat: %q then %q",
			sent[0].ChatID, sent[1].ChatID)
	}
	if sent[0].Auth != testKey {
		t.Errorf("the bearer token = %q", sent[0].Auth)
	}

	out := events(t, c, EventOutbound)
	if len(out) != 2 {
		t.Fatalf("outbound events = %d: %+v", len(out), out)
	}
	if carried(out[0])["chatId"] != sent[0].ChatID || out[0]["taskId"] != "t7" {
		t.Errorf("the outbound event = %+v", out[0])
	}
	if carried(out[1])["messageId"] != sent[1].ID {
		t.Errorf("the second outbound event names %v, the send answered %q",
			carried(out[1])["messageId"], sent[1].ID)
	}

	rows, err := c.Store.Messages("", 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != 2 || rows[0].Channel != Name || rows[0].Author != store.AuthorAgent {
		t.Fatalf("the said rows = %+v", rows)
	}
}

func TestAMessageLongerThanOneBubbleGoesAsParts(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	long := strings.Repeat("Every line of this is one more thing that happened. ", 60)
	c.Say(notify.Message("t8", long))

	sent := fake.stub.Sent()
	if len(sent) < 2 {
		t.Fatalf("sent = %d: one bubble held %d characters", len(sent), len(long))
	}
	out := events(t, c, EventOutbound)
	if len(out) != len(sent) {
		t.Fatalf("outbound events = %d for %d messages", len(out), len(sent))
	}
	if parts, _ := out[0]["parts"].(float64); int(parts) != len(sent) {
		t.Errorf("the first event counts %v parts of %d", out[0]["parts"], len(sent))
	}
}

func TestAPictureRidesOnTheFirstPart(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	c.Say(notify.Message("t9", "Here is the page.").Showing("https://share.example/shot.png"))

	sent := fake.stub.Sent()
	if len(sent) != 1 {
		t.Fatalf("sent = %+v", sent)
	}
	if media := sent[0].Media(); len(media) != 1 || media[0] != "https://share.example/shot.png" {
		t.Fatalf("the media parts = %v", sent[0].Media())
	}
	if out := events(t, c, EventOutbound); len(out) != 1 || out[0]["media"] != true {
		t.Errorf("the outbound event = %+v", out)
	}
}

func TestARefusedSendIsOnTheRecordAndTheRestIsNotAttempted(t *testing.T) {
	fake := newLinq(t)
	fake.stub.FailFrom(1)
	c := channel(t, fake)

	long := strings.Repeat("One more sentence about the order. ", 80)
	c.Say(notify.Message("t10", long))

	if sent := fake.stub.Sent(); len(sent) != 0 {
		t.Fatalf("something went out: %+v", sent)
	}
	failed := events(t, c, EventFailed)
	if len(failed) < 2 {
		t.Fatalf("failed events = %+v", failed)
	}
	if status, _ := failed[0]["status"].(float64); int(status) != http.StatusBadRequest {
		t.Errorf("the first failure = %+v", failed[0])
	}
	if code, _ := failed[0]["code"].(float64); int(code) != 4001 {
		t.Errorf("the failure names no Linq code: %+v", failed[0])
	}
	if reason, _ := failed[1]["reason"].(string); !strings.Contains(reason, "not attempted") {
		t.Errorf("the rest of the message = %+v", failed[1])
	}
	for _, one := range events(t, c, EventOutbound) {
		if carried(one) != nil {
			t.Errorf("a refused send is on the record as sent: %+v", one)
		}
	}
}

func TestTheKeyIsNeverOnTheRecord(t *testing.T) {
	fake := newLinq(t)
	fake.stub.Answers(http.StatusUnauthorized,
		`{"success":false,"error":{"status":401,"code":2004,"message":"bad token `+testKey+`"}}`)
	c := channel(t, fake)

	c.Say(notify.Message("t11", "Anything."))

	failed := events(t, c, EventFailed)
	if len(failed) != 1 {
		t.Fatalf("failed events = %+v", failed)
	}
	text, _ := failed[0]["error"].(string)
	if strings.Contains(text, testKey) {
		t.Fatalf("the key is on the record: %q", text)
	}
	if !strings.Contains(text, "[redacted]") {
		t.Errorf("the error = %q", text)
	}
}

func TestTheChannelNeedsBothTheKeyAndTheSecret(t *testing.T) {
	fake := newLinq(t)
	for _, one := range []*Channel{
		{APIKey: testKey, APIURL: fake.server.URL},
		{Secret: testSecret, APIURL: fake.server.URL},
		{},
	} {
		if one.On() {
			t.Errorf("a channel with key %q and secret %q is on", one.APIKey, one.Secret)
		}
	}
	c := channel(t, fake)
	c.Secret = ""
	if err := c.Deliver(notify.Message("t12", "Nothing should go out.")); err != nil {
		t.Fatalf("Deliver = %v", err)
	}
	if sent := fake.stub.Asked(); len(sent) != 0 {
		t.Fatalf("an off channel sent %+v", sent)
	}
	if failed := events(t, c, EventFailed); len(failed) != 0 {
		t.Errorf("an off channel recorded %+v", failed)
	}
	for _, one := range events(t, c, EventOutbound) {
		if carried(one) != nil {
			t.Errorf("an off channel is on the record as sent: %+v", one)
		}
	}
}

func TestMarkingTheOwnersChatReadIsOnTheRecord(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	c.Reading(context.Background(), Reached{EventID: "event-1", MessageID: "message-1",
		ChatID: "chat-1", Service: ServiceIMessage})

	if reads := fake.stub.Reads(); len(reads) != 1 || reads[0].ChatID != "chat-1" {
		t.Fatalf("the reads = %+v", fake.stub.Reads())
	}
	read := events(t, c, EventRead)
	if len(read) != 1 || read[0]["by"] != ByAgent || read[0]["chatId"] != "chat-1" {
		t.Fatalf("the read event = %+v", read)
	}
	if read[0]["error"] != nil {
		t.Errorf("the read event carries an error: %+v", read[0])
	}
}

func TestATapbackGoesOnTheOwnersLastMessage(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	c.Record(EventInbound, "", map[string]any{
		"sid": "message-1", "text": "Can you get this done today?", "chatId": "chat-1"})

	landed, err := c.React(context.Background(), TapbackLike, "", OperationAdd)
	if err != nil {
		t.Fatal(err)
	}
	if landed.MessageID != "message-1" || landed.On != "Can you get this done today?" {
		t.Fatalf("the tapback landed on %+v", landed)
	}
	asked := fake.stub.Reactions()
	if len(asked) != 1 || asked[0].MessageID != "message-1" ||
		asked[0].Type != TapbackLike || asked[0].Operation != OperationAdd {
		t.Fatalf("the reactions asked for = %+v", asked)
	}
	recorded := events(t, c, EventReaction)
	if len(recorded) != 1 || recorded[0]["by"] != ByAgent ||
		recorded[0]["tapback"] != TapbackLike {
		t.Fatalf("the reaction event = %+v", recorded)
	}
}

func TestAnyEmojiGoesAsACustomTapback(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	c.Record(EventInbound, "", map[string]any{
		"sid": "message-1", "text": "It is done.", "chatId": "chat-1"})

	if _, err := c.React(context.Background(), "emoji", "🎉", OperationAdd); err != nil {
		t.Fatal(err)
	}
	asked := fake.stub.Reactions()
	if len(asked) != 1 || asked[0].Type != TapbackCustom || asked[0].Emoji != "🎉" {
		t.Fatalf("the reaction asked for = %+v", asked)
	}
	recorded := events(t, c, EventReaction)
	if len(recorded) != 1 || recorded[0]["emoji"] != "🎉" ||
		recorded[0]["tapback"] != TapbackCustom {
		t.Fatalf("the reaction event = %+v", recorded)
	}
}

func TestATapbackWithNothingToLandOnSaysSo(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	if _, err := c.React(context.Background(), TapbackLove, "", OperationAdd); err == nil {
		t.Fatal("a tapback with no message behind it came back fine")
	}
	if asked := fake.stub.Reactions(); len(asked) != 0 {
		t.Errorf("it asked anyway: %+v", asked)
	}
}

func TestAChannelWithNoReactorIsSaidSo(t *testing.T) {
	fan := notify.Fan{}
	if _, err := fan.React(context.Background(), TapbackLove, "", OperationAdd); err == nil {
		t.Fatal("a fan with no channel took a tapback")
	}
}

func TestAGroupChatIsNotMarkedRead(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	c.Reading(context.Background(), Reached{EventID: "event-1", MessageID: "message-1",
		ChatID: "chat-1", Service: ServiceIMessage, Group: true})

	if reads := fake.stub.Reads(); len(reads) != 0 {
		t.Fatalf("a group chat was marked read: %+v", reads)
	}
	if read := events(t, c, EventRead); len(read) != 0 {
		t.Fatalf("the record says a group chat was read: %+v", read)
	}
	skipped := events(t, c, EventSkipped)
	if len(skipped) != 1 || skipped[0]["group"] != true ||
		skipped[0]["chatId"] != "chat-1" {
		t.Fatalf("the skipped event = %+v", skipped)
	}
}

func TestAnSMSChatIsNotMarkedReadAndTakesNoTyping(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	in := Reached{EventID: "event-1", MessageID: "message-1", ChatID: "chat-1",
		Service: ServiceSMS}
	c.Reading(context.Background(), in)
	c.Record(EventInbound, "", map[string]any{
		"sid": "message-1", "text": "On my way", "chatId": "chat-1"})
	c.Compose(context.Background(), true, notify.TypingTellStreaming)

	if reads := fake.stub.Reads(); len(reads) != 0 {
		t.Fatalf("an SMS chat was marked read: %+v", reads)
	}
	if typed := fake.stub.Typed(); len(typed) != 0 {
		t.Fatalf("an SMS chat was typed in: %+v", typed)
	}
	skipped := events(t, c, EventSkipped)
	if len(skipped) != 1 || skipped[0]["service"] != ServiceSMS {
		t.Fatalf("the skipped event = %+v", skipped)
	}
}

func TestTypingStartsAndStopsInTheOwnersChat(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	c.Reading(context.Background(), Reached{EventID: "event-1", MessageID: "message-1",
		ChatID: "chat-1", Service: ServiceIMessage})

	c.Compose(context.Background(), true, notify.TypingTellStreaming)
	c.Compose(context.Background(), false, notify.TypingNoTell)

	typed := fake.stub.Typed()
	if len(typed) != 2 {
		t.Fatalf("typing started and stopped once each: %+v", typed)
	}
	if typed[0].ChatID != "chat-1" || typed[0].Stopped {
		t.Errorf("typing started as %+v", typed[0])
	}
	if typed[1].ChatID != "chat-1" || !typed[1].Stopped {
		t.Errorf("typing stopped as %+v", typed[1])
	}
	if skipped := events(t, c, EventSkipped); len(skipped) != 0 {
		t.Errorf("typing wrote a skipped row: %+v", skipped)
	}
	started, stopped := events(t, c, EventTypingStarted), events(t, c, EventTypingStopped)
	if len(started) != 1 || started[0]["chatId"] != "chat-1" ||
		started[0]["why"] != notify.TypingTellStreaming {
		t.Errorf("the start on the record = %+v", started)
	}
	if len(stopped) != 1 || stopped[0]["chatId"] != "chat-1" ||
		stopped[0]["why"] != notify.TypingNoTell {
		t.Errorf("the stop on the record = %+v", stopped)
	}
}

func TestADeliveredMessageEndsTheTypingWithoutAStop(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	c.Reading(context.Background(), Reached{EventID: "event-1", MessageID: "message-1",
		ChatID: "chat-1", Service: ServiceIMessage})
	c.Compose(context.Background(), true, notify.TypingTellReceived)
	c.Compose(context.Background(), true, notify.TypingTellReceived)
	if _, err := c.Carry(context.Background(), notify.Part{Text: "Booked."}); err != nil {
		t.Fatal(err)
	}
	c.Compose(context.Background(), false, notify.TypingNotSent)

	typed := fake.stub.Typed()
	if len(typed) != 1 || typed[0].Stopped {
		t.Fatalf("typing ran as %+v, want one start and no stop", typed)
	}
	started, stopped := events(t, c, EventTypingStarted), events(t, c, EventTypingStopped)
	if len(started) != 1 {
		t.Errorf("starts on the record = %+v", started)
	}
	if len(stopped) != 1 || stopped[0]["why"] != notify.TypingDelivered {
		t.Errorf("stops on the record = %+v", stopped)
	}
}

func TestWithNoChatYetNothingIsTypedIn(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	c.Compose(context.Background(), true, notify.TypingTellStreaming)
	c.Compose(context.Background(), false, notify.TypingNoTell)

	if typed := fake.stub.Typed(); len(typed) != 0 {
		t.Fatalf("it typed with no chat open: %+v", typed)
	}
}

func TestAGroupChatIsNeverTypedIn(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	c.Reading(context.Background(), Reached{EventID: "event-1", MessageID: "message-1",
		ChatID: "group-1", Service: ServiceIMessage, Group: true})

	c.Compose(context.Background(), true, notify.TypingTellStreaming)

	if typed := fake.stub.Typed(); len(typed) != 0 {
		t.Fatalf("it typed in a group chat: %+v", typed)
	}
}

func TestATapbackOnAGroupMessageIsRefusedAndNotSent(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	c.Reading(context.Background(), Reached{EventID: "event-1", MessageID: "message-1",
		ChatID: "chat-1", Service: ServiceIMessage, Group: true})
	c.Record(EventInbound, "", map[string]any{
		"sid": "message-1", "text": "Anyone free Friday?", "chatId": "chat-1"})

	_, err := c.React(context.Background(), TapbackLove, "", OperationAdd)
	if !errors.Is(err, notify.ErrNoTapbacks) {
		t.Fatalf("a tapback in a group answered %v", err)
	}
	if asked := fake.stub.Reactions(); len(asked) != 0 {
		t.Errorf("it asked anyway: %+v", asked)
	}
}

func TestATapbackOnAnSMSMessageIsRefusedAndNotSent(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	c.Reading(context.Background(), Reached{EventID: "event-1", MessageID: "message-1",
		ChatID: "chat-1", Service: ServiceSMS})
	c.Record(EventInbound, "", map[string]any{
		"sid": "message-1", "text": "On my way", "chatId": "chat-1"})

	_, err := c.React(context.Background(), TapbackLove, "", OperationAdd)
	if !errors.Is(err, notify.ErrNoTapbacks) {
		t.Fatalf("a tapback over SMS answered %v", err)
	}
	if asked := fake.stub.Reactions(); len(asked) != 0 {
		t.Errorf("it asked anyway: %+v", asked)
	}
}

func TestEverySendCarriesItsOwnIdempotencyKey(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)

	sayOn(c, KindMessage, "t1", "The first one.")
	sayOn(c, KindMessage, "t1", "The second one.")

	sent := fake.stub.Sent()
	if len(sent) != 2 {
		t.Fatalf("what went out = %+v", sent)
	}
	for _, one := range sent {
		if !strings.HasPrefix(one.Key, KeyPrefix) || len(one.Key) > 255 {
			t.Fatalf("the key on a send was %q", one.Key)
		}
	}
	if sent[0].Key == sent[1].Key {
		t.Errorf("two sends carried one key, so the second would be dropped: %q", sent[0].Key)
	}
	out := events(t, c, EventOutbound)
	if len(out) != 2 || carried(out[0])["idempotencyKey"] != sent[0].Key {
		t.Fatalf("the outbound event = %+v", out)
	}
}

func TestASignedAddressNeverReachesTheRecord(t *testing.T) {
	fake := newLinq(t)
	c := channel(t, fake)
	const signature = "X-Amz-Signature=deadbeefdeadbeefdeadbeef"

	address := fake.server.URL + "/media/gone.jpg?" + signature
	_, _, err := c.Fetch(context.Background(), address, 1<<20)
	if err == nil {
		t.Fatal("a missing file came back fine")
	}
	if strings.Contains(err.Error(), signature) {
		t.Fatalf("the error carries the signed address: %s", err)
	}

	dead := "http://127.0.0.1:1?" + signature
	_, _, err = c.Fetch(context.Background(), dead, 1<<20)
	if err == nil {
		t.Fatal("a dead address came back fine")
	}
	if strings.Contains(err.Error(), signature) {
		t.Fatalf("the transport error carries the signed address: %s", err)
	}
	if !strings.Contains(err.Error(), "[redacted]") {
		t.Errorf("the error says nothing about what was hidden: %s", err)
	}
}

func TestTheEventsItHasTakenAreNotForgottenWholesale(t *testing.T) {
	c := &Channel{}
	for at := 0; at < RememberedEvents*2; at++ {
		if !c.Takes(fmt.Sprintf("event-%d", at)) {
			t.Fatalf("event-%d was taken twice", at)
		}
	}
	for at := RememberedEvents; at < RememberedEvents*2; at++ {
		if c.Takes(fmt.Sprintf("event-%d", at)) {
			t.Fatalf("event-%d was taken again", at)
		}
	}
	if !c.Takes("") {
		t.Error("an event with no id was treated as one already taken")
	}
}

func sayOn(c *Channel, kind, taskID, body string) {
	c.Say(notify.Moment{Kind: kind, TaskID: taskID, Body: body})
}

func carried(out map[string]any) map[string]any {
	delivery, _ := out["delivery"].(map[string]any)
	sent, _ := delivery[Name].(map[string]any)
	return sent
}
