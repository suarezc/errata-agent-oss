package mcp

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

func TestAStreamAnswersItsLastResponseAndDropsItsNotifications(t *testing.T) {
	stream := "event: message\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{}}\n\n" +
		"data: {\"jsonrpc\":\"2.0\",\"id\":3,\n" + "data: \"result\":{\"ok\":true}}\r\n\r\n"
	if got := string(finalEvent([]byte(stream))); got != "{\"jsonrpc\":\"2.0\",\"id\":3,\n\"result\":{\"ok\":true}}" {
		t.Errorf("the stream answered %q", got)
	}
	if got := finalEvent([]byte("data: {\"jsonrpc\":\"2.0\",\"method\":\"ping\"}\n\n")); got != nil {
		t.Errorf("a stream of notifications answered %q", got)
	}
}

func TestAHeaderValueGoesInBase64UnlessItIsPlainASCII(t *testing.T) {
	for value, want := range map[string]string{
		"search_pages": "search_pages",
		"café":         "=?base64?Y2Fmw6k=?=",
		" padded":      "=?base64?IHBhZGRlZA==?=",
		"=?base64?x?=": "=?base64?PT9iYXNlNjQ/eD89?=",
	} {
		if got := headerValue(value); got != want {
			t.Errorf("headerValue(%q) = %q, want %q", value, got, want)
		}
	}
}

func TestAChallengeReadsQuotedAndBareParameters(t *testing.T) {
	got := ParseChallenge(`Bearer error="insufficient_scope", scope="person_rows person_login", ` +
		`resource_metadata="https://acme.example/.well-known/oauth-protected-resource/mcp", error_description=bad\"`)
	if got.Error != "insufficient_scope" || strings.Join(got.Scopes, ",") != "person_rows,person_login" ||
		got.ResourceMetadata != "https://acme.example/.well-known/oauth-protected-resource/mcp" {
		t.Errorf("the challenge read %+v", got)
	}
	if got := ParseChallenge(`Basic realm="x"`); got.Error != "" || got.ResourceMetadata != "" {
		t.Errorf("a Basic challenge read %+v", got)
	}
}

func TestAServerAddressIsHTTPSWithAHost(t *testing.T) {
	if got, err := CheckServerURL(" https://ACME.example/mcp "); err != nil || got != "https://acme.example/mcp" {
		t.Errorf("CheckServerURL = %q, %v", got, err)
	}
	for _, bad := range []string{"http://acme.example/mcp", "https:///mcp", "https://u:p@acme.example/mcp",
		"https://acme.example/mcp#x", "acme.example"} {
		if _, err := CheckServerURL(bad); err == nil {
			t.Errorf("CheckServerURL(%q) took it", bad)
		}
	}
	for _, address := range []string{"127.0.0.1:443", "10.0.0.2:443", "100.64.1.1:443", "[::1]:443", "169.254.1.1:80"} {
		if PublicOnly("tcp", address, nil) == nil {
			t.Errorf("PublicOnly took %s", address)
		}
	}
	if err := PublicOnly("tcp", "93.184.216.34:443", nil); err != nil {
		t.Errorf("PublicOnly refused a public address: %v", err)
	}
}

// olderServer speaks 2025-11-25 only: it refuses a stateless request with a
// plain 400 and answers tools/list as a stream once a session is open.
type olderServer struct {
	mu      sync.Mutex
	methods []string
}

func (o *olderServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	raw, _ := io.ReadAll(r.Body)
	var msg struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	_ = json.Unmarshal(raw, &msg)
	o.mu.Lock()
	o.methods = append(o.methods, msg.Method)
	o.mu.Unlock()
	switch {
	case r.Header.Get("MCP-Protocol-Version") == StatelessVersion:
		http.Error(w, "Bad Request: No valid session ID provided", http.StatusBadRequest)
	case msg.Method == "initialize":
		w.Header().Set("Mcp-Session-Id", "s-1")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(msg.ID) + `,"result":{"protocolVersion":"2025-11-25"}}`))
	case msg.Method == "notifications/initialized":
		w.WriteHeader(http.StatusAccepted)
	case r.Header.Get("Mcp-Session-Id") != "s-1":
		http.Error(w, "no session", http.StatusBadRequest)
	default:
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{}}\n\n" +
			"data: {\"jsonrpc\":\"2.0\",\"id\":" + string(msg.ID) + ",\"result\":{\"tools\":[{\"name\":\"search_pages\"}]}}\n\n"))
	}
}

func TestAServerThatRefusesAStatelessRequestIsCalledWithASession(t *testing.T) {
	older := &olderServer{}
	web := httptest.NewServer(older)
	defer web.Close()
	r := &Remote{URL: web.URL, HTTP: web.Client()}
	for range 2 {
		tools, err := r.Tools(context.Background())
		if err != nil || len(tools) != 1 || tools[0].Name != "search_pages" {
			t.Fatalf("tools = %+v, %v", tools, err)
		}
	}
	if got := strings.Join(older.methods, " "); got != "tools/list initialize notifications/initialized tools/list tools/list" {
		t.Errorf("the server was sent %s", got)
	}
}

func TestAnInputRequiredCallAnswersItsPageAndIsRetriedWithItsState(t *testing.T) {
	var asked []map[string]any
	web := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Params map[string]any  `json:"params"`
		}
		_ = json.NewDecoder(r.Body).Decode(&msg)
		asked = append(asked, msg.Params)
		w.Header().Set("Content-Type", "application/json")
		result := `{"resultType":"input_required","requestState":"st-9","inputRequests":{"login":` +
			`{"method":"elicitation/create","params":{"mode":"url","message":"Type it","url":"https://acme.example/p/1"}}}}`
		if msg.Params["requestState"] == "st-9" {
			result = `{"content":[{"type":"text","text":"answered"}]}`
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":` + string(msg.ID) + `,"result":` + result + `}`))
	}))
	defer web.Close()
	r := &Remote{URL: web.URL, HTTP: web.Client()}
	reply, err := r.Call(context.Background(), "person_login", json.RawMessage(`{"site":"x.example"}`), nil, nil)
	if err != nil || len(reply.Inputs) != 1 || reply.Inputs[0].URL != "https://acme.example/p/1" ||
		reply.Inputs[0].Key != "login" || reply.Inputs[0].State != "st-9" || reply.Inputs[0].Mode != "url" {
		t.Fatalf("the first call answered %+v, %v", reply, err)
	}
	reply, err = r.Call(context.Background(), "person_login", json.RawMessage(`{"site":"x.example"}`), nil,
		&Retry{State: "st-9", Responses: map[string]any{"login": map[string]string{"action": "accept"}}})
	if err != nil || reply.Text != "answered" || len(reply.Inputs) != 0 {
		t.Fatalf("the retry answered %+v, %v", reply, err)
	}
	meta, _ := asked[0]["_meta"].(map[string]any)
	if meta["io.modelcontextprotocol/protocolVersion"] != StatelessVersion {
		t.Errorf("the first call's _meta = %v", meta)
	}
	if responses, _ := asked[1]["inputResponses"].(map[string]any); responses["login"] == nil {
		t.Errorf("the retry sent %v", asked[1])
	}
}
