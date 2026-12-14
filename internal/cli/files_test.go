package cli

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"mime"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// fakeServer answers the /box/ routes the way the server does, and keeps what
// it was sent.
type fakeServer struct {
	mu       sync.Mutex
	files    map[string][]byte
	names    map[string]string
	puts     []putCall
	pictures []string
	from     []string
	sums     []string
	sends    []string
	sendWith string
}

type putCall struct {
	query map[string]string
	body  []byte
}

func newFake(t *testing.T) *fakeServer {
	t.Helper()
	fake := &fakeServer{files: map[string][]byte{}, names: map[string]string{}}
	serving(t, fake.serve)
	return fake
}

func (f *fakeServer) keep(id, name string, data []byte) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.files[id], f.names[id] = data, name
}

func (f *fakeServer) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Authorization") != "Bearer box-token" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	path := r.URL.Path
	switch {
	case r.Method == http.MethodPost && path == "/box/files":
		body, _ := io.ReadAll(r.Body)
		query := map[string]string{}
		for key := range r.URL.Query() {
			query[key] = r.URL.Query().Get(key)
		}
		f.puts = append(f.puts, putCall{query: query, body: body})
		kind := "text/plain; charset=utf-8"
		pages := 0
		if bytes.HasPrefix(body, []byte("%PDF-")) {
			kind, pages = "application/pdf", 1
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"id": "artifact-01PUT", "name": query["name"],
			"type": kind, "bytes": len(body), "pages": pages})
	case r.Method == http.MethodGet && path == "/box/files":
		_ = json.NewEncoder(w).Encode(map[string]any{"files": []map[string]any{
			{"id": "artifact-02NEW", "name": "diary.pdf", "createdAt": "2026-09-25T16:00:00Z",
				"description": "the NYC food diary"},
			{"id": "artifact-01OLD", "name": "menu.pdf", "createdAt": "2026-09-20T12:00:00Z"},
		}})
	case r.Method == http.MethodPost && path == "/box/pictures":
		body, _ := io.ReadAll(r.Body)
		if _, _, err := image.DecodeConfig(bytes.NewReader(body)); err != nil {
			http.Error(w, `{"error":"not a picture"}`, http.StatusBadRequest)
			return
		}
		f.pictures = append(f.pictures, r.URL.Query().Get("note"))
		f.from = append(f.from, r.URL.Query().Get("id"))
		f.sums = append(f.sums, r.URL.Query().Get("sha256"))
		_ = json.NewEncoder(w).Encode(map[string]any{"shown": len(f.pictures), "most": 8})
	case r.Method == http.MethodPost && strings.HasSuffix(path, "/send"):
		body, _ := io.ReadAll(r.Body)
		f.sends = append(f.sends, string(body))
		_, _ = w.Write([]byte(f.sendWith))
	case r.Method == http.MethodGet && strings.HasPrefix(path, "/box/files/"):
		id := strings.TrimPrefix(path, "/box/files/")
		data, found := f.files[id]
		if !found {
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":"no artifact has the id ` + id + `"}`))
			return
		}
		w.Header().Set("Content-Disposition",
			mime.FormatMediaType("attachment", map[string]string{"filename": f.names[id]}))
		w.Header().Set("X-Errata-Id", id)
		_, _ = w.Write(data)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func inWork(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	was := workDir
	workDir = dir
	t.Cleanup(func() { workDir = was })
	return dir
}

func TestGetWritesTheFileUnderItsNameAndPrintsThePath(t *testing.T) {
	fake := newFake(t)
	work := inWork(t)
	fake.keep("artifact-01MENU", "menu.pdf", []byte("%PDF-menu"))

	code, out, errOut := invoke(t, "files", "get", "artifact-01MENU")
	want := filepath.Join(work, "menu.pdf")
	if code != exitOK || strings.TrimSpace(out) != want {
		t.Fatalf("exited %d, printed %q, stderr %q", code, out, errOut)
	}
	if got, _ := os.ReadFile(want); string(got) != "%PDF-menu" {
		t.Errorf("the file holds %q", got)
	}

	if code, _, errOut := invoke(t, "files", "get", "artifact-01MENU"); code != exitOK {
		t.Errorf("fetching the same bytes again exited %d: %s", code, errOut)
	}

	fake.keep("artifact-02MENU", "menu.pdf", []byte("%PDF-another menu"))
	code, _, errOut = invoke(t, "files", "get", "artifact-02MENU")
	if strings.Contains(errOut, "Name another path") || strings.Contains(errOut, "--to") {
		t.Errorf("the refusal tells the model what to do: %s", errOut)
	}
	if code != exitRefused || !strings.Contains(errOut, "already holds a different file") {
		t.Fatalf("a clash exited %d: %s", code, errOut)
	}
	if got, _ := os.ReadFile(want); string(got) != "%PDF-menu" {
		t.Errorf("a clash replaced the file with %q", got)
	}

	other := filepath.Join(work, "second", "menu-2.pdf")
	code, out, _ = invoke(t, "files", "get", "artifact-02MENU", "--to", other)
	if code != exitOK || strings.TrimSpace(out) != other {
		t.Fatalf("--to exited %d and printed %q", code, out)
	}
}

