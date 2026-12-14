package execd

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newDaemon(t *testing.T) (*httptest.Server, string) {
	t.Helper()
	root := t.TempDir()
	daemon := &Daemon{Token: "t0ken", Root: root}
	handler, err := daemon.Handler()
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return server, root
}

func post(t *testing.T, server *httptest.Server, path, token string, body any) (*http.Response, string) {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, server.URL+path, strings.NewReader(string(encoded)))
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	said, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return resp, string(said)
}

func TestACommandRunsInTheWorkspaceAndAnswersWithWhatItDid(t *testing.T) {
	server, root := newDaemon(t)
	resp, body := post(t, server, ExecPath, "t0ken", Request{Command: "pwd; echo hello"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the daemon answered %d: %s", resp.StatusCode, body)
	}
	var answer Answer
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Exit != 0 {
		t.Errorf("the command exited %d: %s", answer.Exit, answer.Stderr)
	}
	if !strings.Contains(answer.Stdout, root) || !strings.Contains(answer.Stdout, "hello") {
		t.Errorf("stdout = %q, want the workspace and the echo", answer.Stdout)
	}
}

func TestTheCommandIsAShellScript(t *testing.T) {
	server, root := newDaemon(t)
	_, body := post(t, server, ExecPath, "t0ken", Request{Command: `cat > note.txt <<'END'
the owner said yes
END
grep -c yes note.txt`})
	var answer Answer
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(answer.Stdout) != "1" {
		t.Errorf("the heredoc did not land: %+v", answer)
	}
	written, err := os.ReadFile(filepath.Join(root, "note.txt"))
	if err != nil || !strings.Contains(string(written), "the owner said yes") {
		t.Errorf("the file the command wrote is %q (%v)", written, err)
	}
}

func TestAFailedCommandIsAnswered(t *testing.T) {
	server, _ := newDaemon(t)
	resp, body := post(t, server, ExecPath, "t0ken",
		Request{Command: "echo trouble >&2; exit 3"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("a failed command answered %d", resp.StatusCode)
	}
	var answer Answer
	if err := json.Unmarshal([]byte(body), &answer); err != nil {
		t.Fatal(err)
	}
	if answer.Exit != 3 || !strings.Contains(answer.Stderr, "trouble") {
		t.Errorf("answer = %+v", answer)
	}
}

func TestACommandPastItsTimeoutIsStopped(t *testing.T) {
	daemon := &Daemon{Token: "t0ken", Root: t.TempDir()}
	answer := daemon.Run(t.Context(), Request{Command: "sleep 5", TimeoutMS: 200})
	if answer.Exit != TimedOut {
		t.Errorf("a command that ran out of time exited %d, want %d", answer.Exit, TimedOut)
	}
	if !strings.Contains(answer.Stderr, "was stopped") {
		t.Errorf("stderr = %q", answer.Stderr)
	}
}

func TestTheTimeoutIsBoundedBothWays(t *testing.T) {
	for _, c := range []struct{ asked, want int }{
		{0, DefaultTimeoutMS}, {-1, DefaultTimeoutMS},
		{5_000, 5_000}, {MaxTimeoutMS + 1, MaxTimeoutMS},
	} {
		if got := bounded(c.asked); got != c.want {
			t.Errorf("a timeout of %d ms became %d, want %d", c.asked, got, c.want)
		}
	}
}

func TestAnOversizedAnswerIsCutAndSaysSo(t *testing.T) {
	daemon := &Daemon{Token: "t0ken", Root: t.TempDir()}
	answer := daemon.Run(t.Context(), Request{
		Command: "head -c 2000000 /dev/zero | tr '\\0' 'z'; touch finished"})
	if !answer.Truncated {
		t.Error("a two-megabyte answer came back whole and quiet")
	}
	if len(answer.Stdout) > OutputLimit {
		t.Errorf("stdout is %d bytes, over the %d limit", len(answer.Stdout), OutputLimit)
	}
	if _, err := os.Stat(filepath.Join(daemon.Root, "finished")); err != nil {
		t.Error("the command was killed at the limit instead of being cut")
	}
}

func TestAFileIsWrittenUnderTheWorkspaceAndNowhereElse(t *testing.T) {
	server, root := newDaemon(t)
	resp, body := post(t, server, PutPath, "t0ken",
		PutRequest{Path: "answers/standing_read-412.txt", Content: "the whole answer"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the put answered %d: %s", resp.StatusCode, body)
	}
	written, err := os.ReadFile(filepath.Join(root, "answers", "standing_read-412.txt"))
	if err != nil || string(written) != "the whole answer" {
		t.Fatalf("the file is %q (%v)", written, err)
	}

	for _, wrong := range []string{"../escaped", "/etc/passwd", "answers/../../escaped", ""} {
		resp, _ := post(t, server, PutPath, "t0ken", PutRequest{Path: wrong, Content: "no"})
		if resp.StatusCode == http.StatusOK {
			t.Errorf("a put to %q was allowed", wrong)
		}
	}
}

func TestTheSpillPathResolvesUnderTheWorkspace(t *testing.T) {
	daemon := &Daemon{Token: "t0ken", Root: Workspace}
	where, ok := daemon.resolve(Workspace + "/answers/standing_read-412.txt")
	if !ok || where != "/work/answers/standing_read-412.txt" {
		t.Fatalf("the spill resolves to %q (%v)", where, ok)
	}
	for _, wrong := range []string{"/workshop/x", "/work/../etc/passwd", "/etc/passwd"} {
		if _, ok := daemon.resolve(wrong); ok {
			t.Errorf("%q resolved inside the workspace", wrong)
		}
	}
}

func TestACallWithoutTheTokenIsRefused(t *testing.T) {
	server, _ := newDaemon(t)
	for _, token := range []string{"", "wrong"} {
		resp, _ := post(t, server, ExecPath, token, Request{Command: "echo in"})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("a call with token %q answered %d", token, resp.StatusCode)
		}
		resp, _ = post(t, server, PutPath, token, PutRequest{Path: "x", Content: "y"})
		if resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("a put with token %q answered %d", token, resp.StatusCode)
		}
	}

	resp, err := http.Get(server.URL + HealthPath)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Errorf("health answered %d", resp.StatusCode)
	}
}

func TestExecWantsAPost(t *testing.T) {
	server, _ := newDaemon(t)
	resp, err := http.Get(server.URL + ExecPath)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		t.Error("a GET ran a command")
	}
}

func TestADaemonWithNoTokenDoesNotStart(t *testing.T) {
	if _, err := (&Daemon{Root: t.TempDir()}).Handler(); err == nil {
		t.Fatal("a daemon with no token started")
	}
}
