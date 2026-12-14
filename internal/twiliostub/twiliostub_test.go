package twiliostub_test

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/store"
	"errata-agent/internal/twiliostub"
)

func TestTheFarEndTakesWhatTheSenderSends(t *testing.T) {
	far := twiliostub.New()
	url, stop, err := far.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	number := "+15615550123"
	if _, _, err := db.UpdateOwner(store.OwnerUpdate{Phone: &number}); err != nil {
		t.Fatal(err)
	}
	channel := &whatsapp.Channel{
		AccountSID: "AC00000000000000000000000000000001",
		AuthToken:  "0123456789abcdef0123456789abcdef",
		APIURL:     url, PublicURL: "https://tunnel.example", Store: db,
	}

	const said = "Hotel Quanta is the strongest Chicago prospect — " +
		"https://example.com/emc2 — the GM, gm@example.com"
	sid, err := channel.Send(context.Background(), said, "https://example.com/map.png")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(sid, "SM") {
		t.Errorf("the sid is %q", sid)
	}

	sent := far.Sent()
	if len(sent) != 1 {
		t.Fatalf("the ledger holds %d", len(sent))
	}
	one := sent[0]
	if one.Body != said {
		t.Errorf("the body = %q", one.Body)
	}
	if strings.TrimSpace(one.To) == "" || !strings.Contains(one.To, "5615550123") {
		t.Errorf("it was carried to %q", one.To)
	}
	if len(one.Media) != 1 || one.Media[0] != "https://example.com/map.png" {
		t.Errorf("the media = %v", one.Media)
	}
	if one.Account != channel.AccountSID {
		t.Errorf("the account in the path = %q", one.Account)
	}
	if one.Auth != channel.AccountSID+":"+channel.AuthToken {
		t.Errorf("the credentials presented = %q", one.Auth)
	}

	if len(far.SentTo("+1 561 555 0123")) != 1 {
		t.Errorf("the ledger does not answer for the owner's number: %+v", far.Sent())
	}
	if len(far.SentTo("+15615559999")) != 0 {
		t.Error("the ledger answered for somebody else's number")
	}
}

func TestAFarEndThatRefusesCarriesNothing(t *testing.T) {
	far := twiliostub.New().Answers(http.StatusUnauthorized,
		`{"code":20003,"message":"Authenticate","status":401}`)
	url, stop, err := far.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)

	db, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	number := "+15615550123"
	if _, _, err := db.UpdateOwner(store.OwnerUpdate{Phone: &number}); err != nil {
		t.Fatal(err)
	}
	channel := &whatsapp.Channel{
		AccountSID: "AC1", AuthToken: "t", APIURL: url,
		PublicURL: "https://tunnel.example", Store: db,
	}
	if _, err := channel.Send(context.Background(), "anything", ""); err == nil {
		t.Fatal("a 401 was reported as a message that went")
	}
	if len(far.Sent()) != 0 {
		t.Errorf("the ledger holds a message nobody took: %+v", far.Sent())
	}
}

func TestTheLedgerAnswersFromAMark(t *testing.T) {
	far := twiliostub.New()
	url, stop, err := far.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(stop)

	post := func(body string) {
		t.Helper()
		form := strings.NewReader("To=whatsapp%3A%2B15615550123&From=whatsapp%3A%2B1&Body=" +
			strings.ReplaceAll(body, " ", "+"))
		req, err := http.NewRequest(http.MethodPost,
			url+twiliostub.Path+"AC1/Messages.json", form)
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusCreated {
			t.Fatalf("the far end answered %d", res.StatusCode)
		}
	}
	post("the first")
	mark := far.Count()
	post("the second")
	post("the third")

	if got := twiliostub.Bodies(far.Since(mark)); len(got) != 2 ||
		got[0] != "the second" || got[1] != "the third" {
		t.Errorf("since the mark = %q", got)
	}
	if got := twiliostub.Bodies(far.Sent()); len(got) != 3 {
		t.Errorf("the whole ledger = %q", got)
	}
}

func TestTheFarEndServesWhatItHoldsUnderTheAccount(t *testing.T) {
	far := twiliostub.New().Under("AC1", "the-token")
	path := far.Holds("ME1.jpg", "image/jpeg", []byte("JPEGBYTES"))
	url, stop, err := far.Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer stop()

	right := &whatsapp.Channel{AccountSID: "AC1", AuthToken: "the-token"}
	body, kind, err := right.Fetch(context.Background(), url+path, 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	if string(body) != "JPEGBYTES" || kind != "image/jpeg" {
		t.Errorf("fetched %q as %q", body, kind)
	}

	wrong := &whatsapp.Channel{AccountSID: "AC1", AuthToken: "another-token"}
	if _, _, err := wrong.Fetch(context.Background(), url+path, 1<<20); err == nil ||
		!strings.Contains(err.Error(), "401") {
		t.Errorf("the wrong credentials fetched it anyway: %v", err)
	}
}
