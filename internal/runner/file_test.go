package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/model"
	"errata-agent/internal/notify"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const printedPage = `<!doctype html><title>The two rooms</title>` +
	`<h1>The two rooms</h1><p>Double room — $128. Twin room — $112.</p>`

func wrotePage(t *testing.T, title string) *scripted {
	t.Helper()
	return scriptedStepIn(t, store.StepInput{
		Kind: store.KindWorker, Title: title,
		Brief: "write the one-page PDF of the two rooms and their prices",
	})
}

// calls runs one call through a worker's hands, as the model's call would run.
func (s *scripted) calls(t *testing.T, tool, arguments string) string {
	t.Helper()
	set := s.runner.tools(s.task.ID, s.step.ID)
	secrets := s.runner.secretsFor(s.step.ID)
	t.Cleanup(func() { s.runner.forgetSecrets(s.step.ID) })
	caller := &Caller{
		Store: s.store, Models: s.runner.Models, LogPath: s.runner.logPathOf(s.step),
		StepID: s.step.ID, Secrets: secrets, HostedSearch: set.Hosted,
	}
	hands := s.runner.OpenHands(s.task, s.step, caller, set, secrets, "", schema.Worker)
	out, _, err := hands.Run(t.Context(), model.FunctionCall{
		Name: tool, Arguments: json.RawMessage(arguments),
	})
	if err != nil {
		t.Fatalf("the %s call failed the step: %v", tool, err)
	}
	return out.Output
}

func (s *scripted) writes(t *testing.T, path, content string) schema.WriteResult {
	t.Helper()
	var out schema.WriteResult
	answer := s.calls(t, schema.WriteTool,
		`{"path":`+strconv.Quote(path)+`,"content":`+strconv.Quote(content)+`}`)
	if err := json.Unmarshal([]byte(answer), &out); err != nil {
		t.Fatalf("the write answered %q: %v", answer, err)
	}
	return out
}

func (s *scripted) prints(t *testing.T, path string) schema.PrintResult {
	t.Helper()
	var out schema.PrintResult
	answer := s.calls(t, schema.PrintTool, `{"path":`+strconv.Quote(path)+`}`)
	if err := json.Unmarshal([]byte(answer), &out); err != nil {
		t.Fatalf("the print answered %q: %v", answer, err)
	}
	return out
}

func artifactOf(t *testing.T, s *scripted, id string) store.Artifact {
	t.Helper()
	artifact, err := s.store.GetArtifact(id)
	if err != nil {
		t.Fatalf("%s is not on the record: %v", id, err)
	}
	return artifact
}

func TestAWriteKeepsTheFileOnTheRecord(t *testing.T) {
	s := wrotePage(t, "The two rooms")
	const content = "Double room — $128.\nTwin room — $112.\n"
	out := s.writes(t, "notes/rooms.md", content)
	if out.Status != schema.StatusOK || out.Artifact == "" || out.Path != "notes/rooms.md" ||
		out.Bytes != len(content) {
		t.Fatalf("the write answered %+v", out)
	}

	file := artifactOf(t, s, out.Artifact)
	if file.Kind != store.KindFile || file.StepID == nil || *file.StepID != s.step.ID ||
		file.TaskID == nil || *file.TaskID != s.task.ID {
		t.Errorf("the file is %+v", file)
	}
	if file.Body != content {
		t.Errorf("the file's body is %q", file.Body)
	}
	if got, _ := file.Meta[MetaWritten].(string); got != "notes/rooms.md" {
		t.Errorf("the file was written at %q", got)
	}
	if got, _ := file.Meta[MetaFileName].(string); got != "rooms.md" {
		t.Errorf("the file is named %q", got)
	}
	rel, _ := file.Meta["path"].(string)
	held, err := os.ReadFile(filepath.Join(s.dir, rel))
	if err != nil || string(held) != content {
		t.Fatalf("the file on disk holds %q (%v)", held, err)
	}

	put := eventsOfType(t, s.store, EventFilePut)
	if len(put) != 1 || put[0].ArtifactID == nil || *put[0].ArtifactID != file.ID ||
		!strings.Contains(string(put[0].Payload), `"via":"write"`) {
		t.Errorf("file.put = %+v", put)
	}
	if sessions := s.fake.Sessions(); len(sessions) != 0 {
		t.Errorf("%d browsers were opened for a write", len(sessions))
	}
}

func TestAWriteWithNoPathIsRefused(t *testing.T) {
	s := wrotePage(t, "The two rooms")
	out := s.writes(t, " ", "Double $128.")
	if out.Status != schema.StatusRefused || out.Reason != schema.ReasonBadArguments ||
		out.Rule == "" {
		t.Fatalf("the write answered %+v", out)
	}
	artifacts, err := s.store.ListArtifacts(s.task.ID)
	if err != nil || len(artifacts) != 0 {
		t.Fatalf("a refused write left %+v (%v)", artifacts, err)
	}
}

