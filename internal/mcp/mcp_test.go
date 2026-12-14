package mcp

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

const fakeServerSource = `package main

// A tiny MCP server over stdin and stdout, for errata-agent's client test.

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

type request struct {
	ID     *int            ` + "`json:\"id\"`" + `
	Method string          ` + "`json:\"method\"`" + `
	Params json.RawMessage ` + "`json:\"params\"`" + `
}

func main() {
	out := bufio.NewWriter(os.Stdout)
	defer out.Flush()
	// A server that logs to its own stdout: the client has to skip this.
	fmt.Fprintln(out, "starting up, this line is not JSON")
	out.Flush()

	in := bufio.NewScanner(os.Stdin)
	in.Buffer(make([]byte, 0, 64*1024), 8<<20)
	for in.Scan() {
		line := strings.TrimSpace(in.Text())
		if line == "" {
			continue
		}
		var req request
		if err := json.Unmarshal([]byte(line), &req); err != nil {
			continue
		}
		if req.ID == nil {
			// A notification. Nothing is answered, and the client must not
			// be waiting for one.
			fmt.Fprintf(out, "{\"jsonrpc\":\"2.0\",\"method\":\"notifications/message\",\"params\":{\"note\":%q}}\n", req.Method)
			out.Flush()
			continue
		}
		// An answer to an id nobody asked about, before the real one.
		fmt.Fprintln(out, "{\"jsonrpc\":\"2.0\",\"id\":99999,\"result\":{}}")

		switch req.Method {
		case "initialize":
			fmt.Fprintln(out, "{\"jsonrpc\":\"2.0\",\"id\":"+itoa(*req.ID)+",\"result\":{\"protocolVersion\":\"2025-06-18\",\"serverInfo\":{\"name\":\"fake\",\"version\":\"1.2.3\"}}}")
		case "tools/list":
			fmt.Fprintln(out, "{\"jsonrpc\":\"2.0\",\"id\":"+itoa(*req.ID)+",\"result\":{\"tools\":["+
				"{\"name\":\"browser_navigate\",\"description\":\"Navigate to a URL\",\"inputSchema\":{\"type\":\"object\",\"properties\":{\"url\":{\"type\":\"string\",\"description\":\"The URL\"}},\"required\":[\"url\"]}},"+
				"{\"name\":\"browser_click\",\"description\":\"Click\",\"inputSchema\":{\"type\":\"object\",\"properties\":{\"element\":{\"type\":\"string\"},\"target\":{\"type\":\"string\"},\"button\":{\"type\":\"string\",\"enum\":[\"left\",\"right\"]}},\"required\":[\"target\"]}}"+
				"]}}")
		case "tools/call":
			var params struct {
				Name      string         ` + "`json:\"name\"`" + `
				Arguments map[string]any ` + "`json:\"arguments\"`" + `
			}
			_ = json.Unmarshal(req.Params, &params)
			switch params.Name {
			case "explode":
				fmt.Fprintln(out, "{\"jsonrpc\":\"2.0\",\"id\":"+itoa(*req.ID)+",\"error\":{\"code\":-32602,\"message\":\"no such tool: explode\"}}")
			case "browser_take_screenshot":
				fmt.Fprintln(out, "{\"jsonrpc\":\"2.0\",\"id\":"+itoa(*req.ID)+",\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"took one\"},{\"type\":\"image\",\"data\":\"UE5H\",\"mimeType\":\"image/png\"}]}}")
			case "browser_many_shots":
				fmt.Fprintln(out, "{\"jsonrpc\":\"2.0\",\"id\":"+itoa(*req.ID)+",\"result\":{\"content\":[{\"type\":\"image\",\"data\":\"QQ==\",\"mimeType\":\"image/png\"},{\"type\":\"text\",\"text\":\"three of them\"},{\"type\":\"image\",\"data\":\"Qg==\",\"mimeType\":\"image/jpeg\"},{\"type\":\"image\",\"data\":\"Qw==\"}]}}")
			case "browser_click":
				fmt.Fprintln(out, "{\"jsonrpc\":\"2.0\",\"id\":"+itoa(*req.ID)+",\"result\":{\"content\":[{\"type\":\"text\",\"text\":\"nothing there\"}],\"isError\":true}}")
			default:
				encoded, _ := json.Marshal(params.Arguments)
				answer, _ := json.Marshal(map[string]any{
					"jsonrpc": "2.0", "id": *req.ID,
					"result": map[string]any{"content": []any{
						map[string]any{"type": "text", "text": params.Name + " " + string(encoded)},
						map[string]any{"type": "text", "text": "second part"},
					}},
				})
				fmt.Fprintln(out, string(answer))
			}
		default:
			fmt.Fprintln(out, "{\"jsonrpc\":\"2.0\",\"id\":"+itoa(*req.ID)+",\"error\":{\"code\":-32601,\"message\":\"no such method\"}}")
		}
		out.Flush()
	}
}

func itoa(n int) string { return fmt.Sprint(n) }
`

var (
	buildOnce   sync.Once
	builtServer string
	buildErr    error
)

