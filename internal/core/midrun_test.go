package core

import (
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/store"
)

const (
	menuAsk   = "give me some of their top menu items"
	menuSaid  = "The rib eye and the key lime pie."
	otherAsk  = "also give me the menu for the one in peoria"
	otherSaid = "Peoria has the same board, plus the crab cakes."

	workerMarker = "You are errata-agent"
)

func waitFor(ok func() bool) bool {
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if ok() {
			return true
		}
		time.Sleep(2 * time.Millisecond)
	}
	return false
}

func mockOf(t *testing.T, c *Core) *model.MockProvider {
	t.Helper()
	provider, err := c.Models.Get(model.ProviderMock)
	if err != nil {
		t.Fatal(err)
	}
	mock, ok := provider.(*model.MockProvider)
	if !ok {
		t.Fatal("this core is not on the mock")
	}
	return mock
}

func loopTurns(t *testing.T, c *Core) int {
	t.Helper()
	n := 0
	for _, asked := range mockOf(t, c).Asked() {
		if strings.Contains(model.MockPrompt(asked), workerMarker) {
			n++
		}
	}
	return n
}

func queuedCount(c *Core) int {
	found, err := c.Store.EventsOfType(EventLoopQueued, 100)
	if err != nil {
		return 0
	}
	return len(found)
}

func TestAMessageDuringTheLastTurnIsReadByARunOfItsOwn(t *testing.T) {
	holding := make(chan struct{})
	c := loop(t, append([]model.MockRule{{
		When: menuAsk, Unless: writerMarker, Times: 1, Call: tellCall(menuSaid),
	}, {

		When: menuAsk, Unless: writerMarker, Times: 1, Hold: holding, Reply: "",
	}}, telling2(otherAsk, otherSaid)...)...)
	channel := carries(c, false)

	c.Read(menuAsk)

	if !waitFor(func() bool { return loopTurns(t, c) > 1 }) {
		t.Fatal("the first message never reached its last turn")
	}
	c.Read(otherAsk)
	if !waitFor(func() bool { return queuedCount(c) == 1 }) {
		t.Fatal("the second message did not land on the window during the run")
	}
	close(holding)
	c.Wait()

	prompts := wordsOf(t, c)
	if len(prompts) < 2 {
		t.Fatalf("loop turns = %d, want the turn that was held and the run that "+
			"read what arrived during it", len(prompts))
	}
	if messageAt(prompts[len(prompts)-1], otherAsk) < 0 {
		t.Fatalf("the follow-up run never saw the second message:\n%s",
			prompts[len(prompts)-1])
	}

	said := channel.bodies()
	if len(said) != 2 || said[0] != menuSaid || said[1] != otherSaid {
		t.Fatalf("the owner was sent %q", said)
	}

	followed := events(t, c, EventLoopFollowed)
	if len(followed) != 1 || followed[0]["items"] != float64(1) {
		t.Fatalf("loop.followed = %+v, want the one run that read the one item", followed)
	}
}

func TestAMessagePushedAtTheReleaseIsStillRead(t *testing.T) {
	c := loop(t, append(
		telling2(menuAsk, menuSaid),
		telling2(otherAsk, otherSaid)...)...)
	channel := carries(c, false)

	var once sync.Once
	atRelease = func() {
		once.Do(func() {
			c.Read(otherAsk)
			waitFor(func() bool { return queuedCount(c) == 1 })
		})
	}
	t.Cleanup(func() { atRelease = nil })

	c.Read(menuAsk)
	c.Wait()

	if queuedCount(c) != 1 {
		t.Fatalf("loop.queued × %d: the message did not race the release", queuedCount(c))
	}
	if len(events(t, c, EventLoopFollowed)) != 1 {
		t.Fatal("nothing ran after the release, so nobody read the message")
	}
	said := channel.bodies()
	if len(said) != 2 || said[1] != otherSaid {
		t.Fatalf("the owner was sent %q", said)
	}
}

