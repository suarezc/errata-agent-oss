package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

func (s *scripted) shownEvents(t *testing.T, artifactID string) []map[string]any {
	t.Helper()
	events, err := s.store.ArtifactEventsOfType(artifactID, EventPictureShown)
	if err != nil {
		t.Fatal(err)
	}
	out := []map[string]any{}
	for _, event := range events {
		payload := map[string]any{}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		payload["step"] = *event.StepID
		out = append(out, payload)
	}
	return out
}

// A tell says whether the agent was shown a picture, so the agent cannot send a
// worker's checkout picture as a seating chart it never saw.
func TestATellSaysOfEachPictureWhetherTheAgentWasShownIt(t *testing.T) {
	s := scriptedStep(t, "pick seat G7 and show the owner the seat map")
	s.reach(&said{})
	shot := s.shot(t, 1, "the checkout with G7, the fees and the total")
	worker := s.step
	agent, err := s.store.AddStep(store.StepInput{TaskID: s.task.ID, Kind: store.KindLoop,
		Title: "the conversation"})
	if err != nil {
		t.Fatal(err)
	}
	s.step = agent
	const call = `{"messages":[{"text":"Here is the seating chart.","attach":"%s"}]}`

	out := s.tells(t, strings.Replace(call, "%s", shot.ID, 1))
	if !strings.Contains(out, `"shown":"no"`) {
		t.Errorf("a picture nobody showed the agent is not said to be unseen: %s", out)
	}

	s.runner.shown(s.task, worker, shot.ID, "")
	out = s.tells(t, strings.Replace(call, "%s", shot.ID, 1))
	if !strings.Contains(out, `"shown":"no"`) {
		t.Errorf("a picture shown to the worker is said to be seen by the agent: %s", out)
	}

	earlier, err := s.store.AddStep(store.StepInput{TaskID: s.task.ID, Kind: store.KindLoop,
		Title: "the conversation, an earlier message"})
	if err != nil {
		t.Fatal(err)
	}
	s.runner.shown(s.task, earlier, shot.ID, boxChannel)
	teller := s.teller(t)
	teller.channel = boxChannel
	answer, _, failure := teller.run(t.Context(), model.FunctionCall{
		Name: schema.TellTool, Arguments: json.RawMessage(strings.Replace(call, "%s", shot.ID, 1)),
	})
	if failure != nil {
		t.Fatal(failure)
	}
	if !strings.Contains(answer.Output, `"shown":"yes"`) {
		t.Errorf("a picture shown on the agent's channel is not said to be seen: %s", answer.Output)
	}

	events := s.toldEvents(t)
	if shown, _ := events[len(events)-1]["shown"].(string); shown != schema.Yes {
		t.Errorf("the record of the last tell says shown %q", shown)
	}

	words := s.tells(t, `{"messages":[{"text":"No picture on this one."}]}`)
	if strings.Contains(words, `"shown"`) {
		t.Errorf("a message with no picture says whether one was shown: %s", words)
	}
}

func TestAPictureACommandReadsOffTheRecordIsShownOnTheChannel(t *testing.T) {
	s, hands, session := shellStep(t, "http://192.168.1.43:3839")
	leaseBox(t, s.store, "192.168.1.60")
	shot := s.shot(t, 1, "the checkout")
	other := s.shot(t, 2, "the seat map")
	session.during = func(token string) {
		call, err := s.runner.BoxCallFor(token, "192.168.1.60:41000")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := call.Get(shot.ID); err != nil {
			t.Fatal(err)
		}
		for _, from := range []string{shot.ID, other.ID} {
			if _, err := call.Show(from, "", "a picture", pictureBytes(t)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, extra := runBash(t, hands, "errata files read "+shot.ID); len(extra) != 2 {
		t.Fatalf("%d pictures followed the output", len(extra))
	}
	shown := s.shownEvents(t, shot.ID)
	if len(shown) != 1 || shown[0]["channel"] != boxChannel {
		t.Errorf("the picture the command read is shown as %+v", shown)
	}
	if unread := s.shownEvents(t, other.ID); len(unread) != 0 {
		t.Errorf("a picture the command never read off the record is shown as %+v", unread)
	}
}

func TestAPictureReadFromALocalCopyOfAStoredFileIsShownAsThatFile(t *testing.T) {
	s, hands, session := shellStep(t, "http://192.168.1.43:3839")
	leaseBox(t, s.store, "192.168.1.60")
	shot := s.shot(t, 1, "the seat map")
	copied := sha256.Sum256([]byte("the seat map"))
	elsewhere := sha256.Sum256([]byte("a photo the box made itself"))
	commands := []func(*BoxCall){
		func(call *BoxCall) {
			if _, err := call.Get(shot.ID); err != nil {
				t.Fatal(err)
			}
		},
		func(call *BoxCall) {
			for _, sum := range [][32]byte{copied, elsewhere} {
				if _, err := call.Show("", hex.EncodeToString(sum[:]), "seats.png",
					pictureBytes(t)); err != nil {
					t.Fatal(err)
				}
			}
		},
	}
	for _, command := range commands {
		session.during = func(token string) {
			call, err := s.runner.BoxCallFor(token, "192.168.1.60:41000")
			if err != nil {
				t.Fatal(err)
			}
			command(call)
		}
		runBash(t, hands, "errata files get "+shot.ID+" && errata files read seats.png")
	}
	shown := s.shownEvents(t, shot.ID)
	if len(shown) != 1 || shown[0]["channel"] != boxChannel {
		t.Errorf("the local copy of the stored picture is shown as %+v", shown)
	}
	all, err := s.store.EventsOfType(EventPictureShown, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 1 {
		t.Errorf("a picture the box made itself was recorded as a stored one: %d events", len(all))
	}
}

func TestALookFilesBothPicturesAsAskedForAndRecordsTheOneItHandsOver(t *testing.T) {
	h, _, extra := looking(t, probeResult{URL: "https://regmovies.example/seats"})
	if len(extra) != 1 {
		t.Fatalf("the look handed back %d items", len(extra))
	}
	db := h.tools.runner.Store
	artifacts, err := db.ListArtifacts(h.tools.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, artifact := range artifacts {
		view, _ := artifact.Meta["view"].(string)
		if taken, _ := artifact.Meta[MetaTaken].(string); taken != prompts.TakenAsked ||
			!strings.Contains(artifact.Body, "asked for by the worker") {
			t.Errorf("the %s from a look is filed as %q: %s", view, taken, artifact.Body)
		}
		shown, err := db.ArtifactEventsOfType(artifact.ID, EventPictureShown)
		if err != nil {
			t.Fatal(err)
		}
		if want := map[string]int{ViewWindow: 1, ViewPage: 0}[view]; len(shown) != want {
			t.Errorf("the %s was recorded as shown %d times, want %d", view, len(shown), want)
		}
	}
}
