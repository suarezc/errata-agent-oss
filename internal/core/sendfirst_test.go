package core

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/tools"
)

type stamped struct {
	mu      sync.Mutex
	moments []notify.Moment
	at      []time.Time
}

func (s *stamped) Say(moment notify.Moment) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.moments = append(s.moments, moment)
	s.at = append(s.at, time.Now())
}

func (s *stamped) first(kind string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, moment := range s.moments {
		if moment.Kind == kind {
			return s.at[i], true
		}
	}
	return time.Time{}, false
}

func (s *stamped) body(kind string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, moment := range s.moments {
		if moment.Kind == kind {
			return moment.Body
		}
	}
	return ""
}

func hears(c *Core) *stamped {
	said := &stamped{}
	c.Push = notify.Fan{Channels: []notify.Channel{said}}
	c.Runner.Push = c.Push
	return said
}

func TestAnAskReachesTheOwnerBeforeAnythingIsFiled(t *testing.T) {
	const ask = "book me a table on Thursday"
	c := loop(t,
		model.MockRule{
			When: "You are errata-agent", Unless: "<call_output", Times: 1,
			Call: model.Calls(schema.TellTool,
				`{"messages":[{"text":"How many of you are there?","attach":null}]}`),
		},
		model.MockRule{When: "You are errata-agent", Reply: "Waiting on the number."})
	said := hears(c)
	inbound, err := c.Inbound(context.Background(), "whatsapp", ask)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()

	asked, told := said.first(notify.KindMessage)
	if !told {
		t.Fatal("the ask never reached the owner")
	}
	if body := said.body(notify.KindMessage); body != "How many of you are there?" {
		t.Errorf("what reached the owner = %q", body)
	}

	for _, event := range mustEvents(t, c, inbound.TaskID()) {
		switch event.Type {
		case EventWriterUpdated, tools.EventSiteNoted, EventStandingUpdated:
			at, _ := time.Parse(time.RFC3339, strings.TrimSpace(event.At))
			if at.Before(asked.Truncate(time.Second)) {
				t.Errorf("%s was written before the owner was asked", event.Type)
			}
		}
	}
}

func TestTheDeliverableIsWhatGoesOutAndTheLeadIsItsFirstLine(t *testing.T) {
	const ask = "find me a hotel in san francisco that might try a concierge AI"
	const summary = "One that fits, with who to ask, and two backups."
	const report = "Hotel Vesta, 55 5th St — https://www.vestahotels.example/vesta\n" +
		"Why it fits: a tech-forward property that already runs a guest app.\n" +
		"Who to ask: the GM, +1 415 555 0143, gm@hotelvesta.example\n" +
		"Backups: Yotel SF — https://www.yotel.com/sanfrancisco ; " +
		"Hotel Kabuki — https://www.kabuki.example/kabuki"
	c := loop(t, telling("You are errata-agent", summary+"\n\n"+report)...)
	said := hears(c)
	inbound, err := c.Inbound(context.Background(), "whatsapp", ask)
	if err != nil {
		t.Fatal(err)
	}
	c.Wait()

	body := said.body(notify.KindMessage)
	if !strings.HasPrefix(body, summary) {
		t.Errorf("the message does not open with what it is:\n%s", body)
	}
	if strings.Count(body, summary) != 1 {
		t.Errorf("the lead is said twice:\n%s", body)
	}
	if !strings.Contains(body, "Hotel Vesta") || !strings.Contains(body, "yotel.com") {
		t.Errorf("the owner did not get the deliverable:\n%s", body)
	}

	answer, _ := Answer(c.Store, inbound.TaskID())
	if answer != body {
		t.Errorf("the answer and the message differ:\n%q\n%q", answer, body)
	}
}

func TestAFinishWithNoDocumentSendsItsSummary(t *testing.T) {
	const ask = "what does the RFC say MUST means?"
	c := loop(t, telling("You are errata-agent",
		"It means an absolute requirement.")...)
	said := hears(c)
	if _, err := c.Inbound(context.Background(), "whatsapp", ask); err != nil {
		t.Fatal(err)
	}
	c.Wait()
	if body := said.body(notify.KindMessage); body != "It means an absolute requirement." {
		t.Errorf("what went out = %q", body)
	}
}

func mustEvents(t *testing.T, c *Core, taskID string) []store.Event {
	t.Helper()
	events, err := c.Store.EventsForTask(taskID)
	if err != nil {
		t.Fatal(err)
	}
	return events
}
