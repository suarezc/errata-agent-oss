package server

import (
	"net/http"
	"strings"
	"testing"

	"errata-agent/internal/channel/whatsapp"
	"errata-agent/internal/core"
)

const routerSystem = "You are errata-agent"

func TestAMessageIsReadAndActedOn(t *testing.T) {
	c := newClient(t, telling(routerSystem,
		"The closest minigolf is Putt Putt on Rata Ave.")...)

	var read struct {
		Kind   string   `json:"kind"`
		Kinds  []string `json:"kinds"`
		TaskID string   `json:"taskId"`
		Reply  string   `json:"reply"`
	}
	c.do(http.MethodPost, "/messages",
		map[string]any{"text": "where is the closest minigolf"}, http.StatusOK, &read)

	if read.Kind != core.InboundLoop || read.TaskID == "" {
		t.Fatalf("the message was read as %+v", read)
	}
	task, err := c.store.GetTask(read.TaskID)
	if err != nil || task.Goal != "where is the closest minigolf" {
		t.Errorf("the span the message opened = %+v, %v", task, err)
	}

	answer, err := core.Answer(c.store, read.TaskID)
	if err != nil || !strings.Contains(answer, "Putt Putt") {
		t.Errorf("the answer = %q (%v)", answer, err)
	}
}

func TestAnEmptyMessageIsRefused(t *testing.T) {
	c := newClient(t)
	c.do(http.MethodPost, "/messages", map[string]any{"text": "  "},
		http.StatusBadRequest, nil)
}

func TestTheReplyToAMessageGoesToThePhone(t *testing.T) {
	c := newClient(t, telling(routerSystem,
		"The closest minigolf is Putt Putt on Rata Ave.")...)
	fake := reachable(t, c, &whatsapp.Channel{
		AccountSID: twilioSID, AuthToken: twilioToken, PublicURL: publicURL,
	})

	var read struct {
		TaskID string `json:"taskId"`
	}
	c.do(http.MethodPost, "/messages",
		map[string]any{"text": "where is the closest minigolf"}, http.StatusOK, &read)
	c.core.Wait()

	const said = "The closest minigolf is Putt Putt on Rata Ave."
	fake.saidSomethingLike(t, said)
	found := false
	for _, out := range c.channelEvents(t, whatsapp.EventOutbound) {
		if text, _ := out["text"].(string); text == said {
			found = true
		}
	}
	if !found {
		t.Errorf("what the run wrote is on no channel.outbound: %+v",
			c.channelEvents(t, whatsapp.EventOutbound))
	}
}
