package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"errata-agent/internal/boxes"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/owner"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const boxChannel = "channel/main.jsonl"

// leaseBox writes a box leased to boxChannel that announced the given address.
func leaseBox(t *testing.T, db *store.Store, address string) store.Box {
	t.Helper()
	name := boxes.DefaultNames.Name(9300, "abcdef012345")
	if _, err := db.MintBox(9300, name, "abcdef012345", "e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0e0"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.BoxReady(name, "abcdef012345", address); err != nil {
		t.Fatal(err)
	}
	box, taken, err := db.LeaseBoxTo(boxChannel, "", "")
	if err != nil || !taken {
		t.Fatalf("the lease: %v %v", taken, err)
	}
	return box
}

// boxSession runs each command by handing the token its prefix exported to the
// function the test gives it, as the errata binary on a box would use it.
type boxSession struct {
	commands []string
	during   func(token string)
}

var exported = regexp.MustCompile(`^export ` + BridgeURLVar + `='([^']*)' ` + BridgeTokenVar + `='([0-9a-f]+)'\n`)

func (b *boxSession) Run(_ context.Context, command string, _ int) (boxes.Result, error) {
	b.commands = append(b.commands, command)
	if match := exported.FindStringSubmatch(command); match != nil && b.during != nil {
		b.during(match[2])
	}
	return boxes.Result{Stdout: "ran"}, nil
}

func (b *boxSession) Put(context.Context, string, string) error { return nil }

type boxPool struct{ session boxes.Session }

func (p boxPool) Session(context.Context, string) (boxes.Session, boxes.Revival, error) {
	return p.session, boxes.Revival{}, nil
}

func (p boxPool) Release(context.Context, int, string) error { return nil }

func shellStep(t *testing.T, home string) (*scripted, *Hands, *boxSession) {
	t.Helper()
	was := schema.OfferingBox()
	t.Cleanup(func() { schema.OfferBox(was) })
	schema.OfferBox(true)
	s := scriptedStep(t, "make the diary")
	session := &boxSession{}
	s.runner.Boxes = boxPool{session: session}
	s.runner.BoxHome = home
	hands := handsFor(t, s, schema.Agent)
	hands.InChannel(boxChannel)
	return s, hands, session
}

func runBash(t *testing.T, hands *Hands, command string) (Answer, []model.Item) {
	t.Helper()
	answer, extra, err := hands.Run(t.Context(), model.FunctionCall{ID: "c1", Name: schema.Bash,
		Arguments: []byte(`{"command":` + quote(command) + `}`)})
	if err != nil {
		t.Fatal(err)
	}
	return answer, extra
}

func pictureBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 32, 24))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestACommandReachesTheServerOnlyFromItsBoxAndOnlyWhileItRuns(t *testing.T) {
	s, hands, session := shellStep(t, "http://192.168.1.43:3839")
	leaseBox(t, s.store, "192.168.1.60")

	var token string
	session.during = func(given string) {
		token = given
		if _, err := s.runner.BoxCallFor(given, "192.168.1.60:41000"); err != nil {
			t.Errorf("the box's own call was refused: %v", err)
		}
		if _, err := s.runner.BoxCallFor(given, "192.168.1.99:41000"); !errors.Is(err, ErrNotTheBox) {
			t.Errorf("a call from another address was %v", err)
		}
		if _, err := s.runner.BoxCallFor("feedface", "192.168.1.60:41000"); !errors.Is(err, ErrNoBoxCall) {
			t.Errorf("a made-up token was %v", err)
		}
	}
	runBash(t, hands, "errata files find diary")
	if token == "" {
		t.Fatalf("the command was not given a token: %q", session.commands)
	}
	if !strings.HasPrefix(session.commands[0], "export "+BridgeURLVar+"='http://192.168.1.43:3839'") ||
		!strings.HasSuffix(session.commands[0], "\nerrata files find diary") {
		t.Errorf("the box ran %q", session.commands[0])
	}
	if _, err := s.runner.BoxCallFor(token, "192.168.1.60:41000"); !errors.Is(err, ErrNoBoxCall) {
		t.Errorf("the token still worked after the command returned: %v", err)
	}

	record, err := os.ReadFile(filepath.Join(s.store.DataDir(), s.runner.logPathOf(s.step)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(record), token) {
		t.Error("the turn log holds the token the server prefixed")
	}
}

func TestAReleasedBoxLosesItsCallsAtOnce(t *testing.T) {
	s, hands, session := shellStep(t, "http://192.168.1.43:3839")
	box := leaseBox(t, s.store, "192.168.1.60")
	session.during = func(token string) {
		if _, err := s.store.ReleasingBox(box.VMID, "test"); err != nil {
			t.Fatal(err)
		}
		if _, err := s.runner.BoxCallFor(token, "192.168.1.60:41000"); !errors.Is(err, ErrNoBoxCall) {
			t.Errorf("a released box's call was %v", err)
		}
	}
	runBash(t, hands, "errata files find")
}

func TestWithoutAServerAddressOrALeasedBoxACommandRunsAsWritten(t *testing.T) {
	_, hands, session := shellStep(t, "")
	runBash(t, hands, "ls")
	if session.commands[0] != "ls" {
		t.Errorf("a server with no box address ran %q", session.commands[0])
	}

	_, hands, session = shellStep(t, "http://192.168.1.43:3839")
	runBash(t, hands, "ls")
	if session.commands[0] != "ls" {
		t.Errorf("a channel with no leased box ran %q", session.commands[0])
	}
}

func TestPicturesACommandShowsFollowItsOutput(t *testing.T) {
	s, hands, session := shellStep(t, "http://192.168.1.43:3839")
	leaseBox(t, s.store, "192.168.1.60")
	session.during = func(token string) {
		call, err := s.runner.BoxCallFor(token, "192.168.1.60:41000")
		if err != nil {
			t.Fatal(err)
		}
		for _, note := range []string{"menu.pdf, page 1 of 2", "menu.pdf, page 2 of 2"} {
			if _, err := call.Show("", "", note, pictureBytes(t)); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := call.Show("", "", "not a picture", []byte("%PDF-1.4")); err == nil {
			t.Error("bytes that are no picture were shown")
		}
	}
	answer, extra := runBash(t, hands, "errata files read artifact-01MENU")
	if !strings.Contains(answer.Output, "ran") {
		t.Errorf("the answer is %q", answer.Output)
	}
	if len(extra) != 2 {
		t.Fatalf("%d items followed the output", len(extra))
	}
	for n, item := range extra {
		if item.ImageBase64 == "" || item.ImageMIME != "image/png" ||
			!strings.Contains(item.Text, "menu.pdf, page") {
			t.Errorf("item %d = %+v", n, item.Text)
		}
		if _, err := os.Stat(filepath.Join(s.store.DataDir(), item.Screenshot)); err != nil {
			t.Errorf("picture %d is not on the record: %v", n, err)
		}
	}
}

func TestOneCommandShowsAtMostShownMostPictures(t *testing.T) {
	s := scriptedStep(t, "read the menu")
	call := &BoxCall{kit: &instruments{runner: s.runner, task: s.task, step: s.step}}
	for n := 1; n <= ShownMost; n++ {
		if _, err := call.Show("", "", "page", pictureBytes(t)); err != nil {
			t.Fatalf("picture %d: %v", n, err)
		}
	}
	if _, err := call.Show("", "", "one more", pictureBytes(t)); !errors.Is(err, ErrShownMost) {
		t.Fatalf("picture %d was %v", ShownMost+1, err)
	}
	if len(call.items()) != ShownMost {
		t.Errorf("%d items", len(call.items()))
	}
}

func openCall(t *testing.T, s *scripted) *BoxCall {
	t.Helper()
	leaseBox(t, s.store, "192.168.1.60")
	call, _, done, err := s.runner.OpenBoxCall(s.task, s.step, boxChannel)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(done)
	return call
}

func eventsOf(t *testing.T, s *scripted, kind string) []map[string]any {
	t.Helper()
	events, err := s.store.EventsForTask(s.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := []map[string]any{}
	for _, event := range events {
		if event.Type != kind {
			continue
		}
		payload := map[string]any{}
		_ = json.Unmarshal(event.Payload, &payload)
		out = append(out, payload)
	}
	return out
}

func TestAPutFileIsOnTheRecordUnderItsNameAndItsBytesType(t *testing.T) {
	s := scriptedStep(t, "total the spending")
	call := openCall(t, s)
	csv := []byte("place,dollars\nSunrise Diner,24\n")
	artifact, err := call.Put("nyc-spending.csv", "What was spent in New York", csv, nil)
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Kind != store.KindFile || artifact.Title != "nyc-spending.csv" {
		t.Errorf("stored as %s %q", artifact.Kind, artifact.Title)
	}
	if got, _ := artifact.Meta["contentType"].(string); !strings.HasPrefix(got, "text/csv") {
		t.Errorf("the type is %q", got)
	}
	rel, _ := artifact.Meta["path"].(string)
	if held, err := os.ReadFile(filepath.Join(s.store.DataDir(), rel)); err != nil || !bytes.Equal(held, csv) {
		t.Fatalf("the file on the record: %q %v", held, err)
	}
	if put := eventsOf(t, s, EventFilePut); len(put) != 1 || put[0]["artifact"] != artifact.ID {
		t.Errorf("%s = %v", EventFilePut, put)
	}
	if again, err := call.Put("nyc-spending.csv", "What was spent in New York, again", csv, nil); err != nil || again.ID == artifact.ID {
		t.Errorf("storing the same file again: %v, %s", err, again.ID)
	}

	got, err := call.Get(artifact.ID)
	if err != nil || got.Name != "nyc-spending.csv" || !bytes.Equal(got.Data, csv) {
		t.Fatalf("Get = %q %q %v", got.Name, got.Data, err)
	}
	found, err := call.Find([]string{"spent", "YORK"}, 10)
	if err != nil || len(found) != 2 || found[0].Artifact.ID == artifact.ID {
		t.Fatalf("Find = %+v %v; want the newer copy first", found, err)
	}
	if none, _ := call.Find([]string{"spent", "paris"}, 10); len(none) != 0 {
		t.Errorf("Find matched %d files on a word none holds", len(none))
	}
}

func TestAPrintedPDFIsMadeAsAFileTheTrialCounts(t *testing.T) {
	s := scriptedStep(t, "make the diary")
	call := openCall(t, s)
	pdf := []byte("%PDF-1.4\n1 0 obj << /Type /Page >> endobj\n%%EOF\n")
	artifact, err := call.Put("diary.pdf", "", pdf, &Printed{From: "diary.html", Images: 7, Loaded: 7})
	if err != nil {
		t.Fatal(err)
	}
	if artifact.Kind != store.KindPDF || artifact.Meta["pages"] != 1 {
		t.Errorf("stored as %s with meta %v", artifact.Kind, artifact.Meta)
	}
	made := eventsOf(t, s, EventFileMade)
	if len(made) != 1 || made[0]["images"] != float64(7) || made[0]["via"] != "box" {
		t.Errorf("%s = %v", EventFileMade, made)
	}
	if _, err := call.Put("page.pdf", "", []byte("<html></html>"), &Printed{From: "page.html"}); err == nil {
		t.Error("a print of bytes that are not a PDF was stored")
	}
}

func TestAnOwnerPhotoIsFetchedUnderANameFromItsTitle(t *testing.T) {
	s := scriptedStep(t, "make the diary")
	call := openCall(t, s)
	rel := filepath.Join("channel", "imessage", "media", "c0289b64403ba134.jpg")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(s.store.DataDir(), rel)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.store.DataDir(), rel), pictureBytes(t), 0o600); err != nil {
		t.Fatal(err)
	}
	photo, err := s.store.AddArtifact(store.ArtifactInput{Kind: store.KindSource,
		Title: "Picture from the owner", Body: "Picture from the owner on imessage: image/jpeg, 90 bytes.",
		Meta: map[string]any{"path": rel, "contentType": "image/jpeg"}})
	if err != nil {
		t.Fatal(err)
	}
	got, err := call.Get(photo.ID)
	if err != nil {
		t.Fatal(err)
	}
	tail := strings.ToLower(photo.ID[len(photo.ID)-6:])
	if got.Name != "picture-from-the-owner-"+tail+".png" || got.Type != "image/png" {
		t.Errorf("fetched as %q, %s", got.Name, got.Type)
	}
}

func TestAScreenshotThatSawAVaultSecretDoesNotGoToTheBox(t *testing.T) {
	s := scriptedStep(t, "sign in")
	call := openCall(t, s)
	shot := filepath.Join("tasks", s.task.ID, "steps", s.step.ID, "shot-1.png")
	if err := os.MkdirAll(filepath.Dir(filepath.Join(s.store.DataDir(), shot)), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.store.DataDir(), shot), pictureBytes(t), 0o600); err != nil {
		t.Fatal(err)
	}
	artifact, err := s.store.AddArtifact(store.ArtifactInput{TaskID: s.task.ID, StepID: s.step.ID,
		Kind: store.KindEvidence, Title: "Screenshot 1",
		Meta: map[string]any{"path": shot, "contentType": "image/png"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.Append(EventBrowserIntent, ids(s.task.ID, s.step.ID),
		map[string]any{"tool": schema.VaultFillTool}); err != nil {
		t.Fatal(err)
	}
	if _, err := call.Get(artifact.ID); !errors.Is(err, ErrFileVaultTyped) {
		t.Errorf("the screenshot went to the box: %v", err)
	}
}

func TestSendGoesThroughTheAttachPathTellUses(t *testing.T) {
	s := scriptedStep(t, "make the diary")
	heard := &said{}
	s.reach(heard)
	call := openCall(t, s)
	pdf, err := call.Put("nyc food diary.pdf", "", []byte("%PDF-1.4\n%%EOF\n"), nil)
	if err != nil {
		t.Fatal(err)
	}

	entry, err := call.Send(t.Context(), pdf.ID, "")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Attached != AttachedFile || entry.Reason != "" || entry.Artifact == "" {
		t.Fatalf("Send = %+v", entry)
	}
	messages := heard.messages()
	if len(messages) != 1 || messages[0].Body != "nyc food diary.pdf" {
		t.Fatalf("the owner heard %+v", heard.moments)
	}
	if !strings.Contains(messages[0].Media, owner.SharePath) ||
		!strings.Contains(messages[0].Media, "/nyc%20food%20diary.pdf?"+owner.Raw+"=1") {
		t.Errorf("the carrier was handed %q", messages[0].Media)
	}
	if media := s.media(t); len(media) != 1 || media[0]["media"] != pdf.ID {
		t.Errorf("%s = %v", notify.EventMedia, media)
	}
	if told := s.toldEvents(t); len(told) != 1 || told[0]["attach"] != pdf.ID {
		t.Errorf("%s = %v", EventStepTold, told)
	}
	if sent := eventsOf(t, s, EventFileSent); len(sent) != 1 || sent[0]["told"] != entry.Artifact {
		t.Errorf("%s = %v", EventFileSent, sent)
	}
}

type typist struct{ seen []string }

func (c *typist) Say(notify.Moment) { c.seen = append(c.seen, "said") }

func (c *typist) Compose(_ context.Context, writing bool, why string) {
	if writing {
		c.seen = append(c.seen, "typing:"+why)
		return
	}
	c.seen = append(c.seen, "stopped:"+why)
}

func TestAFilesSendTypesBeforeTheMessageGoesOut(t *testing.T) {
	s := scriptedStep(t, "make the diary")
	watching := &typist{}
	s.reach(watching)
	call := openCall(t, s)
	pdf, err := call.Put("nyc food diary.pdf", "", []byte("%PDF-1.4\n%%EOF\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call.Send(t.Context(), pdf.ID, "Here it is."); err != nil {
		t.Fatal(err)
	}
	want := []string{"typing:" + notify.TypingFilesSend, "said", "stopped:" + notify.TypingNotSent}
	if strings.Join(watching.seen, " ") != strings.Join(want, " ") {
		t.Fatalf("typing ran as %v, want %v", watching.seen, want)
	}
}

func TestFreeingAWorkersBoxReleasesThatBoxAlone(t *testing.T) {
	s := scriptedStep(t, "count the lines of the page")
	pool := &onePool{}
	s.runner.Boxes = pool
	agents := leaseBox(t, s.store, "192.168.1.60")
	name := boxes.DefaultNames.Name(9301, "abcdef012346")
	if _, err := s.store.MintBox(9301, name, "abcdef012346", "e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1e1"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.store.BoxReady(name, "abcdef012346", "192.168.1.61"); err != nil {
		t.Fatal(err)
	}
	workers, taken, err := s.store.LeaseBoxTo(WorkerChannel(s.step.ID), "", "")
	if err != nil || !taken {
		t.Fatalf("the lease: %v %v", taken, err)
	}

	s.runner.FreeWorkerBox(t.Context(), s.step, "the worker ended")
	if len(pool.released) != 1 || pool.released[0] != workers.VMID {
		t.Fatalf("released %v, want the worker's box %d and not the agent's %d",
			pool.released, workers.VMID, agents.VMID)
	}
	freed := eventsOf(t, s, EventWorkerBoxFreed)
	if len(freed) != 1 || freed[0]["why"] != "the worker ended" {
		t.Errorf("%s = %v", EventWorkerBoxFreed, freed)
	}
}

func TestAWorkersBoxSendsNothingToTheOwner(t *testing.T) {
	s := scriptedStep(t, "make the diary")
	heard := &said{}
	s.reach(heard)
	call := openCall(t, s)
	call.kit.seat = schema.Worker
	pdf, err := call.Put("nyc food diary.pdf", "", []byte("%PDF-1.4\n%%EOF\n"), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := call.Send(t.Context(), pdf.ID, ""); !errors.Is(err, ErrWorkerSends) {
		t.Fatalf("Send = %v, want %v", err, ErrWorkerSends)
	}
	if messages := heard.messages(); len(messages) != 0 {
		t.Errorf("the owner heard %+v", messages)
	}
}