func TestGetOfAnIdNobodyHasIsTheServersRefusal(t *testing.T) {
	newFake(t)
	inWork(t)
	code, _, errOut := invoke(t, "files", "get", "artifact-NONE")
	if code != exitRefused || !strings.Contains(errOut, "no artifact has the id artifact-NONE") {
		t.Fatalf("exited %d: %s", code, errOut)
	}
}

func TestPutSendsTheBytesTheNameAndTheDescription(t *testing.T) {
	fake := newFake(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "spend.csv")
	if err := os.WriteFile(path, []byte("place,dollars\nSunrise Diner,24\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := invoke(t, "files", "put", path, "--name", "nyc-spending.csv",
		"--description", "What was spent in New York, by place")
	if code != exitOK {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	if len(fake.puts) != 1 {
		t.Fatalf("%d puts", len(fake.puts))
	}
	put := fake.puts[0]
	if string(put.body) != "place,dollars\nSunrise Diner,24\n" || put.query["name"] != "nyc-spending.csv" ||
		put.query["description"] != "What was spent in New York, by place" || put.query["print"] != "" {
		t.Errorf("the server got %+v", put)
	}
	for _, want := range []string{"artifact-01PUT", "nyc-spending.csv"} {
		if !strings.Contains(out, want) {
			t.Errorf("put does not print %q:\n%s", want, out)
		}
	}
}

func TestPutWithoutANameKeepsTheBoxName(t *testing.T) {
	fake := newFake(t)
	path := filepath.Join(t.TempDir(), "rooms.txt")
	if err := os.WriteFile(path, []byte("two rooms"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := invoke(t, "files", "put", path); code != exitOK {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	if fake.puts[0].query["name"] != "rooms.txt" {
		t.Errorf("stored as %q", fake.puts[0].query["name"])
	}
}

func TestPutOfNoFileIsACommandLineMistake(t *testing.T) {
	newFake(t)
	code, _, errOut := invoke(t, "files", "put", "/nowhere/at/all.csv")
	if code != exitUsage || !strings.Contains(errOut, "no file at") {
		t.Fatalf("exited %d: %s", code, errOut)
	}
}

func TestAVerbWithAnArgumentRefusesAMissingOrExtraOne(t *testing.T) {
	newFake(t)
	for _, args := range [][]string{{"files", "get"}, {"files", "get", "a", "b"}} {
		code, _, errOut := invoke(t, args...)
		if code != exitUsage || !strings.Contains(errOut, "takes 1 argument") {
			t.Errorf("%v exited %d: %s", args, code, errOut)
		}
	}
}

func TestFindListsWhatTheServerFoundInItsOrder(t *testing.T) {
	newFake(t)
	code, out, errOut := invoke(t, "files", "find", "food", "diary")
	if code != exitOK {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "artifact-02NEW") ||
		!strings.Contains(lines[0], "the NYC food diary") || !strings.HasPrefix(lines[1], "artifact-01OLD") {
		t.Fatalf("find printed:\n%s", out)
	}
}

const sentOK = `{"n":1,"artifact":"artifact-03MSG","attach":"artifact-01MENU","attached":"file",
"chars":8,"channels":[{"channel":"imessage","status":"sent"},{"channel":"whatsapp","status":"off"}]}`

func TestSendReportsEachChannelAndExitsZeroWhenTheFileWent(t *testing.T) {
	fake := newFake(t)
	fake.sendWith = sentOK
	code, out, errOut := invoke(t, "files", "send", "artifact-01MENU", "--text", "Here is the menu.")
	if code != exitOK {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	if len(fake.sends) != 1 || !strings.Contains(fake.sends[0], "Here is the menu.") {
		t.Errorf("the server got %v", fake.sends)
	}
	for _, want := range []string{"artifact-03MSG", "attached", "file", "channel imessage", "sent",
		"channel whatsapp", "off"} {
		if !strings.Contains(out, want) {
			t.Errorf("send does not print %q:\n%s", want, out)
		}
	}
}

func TestSendExitsOneWhenTheWordsWentWithoutTheFile(t *testing.T) {
	fake := newFake(t)
	fake.sendWith = `{"n":1,"artifact":"artifact-03MSG","attach":"artifact-01MENU",
"dropped":"artifact-01MENU","reason":"no_address","channels":[{"channel":"imessage","status":"sent"}]}`
	code, out, errOut := invoke(t, "files", "send", "artifact-01MENU")
	if code != exitRefused || !strings.Contains(out, "no_address") ||
		!strings.Contains(errOut, "did not go to the owner") {
		t.Fatalf("exited %d, out %q, stderr %q", code, out, errOut)
	}
}

func pngBytes(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 30, 20))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestReadOfAPictureShowsItThroughTheServer(t *testing.T) {
	fake := newFake(t)
	fake.keep("artifact-01EGGS", "eggs.png", pngBytes(t))
	code, out, errOut := invoke(t, "files", "read", "artifact-01EGGS")
	if code != exitOK {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	for _, want := range []string{"status", "picture", "30 x 20", "as a picture after this output"} {
		if !strings.Contains(out, want) {
			t.Errorf("read does not print %q:\n%s", want, out)
		}
	}
	if len(fake.pictures) != 1 || !strings.Contains(fake.pictures[0], "eggs.png") ||
		!strings.Contains(fake.pictures[0], "artifact-01EGGS") {
		t.Errorf("the server was shown %v", fake.pictures)
	}
	if len(fake.from) != 1 || fake.from[0] != "artifact-01EGGS" {
		t.Errorf("the server was told the picture came from %v", fake.from)
	}
}

func TestReadOfAFileOnTheBoxNeedsNoId(t *testing.T) {
	fake := newFake(t)
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("Eggs were buttery and soft."), 0o600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := invoke(t, "files", "read", path)
	if code != exitOK || !strings.Contains(out, "status  text") ||
		!strings.Contains(out, "Eggs were buttery and soft.") {
		t.Fatalf("exited %d:\n%s", code, out)
	}
	if len(fake.pictures) != 0 {
		t.Errorf("a text file showed pictures: %v", fake.pictures)
	}
}

func TestReadOfALocalPictureSendsTheHashOfItsBytes(t *testing.T) {
	fake := newFake(t)
	picture := pngBytes(t)
	path := filepath.Join(t.TempDir(), "seats.png")
	if err := os.WriteFile(path, picture, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := invoke(t, "files", "read", path); code != exitOK {
		t.Fatalf("exited %d:\n%s%s", code, out, errOut)
	}
	digest := sha256.Sum256(picture)
	if len(fake.sums) != 1 || fake.sums[0] != hex.EncodeToString(digest[:]) || fake.from[0] != "" {
		t.Errorf("the server was told id %v and sha256 %v", fake.from, fake.sums)
	}
}

func TestReadSaysCorruptAndUnknownApart(t *testing.T) {
	fake := newFake(t)
	whole := pngBytes(t)
	fake.keep("artifact-01CUT", "cut.png", whole[:len(whole)/2])
	fake.keep("artifact-01ZIP", "photos.zip", []byte("PK\x03\x04\x14\x00\x00\x00\x08\x00an archive"))

	_, out, _ := invoke(t, "files", "read", "artifact-01CUT")
	if !strings.Contains(out, "status  corrupt") || !strings.Contains(out, "detail") {
		t.Errorf("a cut PNG reads as:\n%s", out)
	}
	_, out, _ = invoke(t, "files", "read", "artifact-01ZIP")
	if !strings.Contains(out, "status  unknown") || !strings.Contains(out, "application/zip") {
		t.Errorf("a zip reads as:\n%s", out)
	}
	if len(fake.pictures) != 0 {
		t.Errorf("a file that is no picture was shown: %v", fake.pictures)
	}
}

func TestReadJSONCarriesTheStatusAndTheShownCount(t *testing.T) {
	fake := newFake(t)
	fake.keep("artifact-01EGGS", "eggs.png", pngBytes(t))
	_, out, _ := invoke(t, "files", "read", "artifact-01EGGS", "--json")
	var got map[string]any
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("%v in %q", err, out)
	}
	if got["status"] != "picture" || got["shown"] != float64(1) || got["id"] != "artifact-01EGGS" {
		t.Errorf("--json gave %v", got)
	}
}
