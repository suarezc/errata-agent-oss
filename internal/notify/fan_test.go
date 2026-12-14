package notify

import (
	"errors"
	"strings"
	"sync"
	"testing"
)

type recorder struct {
	mu   sync.Mutex
	said []Moment
}

func (r *recorder) Say(moment Moment) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.said = append(r.said, moment)
}

func (r *recorder) moments() []Moment {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Moment(nil), r.said...)
}

type refuser struct{ err error }

func (f refuser) Say(Moment)           {}
func (f refuser) Deliver(Moment) error { return f.err }

func TestTheMomentsTheLoopBuilds(t *testing.T) {

	said := Message("t7", "There is a CAPTCHA in front of the price list.")
	if said.Kind != KindMessage || !strings.Contains(said.Body, "CAPTCHA") {
		t.Errorf("message = %+v", said)
	}

	cancelled := Cancelled("t7", "Get 40 units of FW-220 ordered.")
	if cancelled.Kind != KindCancelled || cancelled.Body != "" ||
		cancelled.Goal != "Get 40 units of FW-220 ordered." {
		t.Errorf("cancelled = %+v", cancelled)
	}

	if shown := Message("t7", "here it is").Showing("https://x/y.png"); shown.Media == "" {
		t.Error("Showing did not put the picture on the moment")
	}
}

func TestTheFanSaysEveryMomentOnEveryChannel(t *testing.T) {
	one, two := &recorder{}, &recorder{}
	fan := Fan{Channels: []Channel{one, two}}
	fan.Say(Message("t1", "well?"))
	if len(one.moments()) != 1 || len(two.moments()) != 1 {
		t.Fatalf("channels saw %d and %d", len(one.moments()), len(two.moments()))
	}

	Fan{}.Say(Message("t1", "well?"))
}

func TestACalledOffTaskStillSaysWhatItWrote(t *testing.T) {

	seen := &recorder{}
	fan := Fan{Channels: []Channel{seen}}
	fan.Say(Scope("dead", "well?"))
	fan.Say(Cancelled("dead", "goal"))
	fan.Say(Message("", "5:20"))
	if got := seen.moments(); len(got) != 3 {
		t.Fatalf("the fan swallowed a moment: %+v", got)
	}
}

func TestAHeldMomentIsNotSentYet(t *testing.T) {
	seen := &recorder{}
	fan := Fan{
		Channels: []Channel{seen},
		Held:     func(m Moment) bool { return m.Kind == KindMessage },
	}
	fan.Say(Message("t1", "later"))
	fan.Say(Scope("t1", "now"))
	got := seen.moments()
	if len(got) != 1 || got[0].Kind != KindScope {
		t.Errorf("held = %+v", got)
	}
	if !fan.Withheld(Message("t1", "later")) {
		t.Error("Withheld does not say what Say acted on")
	}
}

func TestSendReportsTheFirstChannelThatCouldNotCarryIt(t *testing.T) {
	shut := errors.New("the number is not carried for")
	seen := &recorder{}
	fan := Fan{Channels: []Channel{refuser{err: shut}, seen}}
	if err := fan.Send(Message("t1", "well?")); !errors.Is(err, shut) {
		t.Errorf("Send = %v, want %v", err, shut)
	}

	if len(seen.moments()) != 1 {
		t.Error("a failed channel stopped the one after it")
	}

	if err := (Fan{Channels: []Channel{seen}}).Send(Message("t1", "?")); err != nil {
		t.Errorf("Send = %v, want nil", err)
	}
}

func TestPermanentReadsAShutDoorOffTheError(t *testing.T) {
	if Permanent(errors.New("weather")) {
		t.Error("an ordinary error was read as a door that will not open")
	}
	if !Permanent(shutDoor{}) {
		t.Error("a permanent failure was read as weather")
	}
}

type shutDoor struct{}

func (shutDoor) Error() string   { return "credentials refused" }
func (shutDoor) Permanent() bool { return true }