func TestPrintMakesAPDFOfAWrittenHTMLFile(t *testing.T) {
	s := wrotePage(t, "The two rooms")
	page := s.writes(t, "rooms.html", printedPage)
	out := s.prints(t, "rooms.html")
	if out.Status != schema.StatusOK || out.Artifact == "" || out.Pages != 1 ||
		out.Bytes != len(browser.OnePagePDF) {
		t.Fatalf("the print answered %+v", out)
	}

	session := s.fake.Last()
	if session == nil {
		t.Fatal("no browser was opened to print with")
	}
	if printed := session.Printed(); len(printed) != 1 || printed[0] != printedPage {
		t.Fatalf("the browser was asked to print %+v", printed)
	}

	file := artifactOf(t, s, out.Artifact)
	if file.Kind != store.KindPDF {
		t.Errorf("the print is a %s", file.Kind)
	}
	rel, _ := file.Meta["path"].(string)
	held, err := os.ReadFile(filepath.Join(s.dir, rel))
	if err != nil {
		t.Fatal(err)
	}
	if string(held) != string(browser.OnePagePDF) {
		t.Errorf("the file on disk is %d bytes and the print was %d",
			len(held), len(browser.OnePagePDF))
	}
	digest := sha256.Sum256(browser.OnePagePDF)
	if got, _ := file.Meta["sha256"].(string); got != hex.EncodeToString(digest[:]) {
		t.Errorf("sha256 = %q", got)
	}
	if got, _ := file.Meta["contentType"].(string); got != "application/pdf" {
		t.Errorf("contentType = %q", got)
	}
	if got, _ := file.Meta["printedFrom"].(string); got != page.Artifact {
		t.Errorf("the PDF says it was printed from %q, and the page is %s", got, page.Artifact)
	}
	if got, _ := file.Meta[MetaFileName].(string); got != "rooms.pdf" {
		t.Errorf("the PDF is named %q", got)
	}

	made := eventsOfType(t, s.store, EventFileMade)
	if len(made) != 1 {
		t.Fatalf("file.made × %d", len(made))
	}
	var said struct {
		Artifact string `json:"artifact"`
		From     string `json:"from"`
		Pages    int    `json:"pages"`
		Bytes    int    `json:"bytes"`
		MS       *int64 `json:"ms"`
	}
	if err := json.Unmarshal(made[0].Payload, &said); err != nil {
		t.Fatal(err)
	}
	if said.Artifact != file.ID || said.From != page.Artifact || said.Pages != 1 ||
		said.Bytes != len(browser.OnePagePDF) || said.MS == nil {
		t.Errorf("file.made = %+v", said)
	}

	step, err := s.store.GetStep(s.step.ID)
	if err != nil {
		t.Fatal(err)
	}
	if step.Usage.ModelCalls != 0 || step.Usage.InputTokens+step.Usage.OutputTokens != 0 {
		t.Errorf("the print spent %d calls and %d tokens", step.Usage.ModelCalls,
			step.Usage.InputTokens+step.Usage.OutputTokens)
	}
}

func TestPrintReadsTheNewestFileAtThePath(t *testing.T) {
	s := wrotePage(t, "The two rooms")
	s.writes(t, "rooms.html", "<h1>Draft</h1>")
	s.writes(t, "rooms.html", printedPage)
	if out := s.prints(t, "/rooms.html"); out.Status != schema.StatusOK {
		t.Fatalf("the print answered %+v", out)
	}
	if printed := s.fake.Last().Printed(); len(printed) != 1 || printed[0] != printedPage {
		t.Fatalf("the browser was asked to print %+v", printed)
	}
}

