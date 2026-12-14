package server

import (
	"net/http"
	"testing"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/store"
)

func TestAMessageThroughTheAPIIsOnTheSaidLayerBothWays(t *testing.T) {
	c := newClient(t, telling(routerSystem,
		"The closest minigolf is Putt Putt on Rata Ave.")...)
	reachable(t, c, &whatsapp.Channel{
		AccountSID: twilioSID, AuthToken: twilioToken, PublicURL: publicURL,
	})

	c.do(http.MethodPost, "/messages",
		map[string]any{"text": "where is the closest minigolf"}, http.StatusOK, nil)
	c.core.Wait()

	held, err := c.store.Messages("", 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 2 {
		t.Fatalf("the conversation is %d rows: %+v", len(held), held)
	}
	heard, said := held[0], held[1]
	if heard.Author != store.AuthorOwner || heard.Body != "where is the closest minigolf" {
		t.Errorf("what the owner said is %+v", heard)
	}
	if said.Author != store.AuthorAgent ||
		said.Body != "The closest minigolf is Putt Putt on Rata Ave." {
		t.Errorf("what the agent said is %+v", said)
	}
	for _, one := range held {
		if one.Channel != whatsapp.Name || one.Origin != store.OriginLive {
			t.Errorf("a live row says channel %q origin %q", one.Channel, one.Origin)
		}
		if one.At == "" || one.ObservationID == 0 {
			t.Errorf("a row has no spine: %+v", one)
		}
	}

	hits, err := c.store.SearchMessages([]string{"minigolf"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 {
		t.Errorf("the word both sides used found %d messages: %+v", len(hits), hits)
	}
}