func TestTheFollowUpRunsAreBoundedAndTheRestIsReadOnTheNextWake(t *testing.T) {

	messages := make([]string, runsAtOnce+1)
	holds := make([]chan struct{}, runsAtOnce+1)
	rules := []model.MockRule{}
	for i := range messages {
		messages[i] = "message " + strconv.Itoa(i+1)
		holds[i] = make(chan struct{})
		rules = append(rules,
			model.MockRule{
				When: messages[i], Unless: writerMarker, Times: 1,
				Call: tellCall("answering " + messages[i]),
			},
			model.MockRule{
				When: messages[i], Unless: writerMarker, Times: 1,
				Hold: holds[i], Reply: "",
			})
	}
	c := loop(t, rules...)
	channel := carries(c, false)

	c.Read(messages[0])
	for i := 0; i < runsAtOnce; i++ {

		if !waitFor(func() bool { return loopTurns(t, c) > 2*i+1 }) {
			t.Fatalf("run %d never reached its last turn", i+1)
		}
		c.Read(messages[i+1])
		if !waitFor(func() bool { return queuedCount(c) == i+1 }) {
			t.Fatalf("%s did not land during run %d", messages[i+1], i+1)
		}
		close(holds[i])
	}
	c.Wait()

	flooded := events(t, c, EventLoopFlooded)
	if len(flooded) != 1 || flooded[0]["runs"] != float64(runsAtOnce) ||
		flooded[0]["waiting"] != float64(1) {
		t.Fatalf("loop.flooded = %+v", flooded)
	}
	if said := channel.bodies(); len(said) != runsAtOnce {
		t.Fatalf("the owner was sent %d answers, want %d: %q", len(said), runsAtOnce, said)
	}

	last := messages[runsAtOnce]
	close(holds[runsAtOnce])
	c.Read("and one more thing")
	c.Wait()
	if !waitFor(func() bool { return len(channel.bodies()) > runsAtOnce }) {
		t.Fatal("the next wake said nothing")
	}
	said := channel.bodies()
	if said[runsAtOnce] != "answering "+last {
		t.Fatalf("the next wake answered %q, want the message the bound left", said[runsAtOnce])
	}
}

func TestTwoMessagesInARowAreOneSpanNamedForTheFirst(t *testing.T) {
	holding := make(chan struct{})
	c := loop(t, append([]model.MockRule{{
		When: menuAsk, Unless: writerMarker, Times: 1, Call: tellCall(menuSaid),
	}, {
		When: menuAsk, Unless: writerMarker, Times: 1, Hold: holding, Reply: "",
	}}, telling2(otherAsk, otherSaid)...)...)
	carries(c, false)

	c.Read(menuAsk)
	if !waitFor(func() bool { return loopTurns(t, c) > 1 }) {
		t.Fatal("the first message never reached its last turn")
	}
	c.Read(otherAsk)
	if !waitFor(func() bool { return queuedCount(c) == 1 }) {
		t.Fatal("the second message did not land on the window during the run")
	}
	close(holding)
	c.Wait()

	first := spanThatSaid(t, c, menuSaid)
	second := spanThatSaid(t, c, otherSaid)
	if first.ID != second.ID {
		t.Errorf("two messages in a row wrote two work orders, %q (%s) and %q (%s)",
			first.Goal, first.ID, second.Goal, second.ID)
	}
	if first.Goal != menuAsk {
		t.Errorf("the span is named %q, want the message the run that opened it "+
			"started on, %q", first.Goal, menuAsk)
	}

	joined := events(t, c, EventLoopJoined)
	if len(joined) != 1 || joined[0]["how"] != "handed" {
		t.Errorf("loop.joined = %+v, want the one follow-up run that joined the "+
			"span the conversation was working in", joined)
	}
	if opened := events(t, c, EventTaskCreated); len(opened) != 1 {
		t.Errorf("task.created × %d, want the one work order (%+v)", len(opened), opened)
	}
}

func spanThatSaid(t *testing.T, c *Core, said string) store.Task {
	t.Helper()
	spans, err := c.Store.ListTasks()
	if err != nil {
		t.Fatal(err)
	}
	for _, span := range spans {
		artifacts, err := c.Store.ListArtifacts(span.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, artifact := range artifacts {
			if artifact.Kind == store.KindAnswer && strings.Contains(artifact.Body, said) {
				return span
			}
		}
	}
	t.Fatalf("no span carries the answer %q", said)
	return store.Task{}
}