func TestPrintRefusesAPathThisTaskDidNotWrite(t *testing.T) {
	s := wrotePage(t, "The two rooms")
	other, err := s.store.CreateTask("another task", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.runner.keepOnRecord(other, store.Step{ID: s.step.ID}, newFile{
		Name: "rooms.html", Body: printedPage, Data: []byte(printedPage), Via: "write",
		Meta: map[string]any{MetaWritten: "rooms.html"},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.runner.keepOnRecord(s.task, s.step, newFile{
		Name: "boxed.html", Data: []byte(printedPage), Via: "box",
	}); err != nil {
		t.Fatal(err)
	}

	for _, path := range []string{"rooms.html", "boxed.html", "never.html"} {
		out := s.prints(t, path)
		if out.Status != schema.StatusRefused || out.Reason != PrintNotWritten {
			t.Errorf("printing %s answered %+v", path, out)
		}
	}
	if out := s.prints(t, "  "); out.Status != schema.StatusRefused ||
		out.Reason != schema.ReasonNothingGiven {
		t.Errorf("printing no path answered %+v", out)
	}
	if sessions := s.fake.Sessions(); len(sessions) != 0 {
		t.Errorf("%d browsers were opened for prints that were refused", len(sessions))
	}
}

func TestPrintRefusesAFileThatIsNotHTML(t *testing.T) {
	s := wrotePage(t, "The two rooms")
	s.writes(t, "rooms.csv", "room,price\ndouble,128\ntwin,112\n")
	out := s.prints(t, "rooms.csv")
	if out.Status != schema.StatusRefused || out.Reason != PrintNotHTML {
		t.Fatalf("the print answered %+v", out)
	}
}

func TestAPrintThatFailedSaysWhy(t *testing.T) {
	s := wrotePage(t, "The two rooms")
	s.fake.PrintErr = errors.New("the tab would not lay the page out")
	s.writes(t, "rooms.html", printedPage)

	out := s.prints(t, "rooms.html")
	if out.Status != schema.StatusError || out.Reason != PrintFailed ||
		!strings.Contains(out.Detail, "would not lay the page out") {
		t.Fatalf("the print answered %+v", out)
	}
	artifacts, err := s.store.ListArtifacts(s.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range artifacts {
		if a.Kind == store.KindPDF {
			t.Fatalf("a PDF was recorded off a print that failed: %+v", a)
		}
	}
	failed := eventsOfType(t, s.store, EventFileFailed)
	if len(failed) != 1 || !strings.Contains(string(failed[0].Payload), "would not lay the page out") {
		t.Errorf("file.failed = %+v", failed)
	}
}

func TestNeitherTheWrittenFileNorThePDFIsADocument(t *testing.T) {
	s := wrotePage(t, "The two rooms")
	page := s.writes(t, "rooms.html", printedPage)
	file := s.prints(t, "rooms.html")
	for _, id := range []string{page.Artifact, file.Artifact} {
		if a := artifactOf(t, s, id); store.IsDocument(a) {
			t.Errorf("the %s is read as a document", a.Kind)
		}
	}
}

func TestPagesAreCountedOffTheFileItself(t *testing.T) {
	if got := browser.PDFPages(browser.OnePagePDF); got != 1 {
		t.Errorf("a one-page PDF counted %d", got)
	}
	two := strings.Replace(string(browser.OnePagePDF),
		"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]>>endobj",
		"3 0 obj<</Type/Page/Parent 2 0 R>>endobj\n"+
			"4 0 obj<</Type/Page/Parent 2 0 R>>endobj", 1)
	if got := browser.PDFPages([]byte(two)); got != 2 {
		t.Errorf("a two-page PDF counted %d", got)
	}
	if got := browser.PDFPages([]byte("not a pdf at all")); got != 0 {
		t.Errorf("something that is not a PDF counted %d pages", got)
	}
}

func TestABrowserStepPrintsOnTheBrowserItIsAlreadyIn(t *testing.T) {
	s := scriptedStep(t, "read the page and write me the one-page PDF")
	session, err := s.fake.Open(t.Context(), browser.AgentProfile)
	if err != nil {
		t.Fatal(err)
	}
	page := s.writes(t, "rooms.html", printedPage)
	if _, err := s.runner.printPage(t.Context(), s.task, s.step,
		artifactOf(t, s, page.Artifact), printedPage, session); err != nil {
		t.Fatal(err)
	}
	if opened := s.fake.Sessions(); len(opened) != 1 {
		t.Errorf("%d browsers, want the one the step was already in", len(opened))
	}
	own, _ := session.(*browser.FakeSession)
	if printed := own.Printed(); len(printed) != 1 || printed[0] != printedPage {
		t.Errorf("the step's own browser printed %+v", printed)
	}
	if len(eventsOfType(t, s.store, EventFileMade)) != 1 {
		t.Error("nothing was made on the step's own browser")
	}
}

func TestATellCanAttachAWrittenFileAndAPrintedPDF(t *testing.T) {
	s := wrotePage(t, "The two rooms")
	heard := &said{}
	s.reach(heard)
	notes := s.writes(t, "rooms.md", "Double $128. Twin $112.")
	s.writes(t, "rooms.html", printedPage)
	pdf := s.prints(t, "rooms.html")

	out := s.tells(t, `{"messages":[`+
		`{"text":"The notes.","attach":"`+notes.Artifact+`"},`+
		`{"text":"The PDF.","attach":"`+pdf.Artifact+`"}]}`)
	var told schema.TellResult
	if err := json.Unmarshal([]byte(out), &told); err != nil {
		t.Fatal(err)
	}
	if told.Status != schema.StatusOK || len(told.Sent) != 2 {
		t.Fatalf("the tell answered %q", out)
	}
	for n, sent := range told.Sent {
		if sent.Attached != AttachedFile || sent.Dropped != "" {
			t.Errorf("message %d went %+v", n+1, sent)
		}
	}
	messages := heard.messages()
	if len(messages) != 2 {
		t.Fatalf("the owner heard %+v", heard.moments)
	}
	for n, name := range []string{"rooms.md", "rooms.pdf"} {
		if !strings.Contains(messages[n].Media, name) {
			t.Errorf("message %d carried %q, want the file %s", n+1, messages[n].Media, name)
		}
	}
	sent := s.media(t)
	if len(sent) != 2 || sent[0]["media"] != notes.Artifact || sent[1]["media"] != pdf.Artifact {
		t.Errorf("%s events = %+v", notify.EventMedia, sent)
	}
}

func (s *scripted) media(t *testing.T) []map[string]any {
	t.Helper()
	events, err := s.store.EventsForTask(s.task.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := []map[string]any{}
	for _, event := range events {
		if event.Type != notify.EventMedia {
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
