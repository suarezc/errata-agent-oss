package core

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"errata-agent/internal/channel/imessage"
	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/linqstub"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
	"errata-agent/internal/twiliostub"
)

type doors struct {
	twilio *twiliostub.Stub
	linq   *linqstub.Stub
}

func twoDoors(t *testing.T, c *Core, whatsAppOn, iMessageOn bool) doors {
	t.Helper()
	d := doors{twilio: twiliostub.New(), linq: linqstub.New()}
	twilio := httptest.NewServer(d.twilio)
	t.Cleanup(twilio.Close)
	linq := httptest.NewServer(d.linq)
	t.Cleanup(linq.Close)
	phone := "+1 555 010 1234"
	if _, _, err := c.Store.UpdateOwner(store.OwnerUpdate{Phone: &phone}); err != nil {
		t.Fatal(err)
	}
	wa := &whatsapp.Channel{APIURL: twilio.URL, PublicURL: "https://tunnel.example",
		Store: c.Store}
	if whatsAppOn {
		wa.AccountSID, wa.AuthToken = "AC00000000000000000000000000000001", "a-twilio-token"
	}
	im := &imessage.Channel{APIURL: linq.URL, Store: c.Store}
	if iMessageOn {
		im.APIKey, im.Secret = "a-linq-key", "a-linq-secret"
	}
	c.Push.Channels = []notify.Channel{im, wa}
	c.Runner.Push = c.Push
	return d
}

func tellOn(text, channels string) []model.MockRule {
	return []model.MockRule{
		{When: "You are errata-agent", Unless: "<call_output", Times: 1,
			Call: model.Calls(schema.TellTool,
				`{"messages":[{"text":"`+text+`","attach":null}],"channels":`+channels+`}`)},
		{When: "You are errata-agent", Reply: "Done."},
	}
}

func told(t *testing.T, c *Core) map[string]any {
	t.Helper()
	entries := events(t, c, runner.EventStepTold)
	if len(entries) != 1 {
		t.Fatalf("%s = %+v", runner.EventStepTold, entries)
	}
	return entries[0]
}

func channelsOf(t *testing.T, one map[string]any) []string {
	t.Helper()
	raw, ok := one["channels"].([]any)
	if !ok {
		t.Fatalf("no channels list on %+v", one)
	}
	out := []string{}
	for _, name := range raw {
		out = append(out, name.(string))
	}
	return out
}

func onlyRow(t *testing.T, c *Core) (map[string]any, store.Message) {
	t.Helper()
	out := events(t, c, notify.EventOutbound)
	if len(out) != 1 {
		t.Fatalf("outbound events = %d: %+v", len(out), out)
	}
	rows, err := c.Store.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	agent := []store.Message{}
	for _, row := range rows {
		if row.Author == store.AuthorAgent {
			agent = append(agent, row)
		}
	}
	if len(agent) != 1 {
		t.Fatalf("agent rows = %+v", agent)
	}
	return out[0], agent[0]
}