func fakeServer(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		if _, err := exec.LookPath("go"); err != nil {
			buildErr = err
			return
		}
		dir, err := mkTempDir()
		if err != nil {
			buildErr = err
			return
		}
		if err := writeFile(filepath.Join(dir, "main.go"), fakeServerSource); err != nil {
			buildErr = err
			return
		}
		if err := writeFile(filepath.Join(dir, "go.mod"), "module fakemcp\n\ngo 1.27\n"); err != nil {
			buildErr = err
			return
		}
		binary := filepath.Join(dir, "fakemcp")
		if runtime.GOOS == "windows" {
			binary += ".exe"
		}
		build := exec.Command("go", "build", "-o", binary, ".")
		build.Dir = dir
		if out, err := build.CombinedOutput(); err != nil {
			buildErr = err
			t.Logf("go build: %s", out)
			return
		}
		builtServer = binary
	})
	if buildErr != nil {
		t.Skipf("the fake MCP server could not be built: %v", buildErr)
	}
	return builtServer
}

func startFake(t *testing.T) *Client {
	t.Helper()
	client, err := Start(context.Background(), fakeServer(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	info, err := client.Initialize(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if info.Name != "fake" || info.Version != "1.2.3" {
		t.Fatalf("serverInfo = %+v", info)
	}
	return client
}

func TestTheClientInitializesListsAndCalls(t *testing.T) {
	client := startFake(t)
	ctx := context.Background()

	tools, err := client.Tools(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tools) != 2 || tools[0].Name != "browser_navigate" || tools[1].Name != "browser_click" {
		t.Fatalf("tools = %+v", tools)
	}

	args := tools[1].Arguments()
	if len(args) != 3 {
		t.Fatalf("arguments = %+v", args)
	}
	if args[0].Name != "target" || !args[0].Required || args[0].Type != "string" {
		t.Errorf("first argument = %+v, want the required one", args[0])
	}
	if args[1].Name != "button" || args[1].Required || strings.Join(args[1].Enum, ",") != "left,right" {
		t.Errorf("second argument = %+v", args[1])
	}

	result, err := client.Call(ctx, "browser_navigate", map[string]any{"url": "https://example.com"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(result.Text, `"url":"https://example.com"`) {
		t.Errorf("text = %q", result.Text)
	}
	if !strings.Contains(result.Text, "second part") {
		t.Errorf("only one content part came back: %q", result.Text)
	}
	if result.IsError {
		t.Error("a good call came back as an error")
	}

	if _, err := client.Call(ctx, "browser_snapshot", nil); err != nil {
		t.Fatal(err)
	}

	failed, err := client.Call(ctx, "browser_click", map[string]any{"target": "e9"})
	if err != nil {
		t.Fatal(err)
	}
	if !failed.IsError || failed.Text != "nothing there" {
		t.Errorf("result = %+v", failed)
	}

	shot, err := client.Call(ctx, "browser_take_screenshot", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	if len(shot.Images) != 1 || shot.Images[0].Base64 != "UE5H" ||
		shot.Images[0].MIME != "image/png" || shot.Text != "took one" {
		t.Errorf("result = %+v", shot)
	}

	shots, err := client.Call(ctx, "browser_many_shots", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	want := []Image{{Base64: "QQ==", MIME: "image/png"},
		{Base64: "Qg==", MIME: "image/jpeg"}, {Base64: "Qw==", MIME: "image/png"}}
	if !reflect.DeepEqual(shots.Images, want) || shots.Text != "three of them" {
		t.Errorf("result = %+v", shots)
	}

	if _, err := client.Call(ctx, "explode", nil); err == nil ||
		!strings.Contains(err.Error(), "no such tool") {
		t.Errorf("err = %v", err)
	}
}

func TestACallOnADeadServerFailsWithWhatItSaid(t *testing.T) {
	client, err := Start(context.Background(), "sh", "-c",
		"echo 'npm ERR! 404 @playwright/mcp' >&2; exit 1")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_, err = client.Initialize(ctx)
	if err == nil {
		t.Fatal("a dead server initialized")
	}
	if !strings.Contains(err.Error(), "@playwright/mcp") {
		t.Errorf("err = %v — the server's complaint is what names what to install", err)
	}
}

func TestACallEndsWithItsContext(t *testing.T) {
	client, err := Start(context.Background(), "sh", "-c", "cat > /dev/null")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := client.Initialize(ctx); err == nil {
		t.Fatal("a silent server answered")
	}
}

func mkTempDir() (string, error) { return os.MkdirTemp("", "errata-agent-fake-mcp-") }

func writeFile(path, content string) error {
	return os.WriteFile(path, []byte(content), 0o644)
}

func TestMain(m *testing.M) {
	code := m.Run()
	if builtServer != "" {
		_ = os.RemoveAll(filepath.Dir(builtServer))
	}
	os.Exit(code)
}

func TestStartInRunsTheServerInTheDirectoryItIsGiven(t *testing.T) {
	dir := t.TempDir()
	client, err := StartIn(context.Background(), dir, "sh", "-c", "pwd > where.txt")
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if written, err := os.ReadFile(filepath.Join(dir, "where.txt")); err == nil {
			if strings.TrimSpace(string(written)) == "" {
				t.Fatal("the server wrote nothing")
			}
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("nothing was written in %s: the server ran somewhere else", dir)
}
