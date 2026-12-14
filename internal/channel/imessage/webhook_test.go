package imessage

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/linqstub"
)

func TestOnlyAWebhookThisSecretSignedIsRead(t *testing.T) {
	c := &Channel{APIKey: testKey, Secret: testSecret}
	body := linqstub.Received("event-1", "chat-1", "message-1", ownerE164, "Hello")

	if err := c.Verify(body, linqstub.Sign(testSecret, "event-1", time.Now(), body)); err != nil {
		t.Fatalf("a signed webhook was refused: %v", err)
	}

	for what, header := range map[string]http.Header{
		"no headers":         {},
		"another secret":     linqstub.Sign(linqstub.Secret("another"), "event-1", time.Now(), body),
		"an hour ago":        linqstub.Sign(testSecret, "event-1", time.Now().Add(-time.Hour), body),
		"an hour from now":   linqstub.Sign(testSecret, "event-1", time.Now().Add(time.Hour), body),
		"a signature scheme": {HeaderID: {"event-1"}, HeaderTimestamp: {"1790000000"}, HeaderSignature: {"v2,anything"}},
	} {
		if err := c.Verify(body, header); err == nil {
			t.Errorf("%s was taken", what)
		}
	}

	other := linqstub.Received("event-1", "chat-1", "message-1", ownerE164, "Hello again")
	if err := c.Verify(other, linqstub.Sign(testSecret, "event-1", time.Now(), body)); err == nil {
		t.Error("a signature over another body was taken")
	}
}

func TestAChannelWithNoSecretVerifiesNothing(t *testing.T) {
	c := &Channel{APIKey: testKey}
	body := linqstub.Received("event-1", "chat-1", "message-1", ownerE164, "Hello")
	if err := c.Verify(body, linqstub.Sign(testSecret, "event-1", time.Now(), body)); err == nil {
		t.Fatal("a channel with no secret took a webhook")
	}
}

func TestBothWebhookVersionsReadAsTheSameMessage(t *testing.T) {
	now := linqstub.Received("event-1", "chat-1", "message-1", ownerE164, "Two coffees")
	before := linqstub.ReceivedLegacy("event-2", "chat-1", "message-1", ownerE164, "Two coffees")

	for what, raw := range map[string][]byte{linqstub.Version: now, linqstub.LegacyVersion: before} {
		event, err := Parse(raw)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if event.Type != MessageReceived {
			t.Fatalf("%s: the event type = %q", what, event.Type)
		}
		arrived, err := event.Message()
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if arrived.ChatID != "chat-1" || arrived.MessageID != "message-1" ||
			arrived.From != ownerE164 || arrived.Text != "Two coffees" {
			t.Errorf("%s reads as %+v", what, arrived)
		}
		if arrived.FromMe || arrived.Group {
			t.Errorf("%s reads as ours or as a group: %+v", what, arrived)
		}
	}
}

func TestAPictureOnAMessageArrivesWithItsAddress(t *testing.T) {
	raw := linqstub.Received("event-1", "chat-1", "message-1", ownerE164, "This one",
		linqstub.Part{URL: "https://cdn.linqapp.com/attachments/one/photo.png", Value: "image/png"})
	event, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	arrived, err := event.Message()
	if err != nil {
		t.Fatal(err)
	}
	if len(arrived.Media) != 1 {
		t.Fatalf("the media = %+v", arrived.Media)
	}
	if arrived.Media[0].URL != "https://cdn.linqapp.com/attachments/one/photo.png" ||
		arrived.Media[0].MIME != "image/png" {
		t.Errorf("the picture = %+v", arrived.Media[0])
	}
	if arrived.Text != "This one" {
		t.Errorf("the words = %q", arrived.Text)
	}
}

func TestAReceiptReadsTheStampItCarries(t *testing.T) {
	const at = "2026-09-21T15:04:05Z"
	delivered, err := Parse(linqstub.Receipt(MessageDelivered, "event-1", "chat-1", "message-1", at))
	if err != nil {
		t.Fatal(err)
	}
	one, err := delivered.Message()
	if err != nil {
		t.Fatal(err)
	}
	if one.DeliveredAt != at || one.ReadAt != "" || !one.FromMe {
		t.Errorf("the delivered receipt = %+v", one)
	}

	read, err := Parse(linqstub.Receipt(MessageRead, "event-2", "chat-1", "message-1", at))
	if err != nil {
		t.Fatal(err)
	}
	two, err := read.Message()
	if err != nil {
		t.Fatal(err)
	}
	if two.ReadAt != at || two.DeliveredAt != at {
		t.Errorf("the read receipt = %+v", two)
	}

	failed, err := Parse(linqstub.Failed("event-3", "chat-1", "message-1", 4006, 100001,
		"Message send timed out"))
	if err != nil {
		t.Fatal(err)
	}
	three, err := failed.Message()
	if err != nil {
		t.Fatal(err)
	}
	if three.Code != 4006 || three.DetailCode != 100001 ||
		three.Reason != "Message send timed out" {
		t.Errorf("the failure = %+v", three)
	}
}