func TestWithWhatsAppOffAMessageIsOneRowOnIMessage(t *testing.T) {
	c := loop(t, tellOn("Table for two at 8.", "null")...)
	d := twoDoors(t, c, false, true)
	if _, err := c.Inbound(context.Background(), imessage.Name, "book us somewhere"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	out, row := onlyRow(t, c)
	if got := channelsOf(t, out); len(got) != 1 || got[0] != imessage.Name {
		t.Errorf("channels = %v", got)
	}
	if row.Channel != imessage.Name || row.Body != "Table for two at 8." {
		t.Errorf("the row = %+v", row)
	}
	if len(d.twilio.Asked()) != 0 || len(d.linq.Sent()) != 1 {
		t.Errorf("twilio was asked %d times, linq sent %d", len(d.twilio.Asked()),
			len(d.linq.Sent()))
	}
	if failed := events(t, c, notify.EventFailed); len(failed) != 0 {
		t.Errorf("an off channel wrote a failure: %+v", failed)
	}
}

func TestAMessageTheModelSendsOnBothIsOneRowWithBothIDs(t *testing.T) {
	c := loop(t, tellOn("Table for two at 8.", `["imessage","whatsapp"]`)...)
	d := twoDoors(t, c, true, true)
	if _, err := c.Inbound(context.Background(), imessage.Name, "send it to whatsapp too"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	out, row := onlyRow(t, c)
	if got := channelsOf(t, out); len(got) != 2 || got[0] != imessage.Name || got[1] != whatsapp.Name {
		t.Errorf("channels = %v", got)
	}
	delivery, _ := out["delivery"].(map[string]any)
	texted, _ := delivery[imessage.Name].(map[string]any)
	sent, _ := delivery[whatsapp.Name].(map[string]any)
	if texted["messageId"] == "" || texted["messageId"] == nil || sent["sid"] == "" || sent["sid"] == nil {
		t.Errorf("delivery = %+v", delivery)
	}
	if row.Channel != "imessage,whatsapp" {
		t.Errorf("the row's channel = %q", row.Channel)
	}
	if len(d.twilio.Asked()) != 1 || len(d.linq.Sent()) != 1 {
		t.Errorf("twilio was asked %d times, linq sent %d", len(d.twilio.Asked()),
			len(d.linq.Sent()))
	}
	entry := told(t, c)
	reported, _ := entry["channels"].([]any)
	if len(reported) != 2 {
		t.Fatalf("the tool reported %+v", entry)
	}
	for _, one := range reported {
		if one.(map[string]any)["status"] != notify.DeliverySent {
			t.Errorf("the tool reported %+v", one)
		}
	}
}

func TestWithEveryChannelOffTheWordsAreStillOneRow(t *testing.T) {
	c := loop(t, tellOn("Table for two at 8.", "null")...)
	twoDoors(t, c, false, false)
	if _, err := c.Inbound(context.Background(), imessage.Name, "book us somewhere"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	out, row := onlyRow(t, c)
	if got := channelsOf(t, out); len(got) != 0 {
		t.Errorf("channels = %v", got)
	}
	if row.Channel != "" || row.Body != "Table for two at 8." {
		t.Errorf("the row = %+v", row)
	}
	reported, _ := told(t, c)["channels"].([]any)
	if len(reported) != 1 {
		t.Fatalf("the tool reported %+v", reported)
	}
	if one := reported[0].(map[string]any); one["channel"] != imessage.Name ||
		one["status"] != notify.DeliveryOff {
		t.Errorf("the tool reported %+v", one)
	}
}

func TestAWhatsAppRefusalIsAFailureTheToolReports(t *testing.T) {
	c := loop(t, tellOn("Table for two at 8.", `["whatsapp"]`)...)
	d := twoDoors(t, c, true, false)
	d.twilio.Answers(http.StatusBadRequest,
		`{"code":21211,"message":"The 'To' number is not a valid phone number.","status":400}`)
	if _, err := c.Inbound(context.Background(), imessage.Name, "book us somewhere"); err != nil {
		t.Fatal(err)
	}
	c.Wait()

	failed := events(t, c, notify.EventFailed)
	if len(failed) != 1 {
		t.Fatalf("failures = %+v", failed)
	}
	if code, _ := failed[0]["code"].(float64); int(code) != 21211 ||
		failed[0]["channel"] != whatsapp.Name {
		t.Errorf("the failure = %+v", failed[0])
	}
	out, _ := onlyRow(t, c)
	if got := channelsOf(t, out); len(got) != 0 {
		t.Errorf("channels = %v", got)
	}
	entry := told(t, c)
	if entry["reason"] != runner.TellSendFailed {
		t.Errorf("the entry = %+v", entry)
	}
	reported, _ := entry["channels"].([]any)
	if len(reported) != 1 {
		t.Fatalf("the tool reported %+v", entry)
	}
	one := reported[0].(map[string]any)
	if code, _ := one["code"].(float64); one["status"] != notify.DeliveryRefused ||
		int(code) != 21211 || one["detail"] != "The 'To' number is not a valid phone number." {
		t.Errorf("the tool reported %+v", one)
	}
}

func TestTheOwnersMessageSaysWhichChannelItCameOn(t *testing.T) {
	c := loop(t, model.MockRule{
		When: `channel="imessage">` + "\nhello there", Unless: "<call_output", Times: 1,
		Call: model.Calls(schema.TellTool, `{"messages":[{"text":"Seen.","attach":null}],"channels":null}`),
	})
	twoDoors(t, c, false, true)
	if _, err := c.Inbound(context.Background(), imessage.Name, "hello there"); err != nil {
		t.Fatal(err)
	}
	c.Wait()
	if out := events(t, c, notify.EventOutbound); len(out) != 1 {
		t.Errorf("the loop was not shown the channel: outbound = %+v", out)
	}
}
