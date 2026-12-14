package server

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

func (c *client) status(form url.Values, signature string) *httptest.ResponseRecorder {
	c.t.Helper()
	req := httptest.NewRequest(http.MethodPost, whatsapp.StatusPath,
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if signature != "" {
		req.Header.Set(whatsapp.SignatureHeader, signature)
	}
	rec := httptest.NewRecorder()
	c.server.ServeHTTP(rec, req)
	return rec
}

func TestAWhatsAppFailureTwilioReportsLaterIsOnTheRecord(t *testing.T) {
	c, _ := phone(t)
	task, err := c.store.CreateTask("find a table", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.core.Push.Tell(notify.Message(task.ID, "Table for two at 8.").
		On([]string{whatsapp.Name})).Err; err != nil {
		t.Fatal(err)
	}

	form := url.Values{
		"MessageSid": {"SM0001"}, "MessageStatus": {"undelivered"}, "ErrorCode": {"63016"},
		"From": {whatsapp.DefaultFrom}, "To": {ownerFrom}, "AccountSid": {twilioSID},
	}
	if rec := c.status(form, "not the signature"); rec.Code != http.StatusForbidden {
		t.Fatalf("an unsigned status = %d", rec.Code)
	}
	if len(c.channelEvents(t, notify.EventFailed)) != 0 {
		t.Fatal("an unsigned status was recorded")
	}

	signed := whatsapp.Signature(twilioToken, publicURL+whatsapp.StatusPath, form)
	if rec := c.status(form, signed); rec.Code != http.StatusNoContent {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body.String())
	}
	failed := c.channelEvents(t, notify.EventFailed)
	if len(failed) != 1 {
		t.Fatalf("failures = %+v", failed)
	}
	one := failed[0]
	if code, _ := one["code"].(float64); int(code) != 63016 {
		t.Errorf("code = %v", one["code"])
	}
	if one["reason"] != "WhatsApp's 24-hour window is closed: the owner has not written "+
		"on WhatsApp in 24 hours" {
		t.Errorf("reason = %v", one["reason"])
	}
	if one["sid"] != "SM0001" || one["taskId"] != task.ID || one["channel"] != whatsapp.Name {
		t.Errorf("the failure = %+v", one)
	}

	other := url.Values{"MessageSid": {"SM9999"}, "MessageStatus": {"failed"},
		"ErrorCode": {"63016"}}
	c.status(other, whatsapp.Signature(twilioToken, publicURL+whatsapp.StatusPath, other))
	if len(c.channelEvents(t, notify.EventFailed)) != 1 {
		t.Error("a status for a message this record never sent was recorded")
	}

	read := url.Values{"MessageSid": {"SM0001"}, "MessageStatus": {"read"}}
	c.status(read, whatsapp.Signature(twilioToken, publicURL+whatsapp.StatusPath, read))
	if got := c.channelEvents(t, notify.EventRead); len(got) != 1 || got[0]["sid"] != "SM0001" {
		t.Errorf("reads = %+v", got)
	}
}
