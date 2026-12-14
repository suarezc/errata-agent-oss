package embed

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type wire struct {
	mu     sync.Mutex
	inputs []string
	auth   string
	vocab  []string
	ids    map[string]int
}

func (w *wire) token(word string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ids == nil {
		w.ids = map[string]int{}
	}
	id, ok := w.ids[word]
	if !ok {
		id = len(w.vocab)
		w.ids[word] = id
		w.vocab = append(w.vocab, word)
	}
	return id
}

func (w *wire) serve(dims int) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		var in map[string]any
		_ = json.NewDecoder(r.Body).Decode(&in)
		switch r.URL.Path {
		case "/tokenize":
			words := strings.Fields(in["content"].(string))
			tokens := make([]int, len(words))
			for i, word := range words {
				tokens[i] = w.token(word)
			}
			_ = json.NewEncoder(rw).Encode(map[string]any{"tokens": tokens})
		case "/detokenize":
			words := []string{}
			w.mu.Lock()
			for _, id := range in["tokens"].([]any) {
				words = append(words, w.vocab[int(id.(float64))])
			}
			w.mu.Unlock()
			_ = json.NewEncoder(rw).Encode(map[string]any{"content": strings.Join(words, " ")})
		case "/v1/embeddings":
			w.mu.Lock()
			w.auth = r.Header.Get("Authorization")
			data := []map[string]any{}
			for i, raw := range in["input"].([]any) {
				text := raw.(string)
				w.inputs = append(w.inputs, text)
				vec := make([]float32, dims)
				vec[len(text)%dims] = 3
				data = append(data, map[string]any{"index": i, "embedding": vec})
			}
			w.mu.Unlock()
			_ = json.NewEncoder(rw).Encode(map[string]any{"data": data})
		default:
			http.NotFound(rw, r)
		}
	}))
}

func TestEachModelWrapsTheQueryAndTheDocumentItsOwnWay(t *testing.T) {
	for _, want := range []struct {
		id, query, document string
	}{
		{Gemma, "task: search result | query: sushi place",
			"title: Uchiko — the sushi counter | text: Omakase on Fridays."},
		{MiniLM, "sushi place", "Uchiko — the sushi counter\nOmakase on Fridays."},
	} {
		w := &wire{}
		server := w.serve(Specs[want.id].Dims)
		client := &Client{Spec: Specs[want.id], Base: func() string { return server.URL }}
		if _, err := client.Embed(context.Background(), []string{"sushi place"}, Query); err != nil {
			t.Fatal(err)
		}
		if _, err := client.Embed(context.Background(),
			[]string{DocumentText("Uchiko — the sushi counter", "Omakase on Fridays.")},
			Document); err != nil {
			t.Fatal(err)
		}
		server.Close()
		if len(w.inputs) != 2 || w.inputs[0] != want.query || w.inputs[1] != want.document {
			t.Errorf("%s sent %q", want.id, w.inputs)
		}
	}
	w := &wire{}
	server := w.serve(768)
	defer server.Close()
	client := &Client{Spec: Specs[Gemma], Base: func() string { return server.URL }}
	if _, err := client.Embed(context.Background(), []string{DocumentText("", "hello")},
		Document); err != nil {
		t.Fatal(err)
	}
	if w.inputs[0] != "title: none | text: hello" {
		t.Errorf("an untitled passage went out as %q", w.inputs[0])
	}
}

func TestALongPassageIsSplitByTokensAndAveraged(t *testing.T) {
	w := &wire{}
	server := w.serve(8)
	defer server.Close()
	spec := Spec{ID: "tiny", Dims: 8, Tokens: 64, Pooling: "mean",
		query: func(q string) string { return q },
		document: func(title, body string) string {
			return title + " | " + body
		}}
	client := &Client{Spec: spec, Base: func() string { return server.URL }, Tokenize: true}
	body := strings.TrimSpace(strings.Repeat("word ", 150))
	vecs, err := client.Embed(context.Background(), []string{DocumentText("Title", body)}, Document)
	if err != nil {
		t.Fatal(err)
	}
	if len(vecs) != 1 {
		t.Fatalf("one passage answered %d vectors", len(vecs))
	}
	if len(w.inputs) < 3 {
		t.Fatalf("a 150-word passage in a 64-token model went out as %d inputs", len(w.inputs))
	}
	for _, input := range w.inputs {
		if n := len(strings.Fields(input)); n > spec.Tokens-headroom {
			t.Errorf("an input of %d tokens went out: %q", n, input)
		}
		if !strings.HasPrefix(input, "Title | ") {
			t.Errorf("a piece lost its title: %q", input)
		}
	}
	var norm float32
	for _, x := range vecs[0] {
		norm += x * x
	}
	if norm < 0.99 || norm > 1.01 {
		t.Errorf("the averaged vector has norm² %f", norm)
	}
}

func TestTheClientRefusesTheWrongWidthAndSendsTheKey(t *testing.T) {
	w := &wire{}
	server := w.serve(10)
	defer server.Close()
	client := &Client{Spec: Specs[MiniLM], Base: func() string { return server.URL }, Key: "k1"}
	if _, err := client.Embed(context.Background(), []string{"x"}, Query); err == nil {
		t.Error("a 10-wide answer from a 384-wide model was taken")
	}
	if w.auth != "Bearer k1" {
		t.Errorf("the key went out as %q", w.auth)
	}
}