func TestATapbackReadsAsALineNamingWhatItLandsOn(t *testing.T) {
	raw := linqstub.Reaction(ReactionAdded, "event-1", "chat-1", "message-1", ownerE164,
		TapbackLove, "", false)
	event, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	back, err := event.Tapback()
	if err != nil {
		t.Fatal(err)
	}
	if back.Kind != TapbackLove || back.MessageID != "message-1" || back.FromMe {
		t.Fatalf("the tapback = %+v", back)
	}

	line := TapbackLine(back, true, "The 9:40 to Boston is booked.")
	if line != `Tapback: love — on "The 9:40 to Boston is booked."` {
		t.Errorf("the line = %q", line)
	}
	if got := TapbackLine(back, false, "The 9:40 to Boston is booked."); !strings.Contains(got,
		"taken off") {
		t.Errorf("a tapback taken off reads %q", got)
	}
	if got := TapbackLine(back, true, ""); !strings.Contains(got, "an earlier message") {
		t.Errorf("a tapback on nothing this build holds reads %q", got)
	}

	emoji, err := Parse(linqstub.Reaction(ReactionAdded, "event-2", "chat-1", "message-1",
		ownerE164, TapbackCustom, "🎉", false))
	if err != nil {
		t.Fatal(err)
	}
	party, err := emoji.Tapback()
	if err != nil {
		t.Fatal(err)
	}
	if got := TapbackLine(party, true, "Done."); !strings.Contains(got, "🎉") {
		t.Errorf("a custom tapback reads %q", got)
	}
}

func TestOurOwnTapbackComesBackAsOurs(t *testing.T) {
	event, err := Parse(linqstub.Reaction(ReactionAdded, "event-1", "chat-1", "message-1",
		"+12025551234", TapbackLike, "", true))
	if err != nil {
		t.Fatal(err)
	}
	back, err := event.Tapback()
	if err != nil {
		t.Fatal(err)
	}
	if !back.FromMe {
		t.Fatalf("the tapback = %+v", back)
	}
}

func TestABodyWithNoEventTypeIsNotAWebhook(t *testing.T) {
	if _, err := Parse([]byte(`{"api_version":"v3"}`)); err == nil {
		t.Fatal("a body naming no event type parsed")
	}
	if _, err := Parse([]byte(`not json`)); err == nil {
		t.Fatal("a body that is not JSON parsed")
	}
}

func TestAnEditedMessageIsReadAsTheNewWording(t *testing.T) {
	event, err := Parse(linqstub.Edited("event-1", "chat-1", "message-1", ownerE164,
		"Make it the 10:40 instead", 0, false))
	if err != nil {
		t.Fatal(err)
	}
	if event.Type != MessageEdited {
		t.Fatalf("the event type = %q", event.Type)
	}
	edit, err := event.Edit()
	if err != nil {
		t.Fatal(err)
	}
	if edit.Text != "Make it the 10:40 instead" || edit.MessageID != "message-1" ||
		edit.ChatID != "chat-1" || edit.From != ownerE164 {
		t.Fatalf("the edit = %+v", edit)
	}
	if edit.FromMe || edit.Group || edit.PartIndex != 0 || edit.At == "" {
		t.Fatalf("the edit = %+v", edit)
	}

	line := EditLine(edit, "Make it the 9:40")
	if !strings.Contains(line, "Make it the 10:40 instead") ||
		!strings.Contains(line, "Make it the 9:40") {
		t.Fatalf("the edit reads %q", line)
	}
	if got := EditLine(edit, ""); !strings.Contains(got, "an earlier message") {
		t.Errorf("an edit of a message this build does not hold reads %q", got)
	}
}

func TestOurOwnEditComesBackAsOurs(t *testing.T) {
	event, err := Parse(linqstub.Edited("event-1", "chat-1", "message-1", "+12025551234",
		"The 10:40 is booked.", 0, true))
	if err != nil {
		t.Fatal(err)
	}
	edit, err := event.Edit()
	if err != nil {
		t.Fatal(err)
	}
	if !edit.FromMe {
		t.Fatalf("the edit = %+v", edit)
	}
}

func TestAnEditWithNoPartIsNotAnEdit(t *testing.T) {
	event, err := Parse(linqstub.Received("event-1", "chat-1", "message-1", ownerE164, "hi"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := event.Edit(); err == nil {
		t.Fatal("a message with no edited part read as an edit")
	}
}

func TestAPartKindThisBuildDoesNotReadStillSaysWhatArrived(t *testing.T) {
	card := linqstub.AppCard("Example App", "Example App", "You said: hello",
		"Open in Example App")
	event, err := Parse(linqstub.ReceivedParts("event-1", "chat-1", "message-1", ownerE164,
		[]map[string]any{card}, linqstub.Chat{}))
	if err != nil {
		t.Fatal(err)
	}
	arrived, err := event.Message()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(arrived.Text, "an app card") ||
		!strings.Contains(arrived.Text, "Example App") ||
		!strings.Contains(arrived.Text, "You said: hello") {
		t.Fatalf("an app card arrived as %q", arrived.Text)
	}

	odd, err := Parse(linqstub.ReceivedParts("event-2", "chat-1", "message-2", ownerE164,
		[]map[string]any{{"type": "seance", "value": "knock knock"}}, linqstub.Chat{}))
	if err != nil {
		t.Fatal(err)
	}
	strange, err := odd.Message()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strange.Text, "seance") ||
		!strings.Contains(strange.Text, "knock knock") {
		t.Fatalf("a part of an unknown kind arrived as %q", strange.Text)
	}
}

func TestAGroupMessageSaysItIsOneAndAnSMSMessageNamesItsService(t *testing.T) {
	event, err := Parse(linqstub.ReceivedOn("event-1", "chat-1", "message-1", ownerE164,
		"Anyone free Friday?", linqstub.Chat{Group: true, Service: ServiceSMS}))
	if err != nil {
		t.Fatal(err)
	}
	arrived, err := event.Message()
	if err != nil {
		t.Fatal(err)
	}
	if !arrived.Group || arrived.Service != ServiceSMS {
		t.Fatalf("the message = %+v", arrived)
	}
}
