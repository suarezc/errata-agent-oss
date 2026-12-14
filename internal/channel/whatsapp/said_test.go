package whatsapp

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"errata-agent/internal/notify"
	"errata-agent/internal/store"
)

func TestWhatWentOutIsARowOfTheSaidLayer(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)

	text(c, KindMessage, "t7", "Putt Putt on Rata Ave is the closest.")

	held, err := c.Store.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 {
		t.Fatalf("one message went out and the table holds %d: %+v", len(held), held)
	}
	said := held[0]
	if said.Author != store.AuthorAgent || said.Channel != Name {
		t.Errorf("what the agent sent says author %q on channel %q", said.Author, said.Channel)
	}
	if said.Origin != store.OriginLive || said.TaskID != "t7" || said.At == "" {
		t.Errorf("the row is %+v", said)
	}
	if said.Body != "Putt Putt on Rata Ave is the closest." {
		t.Errorf("the words on the row are %q", said.Body)
	}
}

func text(c *Channel, kind, taskID, body string) {
	c.Say(notify.Moment{Kind: kind, TaskID: taskID, Body: body})
}

func TestASendAsksTwilioToReportBackOnTheStatusRoute(t *testing.T) {
	var asked url.Values
	answer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		asked = r.PostForm
		w.WriteHeader(http.StatusCreated)
		_, _ = w.Write([]byte(`{"sid":"SM1"}`))
	}))
	t.Cleanup(answer.Close)
	c := channel(t, newTwilio(t))
	c.APIURL = answer.URL

	c.Say(notify.Message("t1", "Which night?"))

	if got := asked.Get("StatusCallback"); got != "https://tunnel.example"+StatusPath {
		t.Errorf("StatusCallback = %q", got)
	}
}

func TestAMessageTwilioRefusedIsOnARowNoChannelCarried(t *testing.T) {
	fake := newTwilio(t)
	fake.failFrom = 1
	c := channel(t, fake)

	text(c, KindMessage, "t7", "Putt Putt on Rata Ave is the closest.")

	held, err := c.Store.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 || held[0].Channel != "" {
		t.Errorf("a message no channel took is on %d rows: %+v", len(held), held)
	}
}

func TestOneLongMessageIsARowPerPart(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)

	long := strings.TrimSpace(strings.Repeat("the whole itinerary, in order. ", 200))
	text(c, KindMessage, "t7", long)

	sent := fake.messages()
	held, err := c.Store.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) < 2 {
		t.Fatalf("the message went out in %d parts, which is not a split", len(sent))
	}
	if len(held) != len(sent) {
		t.Errorf("%d parts went out and the table holds %d rows", len(sent), len(held))
	}
	for at, one := range held {
		if one.Body != strings.TrimSpace(sent[at].Get("Body")) {
			t.Errorf("row %d is %q and the message was %q", at, one.Body, sent[at].Get("Body"))
		}
	}
}

func TestWhatWasSaidWithNoThreadIsStillWrittenDown(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)
	c.APIURL, c.AccountSID = "", ""

	c.Say(notify.Message("t7", "Putt Putt on Rata Ave is the closest."))

	held, err := c.Store.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 || held[0].Author != store.AuthorAgent {
		t.Fatalf("what was said with no thread is on %d rows: %+v", len(held), held)
	}
}

func TestASecretIsNotOnTheRowEither(t *testing.T) {
	fake := newTwilio(t)
	c := channel(t, fake)

	text(c, KindMessage, "t7", "the token is "+testToken)

	held, err := c.Store.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 1 {
		t.Fatalf("the table holds %d messages", len(held))
	}
	if strings.Contains(held[0].Body, testToken) {
		t.Errorf("the row carries the token: %q", held[0].Body)
	}
}