func TestTheModelTagCarriesTheFileVersion(t *testing.T) {
	path := t.TempDir() + "/m.gguf"
	if err := writeFile(path, "weights"); err != nil {
		t.Fatal(err)
	}
	client := &Client{Spec: Specs[Gemma], Version: FileVersion(path)}
	tag := client.Model()
	if !strings.HasPrefix(tag, Gemma+"@") || len(tag) != len(Gemma)+13 {
		t.Errorf("the tag is %q", tag)
	}
	other := t.TempDir() + "/m.gguf"
	if err := writeFile(other, "other weights"); err != nil {
		t.Fatal(err)
	}
	if (&Client{Spec: Specs[Gemma], Version: FileVersion(other)}).Model() == tag {
		t.Error("two different files carry one tag")
	}
}

func TestAConfigFaultTurnsTheIndexOffAndNeverStopsServe(t *testing.T) {
	for _, name := range []string{EnvModel, EnvFile, EnvServer, EnvURL, EnvThreads,
		EnvParallel, EnvPort, EnvTimeout} {
		t.Setenv(name, "")
	}
	dir := t.TempDir()
	model := dir + "/m.gguf"
	if err := writeFile(model, "weights"); err != nil {
		t.Fatal(err)
	}
	binary := dir + "/llama-server"
	if err := writeFile(binary, "binary"); err != nil {
		t.Fatal(err)
	}
	if setup := FromEnv(t.TempDir()); setup.Embedder != nil || !strings.Contains(setup.Line, "no model file") {
		t.Errorf("an empty data directory built %+v", setup)
	}
	for _, fault := range []struct{ name, value, says string }{
		{EnvModel, "no-such-model", "not a model"},
		{EnvThreads, "two", "not a count"},
		{EnvParallel, "-1", "not a count"},
		{EnvPort, "http", "not a count"},
		{EnvTimeout, "soon", "not a duration"},
	} {
		t.Run(fault.name, func(t *testing.T) {
			t.Setenv(EnvFile, model)
			t.Setenv(EnvServer, binary)
			t.Setenv(fault.name, fault.value)
			setup := FromEnv(dir)
			if setup.Embedder != nil || setup.Sidecar != nil {
				t.Errorf("%s=%s built an index", fault.name, fault.value)
			}
			if !strings.Contains(setup.Line, "off") || !strings.Contains(setup.Line, fault.says) {
				t.Errorf("the banner reads %q", setup.Line)
			}
		})
	}
	t.Setenv(EnvFile, model)
	t.Setenv(EnvServer, binary)
	setup := FromEnv(dir)
	defer setup.Stop()
	if setup.Sidecar == nil || setup.Sidecar.Log == nil {
		t.Fatalf("a whole configuration built %+v", setup)
	}
	if _, err := os.Stat(dir + "/" + LogFile); err != nil {
		t.Errorf("the sidecar log is not under the data directory: %v", err)
	}
}

func TestALongTitleIsCutNotRefused(t *testing.T) {
	w := &wire{}
	server := w.serve(8)
	defer server.Close()
	spec := Spec{ID: "tiny", Dims: 8, Tokens: 64, Pooling: "mean",
		query:    func(q string) string { return q },
		document: func(title, body string) string { return title + " | " + body }}
	client := &Client{Spec: spec, Base: func() string { return server.URL }, Tokenize: true}
	title := strings.TrimSpace(strings.Repeat("alias ", 300))
	if _, err := client.Embed(context.Background(),
		[]string{DocumentText(title, "The body still deserves a vector.")}, Document); err != nil {
		t.Fatalf("a long title refused the passage: %v", err)
	}
	for _, input := range w.inputs {
		if n := len(strings.Fields(input)); n > spec.Tokens-headroom {
			t.Errorf("an input of %d tokens went out", n)
		}
		if !strings.Contains(input, "vector") {
			t.Errorf("the body was lost: %q", input)
		}
	}
}

func TestAFailureSaysWhatFailedNotWhere(t *testing.T) {
	port, err := FreePort()
	if err != nil {
		t.Fatal(err)
	}
	address := "127.0.0.1:" + strconv.Itoa(port)
	client := &Client{Spec: Specs[MiniLM], Base: func() string { return "http://" + address }}
	_, err = client.Embed(context.Background(), []string{"x"}, Query)
	if err == nil || strings.Contains(err.Error(), address) || strings.Contains(err.Error(), "http") {
		t.Errorf("the failure reads %v", err)
	}
	if IsRefused(err) {
		t.Error("an endpoint that is down counts as a refusal of the text")
	}
	w := &wire{}
	server := w.serve(3)
	defer server.Close()
	client = &Client{Spec: Specs[MiniLM], Base: func() string { return server.URL + "/nowhere" }}
	if _, err := client.Embed(context.Background(), []string{"x"}, Query); !IsRefused(err) ||
		strings.Contains(err.Error(), server.URL) {
		t.Errorf("a 404 reads %v", err)
	}
}

func TestTheDefaultModelIsGemma(t *testing.T) {
	if DefaultModel != Gemma || Specs[Gemma].Dims != 768 {
		t.Errorf("the default is %s at %d dimensions", DefaultModel, Specs[DefaultModel].Dims)
	}
}

func writeFile(path, text string) error { return os.WriteFile(path, []byte(text), 0o600) }
