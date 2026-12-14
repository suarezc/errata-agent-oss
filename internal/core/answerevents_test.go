package core

import (
	"testing"

	"errata-agent/internal/notify"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

func TestTheRecordReadsTheEventsThatSendAnAnswer(t *testing.T) {
	if store.AnswerEvents.Told != runner.EventStepTold {
		t.Errorf("the record reads %q and tell writes %q", store.AnswerEvents.Told, runner.EventStepTold)
	}
	if store.AnswerEvents.Said != EventLoopSaid {
		t.Errorf("the record reads %q and the loop writes %q", store.AnswerEvents.Said, EventLoopSaid)
	}
	if store.DeliverySent != notify.DeliverySent {
		t.Errorf("the record reads %q and the channel writes %q", store.DeliverySent, notify.DeliverySent)
	}
}
