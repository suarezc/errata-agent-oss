package runner

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/owner"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

func (s *scripted) teller(t *testing.T) *instruments {
	t.Helper()
	seat := s.seat
	if seat == 0 {
		seat = schema.Agent
	}
	return &instruments{
		runner: s.runner, task: s.task, step: s.step,
		seat:     seat,
		eventIDs: ids(s.task.ID, s.step.ID),
		caller: &Caller{
			Store: s.store, LogPath: turnlog.StepPath(s.task.ID, s.step.ID),
			StepID: s.step.ID, Secrets: s.runner.secretsFor(s.step.ID),
		},
	}
}

func (s *scripted) tells(t *testing.T, arguments string) string {
	t.Helper()
	out, _, failure := s.teller(t).run(t.Context(), model.FunctionCall{
		Name: schema.TellTool, Arguments: json.RawMessage(arguments),
	})
	if failure != nil {
		t.Fatalf("the tell failed the step: %+v", failure)
	}
	return out.Output
}

func (s *scripted) told(t *testing.T) []store.Artifact {
	t.Helper()
	artifacts, err := s.store.ListArtifacts(s.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := []store.Artifact{}
	for _, a := range artifacts {
		if a.Kind != store.KindAnswer {
			continue
		}
		if said, _ := a.Meta[store.MetaTold].(bool); said {
			out = append(out, a)
		}
	}
	return out
}

func (s *scripted) toldEvents(t *testing.T) []map[string]any {
	t.Helper()
	events, err := s.store.EventsForTask(s.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := []map[string]any{}
	for _, event := range events {
		if event.Type != EventStepTold {
			continue
		}
		payload := map[string]any{}
		if err := json.Unmarshal(event.Payload, &payload); err != nil {
			t.Fatal(err)
		}
		out = append(out, payload)
	}
	return out
}

func (s *said) messages() []notify.Moment {
	out := []notify.Moment{}
	for _, moment := range s.moments {
		if moment.Kind == notify.KindMessage {
			out = append(out, moment)
		}
	}
	return out
}

const toldKyoto = "Three hostels in Kyoto with beds under ¥3,000.\n" +
	"Paper Hostel Sanjo — ¥2,650 a bed.\n" +
	"Checking each one for the nights around the 20th–22nd; send me the exact " +
	"nights if you have them."

func TestATellReachesTheOwnerAndTheStepGoesOn(t *testing.T) {
	s := scriptedStep(t, "find three hostels in Kyoto",
		model.MockRule{
			Unless: `"sent":`, Times: 1,
			Call: model.Calls(schema.TellTool, `{"messages":[{"text": `+
				string(mustJSON(t, toldKyoto))+`, "kind": null, "attach": null}]}`),
		},

		model.MockRule{
			When:  `{"status":"ok","sent":[{"n":1,`,
			Reply: "Three hostels, priced.",
		},
	)
	heard := &said{}
	s.reach(heard)

	status, summary := s.runStep(t, s.step, false)
	if status != store.StepDone {
		t.Fatalf("the step landed %s: %s", status, summary)
	}

	said := heard.messages()
	if len(said) != 1 || said[0].Body != toldKyoto {
		t.Fatalf("the owner heard %+v", heard.moments)
	}
	if said[0].Media != "" {
		t.Errorf("a tell with nothing attached carried %q", said[0].Media)
	}

	messages := s.told(t)
	if len(messages) != 1 || messages[0].Body != toldKyoto {
		t.Fatalf("the message artifacts are %+v", messages)
	}
	if title := messages[0].Title; title != "Three hostels in Kyoto with beds under ¥3,000." {
		t.Errorf("the told message is called %q", title)
	}
	events := s.toldEvents(t)
	if len(events) != 1 {
		t.Fatalf("%s events = %+v", EventStepTold, events)
	}
	if id, _ := events[0]["artifact"].(string); id != messages[0].ID {
		t.Errorf("the event is about %q and the artifact is %s", id, messages[0].ID)
	}
	if chars, _ := events[0]["chars"].(float64); int(chars) != len(toldKyoto) {
		t.Errorf("the event says %v characters, and the message is %d", chars, len(toldKyoto))
	}
	if _, named := events[0]["attach"]; named {
		t.Errorf("a tell with nothing attached wrote %+v", events[0])
	}
}

func TestATellCanCarryTheStepsOwnScreenshot(t *testing.T) {
	s := scriptedStep(t, "book the garden-side room")
	heard := &said{}
	s.reach(heard)
	shot := s.shot(t, 1, "the checkout with the total on it")

	out := s.tells(t, `{"messages":[{"text":"The room is on the checkout page at `+
		`$44.20.","attach":"`+shot.ID+`"}]}`)
	if !strings.Contains(out, `"attached":"`+AttachedPicture+`"`) {
		t.Fatalf("the tell answered %q", out)
	}
	said := heard.messages()
	if len(said) != 1 {
		t.Fatalf("the owner heard %+v", heard.moments)
	}
	if !strings.Contains(said[0].Media, owner.SharePath) {
		t.Errorf("the picture's address on the message was %q", said[0].Media)
	}

	sent := s.media(t)
	if len(sent) != 1 {
		t.Fatalf("%s events = %+v", notify.EventMedia, sent)
	}
	if id, _ := sent[0]["media"].(string); id != shot.ID {
		t.Errorf("the picture that went out was %q, and the shot is %s", id, shot.ID)
	}
	if strings.Contains(said[0].Body, owner.SharePath) {
		t.Errorf("the words carried the address as well: %q", said[0].Body)
	}

	for _, payload := range s.toldEvents(t) {
		if strings.Contains(strings.Join(fieldsOf(payload), " "), owner.SharePath) {
			t.Errorf("the address was written down: %v", payload)
		}
	}
}

func TestATellCanHandOverWhatTheStepWrote(t *testing.T) {
	s := scriptedStep(t, "compare the three")
	heard := &said{}
	s.reach(heard)
	report, err := s.store.AddArtifact(store.ArtifactInput{
		TaskID: s.task.ID, StepID: s.step.ID, Kind: store.KindReport,
		Title: "The three, compared", Body: "Paper Hostel Sanjo — …",
	})
	if err != nil {
		t.Fatal(err)
	}

	const words = "The three are compared. Pricing each one next."
	out := s.tells(t, `{"messages":[{"text":"`+words+`","attach":"`+report.ID+`"}]}`)
	if !strings.Contains(out, `"attached":"`+AttachedFile+`"`) {
		t.Fatalf("the tell answered %q", out)
	}
	said := heard.messages()
	if len(said) != 1 {
		t.Fatalf("the owner heard %+v", heard.moments)
	}

	if !strings.Contains(said[0].Media, owner.SharePath) {
		t.Errorf("the document went out as %q", said[0].Media)
	}
	if said[0].Body != words {
		t.Errorf("the message was %q, want the words alone", said[0].Body)
	}
	shares, err := s.store.ListShares()
	if err != nil || len(shares) != 2 {
		t.Fatalf("shares = %+v (%v)", shares, err)
	}
	scopes := map[string]store.Share{}
	for _, share := range shares {
		scopes[share.Scope] = share
	}
	private, carrier := scopes[store.ShareOwner], scopes[store.ShareCarrier]
	if private.ID == "" || private.ExpiresAt != nil {
		t.Errorf("the owner's link = %+v", private)
	}
	if carrier.ID == "" || carrier.ExpiresAt == nil {
		t.Fatalf("the carrier's address = %+v", carrier)
	}
	if until, err := time.Parse(time.RFC3339, *carrier.ExpiresAt); err != nil ||
		time.Until(until) > owner.CarrierWindow {
		t.Errorf("the carrier's address lasts until %s", *carrier.ExpiresAt)
	}
	if !strings.Contains(said[0].Media, carrier.Key) {
		t.Errorf("the carrier was handed %q, not its own address", said[0].Media)
	}

	if !strings.Contains(said[0].Media, owner.Raw+"=1") {
		t.Errorf("the address the transport was given was %q", said[0].Media)
	}

	sent := s.media(t)
	if len(sent) != 1 {
		t.Fatalf("%s events = %+v", notify.EventMedia, sent)
	}
	if id, _ := sent[0]["media"].(string); id != report.ID {
		t.Errorf("what went out was %q, and the report is %s", id, report.ID)
	}
	events, err := s.store.EventsForTask(s.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, event := range events {
		for _, share := range shares {
			if strings.Contains(string(event.Payload), share.Key) {
				t.Fatalf("the %s event carries a key: %s", event.Type, event.Payload)
			}
		}
	}
	if got, _ := sent[0]["share"].(string); got != private.ID {
		t.Errorf("%s names the owner's link %q, want %s", notify.EventMedia, got, private.ID)
	}
	if got, _ := sent[0]["carrier"].(string); got != carrier.ID {
		t.Errorf("%s names the carrier's address %q, want %s", notify.EventMedia, got, carrier.ID)
	}
}

func TestATellSaysSoWhenTheAttachmentCannotGo(t *testing.T) {
	s := scriptedStep(t, "compare the three")
	heard := &said{}
	s.reach(heard)
	empty, err := s.store.AddArtifact(store.ArtifactInput{
		TaskID: s.task.ID, StepID: s.step.ID, Kind: store.KindReport,
		Title: "Nothing in it", Body: "   ",
	})
	if err != nil {
		t.Fatal(err)
	}

	const words = "Here is where the three stand."
	out := s.tells(t, `{"messages":[{"text":"`+words+`","attach":"`+empty.ID+`"}]}`)
	if !strings.Contains(out, `"dropped":"`+empty.ID+`"`) ||
		!strings.Contains(out, `"reason":"`+TellNothingToSend+`"`) {
		t.Fatalf("the tell answered %q", out)
	}
	said := heard.messages()
	if len(said) != 1 || said[0].Body != words {
		t.Fatalf("the owner heard %+v", heard.moments)
	}
	if said[0].Media != "" {
		t.Errorf("an artifact with nothing in it went out as %q", said[0].Media)
	}
	if sent := s.media(t); len(sent) != 0 {
		t.Errorf("%s events = %+v", notify.EventMedia, sent)
	}

	out = s.tells(t, `{"messages":[{"text":"`+words+`","attach":"artifact-nope"}]}`)
	if !strings.Contains(out, `"reason":"`+TellNotOnRecord+`"`) {
		t.Errorf("an unknown id answered %q", out)
	}
}

func TestATellFromAPageFilledFromTheVaultSendsNoPicture(t *testing.T) {
	s := scriptedStep(t, "book the garden-side room")
	heard := &said{}
	s.reach(heard)
	s.fillFromVault(t)
	shot := s.shot(t, 1, "the checkout with the card number in the field")

	const words = "The card is in and the page is at the confirm button."
	out := s.tells(t, `{"messages":[{"text":"`+words+`","attach":"`+shot.ID+`"}]}`)
	said := heard.messages()
	if len(said) != 1 || said[0].Body != words {
		t.Fatalf("the owner heard %+v", heard.moments)
	}
	if said[0].Media != "" {
		t.Errorf("a page filled from the vault sent %q", said[0].Media)
	}
	if sent := s.media(t); len(sent) != 0 {
		t.Errorf("%s events = %+v", notify.EventMedia, sent)
	}

	if !strings.Contains(out, `"dropped":"`+shot.ID+`"`) ||
		!strings.Contains(out, `"reason":"`+TellVaultTyped+`"`) {
		t.Errorf("the tell answered %q", out)
	}
}

func TestATellSendsNoPictureAWorkerTookOfAPageFilledFromTheVault(t *testing.T) {
	s := scriptedStep(t, "pick seat G7 and get to the payment page")
	heard := &said{}
	s.reach(heard)
	s.fillFromVault(t)
	shot := s.shot(t, 1, "the checkout with the card number in the field")
	agent, err := s.store.AddStep(store.StepInput{TaskID: s.task.ID, Kind: store.KindLoop,
		Title: "the conversation"})
	if err != nil {
		t.Fatal(err)
	}
	s.step = agent

	const words = "G7 is selected."
	out := s.tells(t, `{"messages":[{"text":"`+words+`","attach":"`+shot.ID+`"}]}`)
	said := heard.messages()
	if len(said) != 1 || said[0].Body != words {
		t.Fatalf("the owner heard %+v", heard.moments)
	}
	if said[0].Media != "" {
		t.Errorf("a worker's picture of a page filled from the vault went out as %q", said[0].Media)
	}
	if !strings.Contains(out, `"dropped":"`+shot.ID+`"`) ||
		!strings.Contains(out, `"reason":"`+TellVaultTyped+`"`) {
		t.Errorf("the tell answered %q", out)
	}
}

func TestOneCallCarriesSeveralMessagesInOrder(t *testing.T) {
	s := scriptedStep(t, "find three hostels in Kyoto")
	heard := &said{}
	s.reach(heard)

	out := s.tells(t, `{"messages":[`+
		`{"text":"Paper Hostel Sanjo — ¥2,650 a bed.","kind":null,"attach":null},`+
		`{"text":"https://paperhostel.example","kind":null,"attach":null},`+
		`{"text":"Which nights are yours?","kind":"missing","attach":null}]}`)
	if !strings.Contains(out, `"n":3`) || !strings.HasPrefix(out, `{"status":"ok"`) {
		t.Fatalf("three messages answered %q", out)
	}
	said := heard.messages()
	want := []string{
		"Paper Hostel Sanjo — ¥2,650 a bed.",
		"https://paperhostel.example",
		"Which nights are yours?",
	}
	if len(said) != len(want) {
		t.Fatalf("the owner heard %+v", heard.moments)
	}
	for at, body := range want {
		if said[at].Body != body {
			t.Errorf("message %d was %q, want %q", at+1, said[at].Body, body)
		}
	}

	artifacts, err := s.store.ListArtifacts(s.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(artifacts) != 3 {
		t.Errorf("the message artifacts are %+v", artifacts)
	}
	if events := s.toldEvents(t); len(events) != 3 {
		t.Errorf("%s events = %+v", EventStepTold, events)
	}
}

func TestAMessageWithNoWordsIsSkippedAndSaidSo(t *testing.T) {
	s := scriptedStep(t, "find three hostels in Kyoto")
	heard := &said{}
	s.reach(heard)

	out := s.tells(t, `{"messages":[{"text":"The first two are priced."},`+
		`{"text":"  "}]}`)
	if !strings.Contains(out, `{"n":2,"reason":"`+TellNoWords+`"}`) {
		t.Errorf("a call with one empty message answered %q", out)
	}
	if len(heard.messages()) != 1 {
		t.Errorf("the owner heard %+v", heard.moments)
	}
}

func TestATellWithNoWordsSendsNothing(t *testing.T) {
	s := scriptedStep(t, "find three hostels in Kyoto")
	heard := &said{}
	s.reach(heard)

	out := s.tells(t, `{"messages":[{"text":"   ","attach":null}]}`)
	if !strings.Contains(out, `"status":"`+schema.StatusRefused+`"`) {
		t.Errorf("an empty tell answered %q", out)
	}
	if len(heard.moments) != 0 {
		t.Errorf("the owner heard %+v", heard.moments)
	}
	if messages := s.told(t); len(messages) != 0 {
		t.Errorf("an empty tell wrote %+v", messages)
	}
	if events := s.toldEvents(t); len(events) != 0 {
		t.Errorf("an empty tell recorded %+v", events)
	}
}

func mustJSON(t *testing.T, text string) []byte {
	t.Helper()
	out, err := json.Marshal(text)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func fieldsOf(payload map[string]any) []string {
	out := []string{}
	for _, value := range payload {
		if said, ok := value.(string); ok {
			out = append(out, said)
		}
	}
	return out
}

func (s *scripted) shot(t *testing.T, n int, png string) store.Artifact {
	t.Helper()
	_, saved, err := s.runner.recordShot(s.task, s.step, n, []byte(png), nil,
		"the checkout", "", &Trail{})
	if err != nil {
		t.Fatal(err)
	}
	return saved.Window
}

func (s *scripted) fillFromVault(t *testing.T) {
	t.Helper()
	if err := s.store.Append(EventBrowserIntent,
		store.EventIDs{TaskID: s.task.ID, StepID: s.step.ID},
		map[string]any{"tool": schema.VaultFillTool, "detail": schema.VaultFillTool +
			` {"kind":"card","name":"0042","field":"number","label":"Card number"}`}); err != nil {
		t.Fatal(err)
	}
}

func TestATellSendsAPictureTheStepTookBeforeItFilledFromTheVault(t *testing.T) {
	s := scriptedStep(t, "pick a seat, show the owner the map, then get to the payment page")
	heard := &said{}
	s.reach(heard)
	seats := s.shot(t, 1, "the seat map with C4 in green")
	s.fillFromVault(t)
	checkout := s.shot(t, 2, "the checkout with the card number in the field")
	agent, err := s.store.AddStep(store.StepInput{TaskID: s.task.ID, Kind: store.KindLoop,
		Title: "the conversation"})
	if err != nil {
		t.Fatal(err)
	}
	s.step = agent

	out := s.tells(t, `{"messages":[{"text":"C4, marked in green.","attach":"`+seats.ID+`"},`+
		`{"text":"And the checkout.","attach":"`+checkout.ID+`"}]}`)
	said := heard.messages()
	if len(said) != 2 {
		t.Fatalf("the owner heard %+v", heard.moments)
	}
	if said[0].Media == "" {
		t.Errorf("the seat map, taken before the fill, did not go out: %s", out)
	}
	if said[1].Media != "" || !strings.Contains(out, `"dropped":"`+checkout.ID+`"`) {
		t.Errorf("the checkout, taken after the fill, went out: %s", out)
	}
}
