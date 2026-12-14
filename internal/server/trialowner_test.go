package server

import (
	"net/http"
	"testing"
	"time"

	"errata-agent/internal/model"
)

func TestTheOwnerIsPlayedOnlyOnATrialServerAndLeavesNoEvent(t *testing.T) {
	c := newClient(t, model.MockRule{When: "Shall I book it", Reply: "Yes, book it."})
	ask := map[string]string{
		"system": "You own a phone.", "user": "Assistant: Shall I book it?\n\nYour reply, or NOTHING:",
	}

	c.do(http.MethodPost, "/trial/owner", ask, http.StatusBadRequest, nil)

	c.server.ctx.Clock = &Clock{at: time.Now(), trial: true}
	before, err := c.store.LatestEventID()
	if err != nil {
		t.Fatal(err)
	}
	var answer trialOwnerAnswer
	c.do(http.MethodPost, "/trial/owner", ask, http.StatusOK, &answer)
	if answer.Text != "Yes, book it." {
		t.Errorf("answer = %+v", answer)
	}
	after, err := c.store.LatestEventID()
	if err != nil {
		t.Fatal(err)
	}
	if after != before {
		t.Errorf("the latest event went from %d to %d", before, after)
	}
}
