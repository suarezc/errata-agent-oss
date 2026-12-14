package whatsapp

import (
	"context"
	"io"
	"net/url"
	"testing"
)

func TestSignedRequestRoundTrip(t *testing.T) {
	const token = "not-a-real-auth-token"
	form := url.Values{
		"From":       {"whatsapp:+14155550101"},
		"To":         {"whatsapp:+14155238886"},
		"Body":       {"book the room, please — & thanks"},
		"MessageSid": {"SM0123456789"},
		"NumMedia":   {"0"},
	}
	const signedFor = "https://ana.errata.example" + Path

	req, err := SignedRequest(context.Background(), token,
		"http://127.0.0.1:3900"+Path, signedFor, form)
	if err != nil {
		t.Fatal(err)
	}
	if req.URL.String() != "http://127.0.0.1:3900"+Path {
		t.Fatalf("the hop is loopback: %s", req.URL)
	}
	if got := req.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
		t.Fatalf("got %q", got)
	}

	raw, err := io.ReadAll(req.Body)
	if err != nil {
		t.Fatal(err)
	}
	posted, err := url.ParseQuery(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	instance := &Channel{
		AccountSID: "AC-not-a-real-sid",
		AuthToken:  token,
		PublicURL:  "https://ana.errata.example",
	}
	if !instance.Signed(req.Header.Get(SignatureHeader), signedFor, posted) {
		t.Fatal("the instance has to accept a webhook re-signed for its own address")
	}

	other := &Channel{AccountSID: "AC-not-a-real-sid", AuthToken: token,
		PublicURL: "https://bo.errata.example"}
	if other.Signed(req.Header.Get(SignatureHeader),
		"https://bo.errata.example"+Path, posted) {
		t.Fatal("one instance's webhook must not verify at another's address")
	}

	wrongToken := &Channel{AccountSID: "AC-not-a-real-sid", AuthToken: "another-token",
		PublicURL: "https://ana.errata.example"}
	if wrongToken.Signed(req.Header.Get(SignatureHeader), signedFor, posted) {
		t.Fatal("a signature under a different token must not verify")
	}
}
