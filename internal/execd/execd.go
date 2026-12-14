package execd

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path"
	"strings"
	"time"
)

const (
	DefaultPort = 8080

	ExecPath = "/exec"

	PutPath = "/put"

	HealthPath = "/health"

	Workspace = "/work"
)

const (
	DefaultTimeoutMS = 120_000

	MaxTimeoutMS = 600_000

	OutputLimit = 256 << 10

	PutLimit = 4 << 20

	TimedOut = 124
)

type Request struct {
	Command string `json:"command"`

	TimeoutMS int `json:"timeout_ms,omitempty"`
}

type Answer struct {
	Stdout string `json:"stdout"`
	Stderr string `json:"stderr"`

	Exit int `json:"exit"`

	Truncated bool `json:"truncated,omitempty"`
}

type PutRequest struct {
	Path string `json:"path"`

	Content string `json:"content"`
}

type Daemon struct {
	Token string
	Root  string

	Now func() time.Time
}

var ErrNoToken = errors.New("the exec server needs a token")

func (d *Daemon) Handler() (http.Handler, error) {
	if strings.TrimSpace(d.Token) == "" {
		return nil, ErrNoToken
	}
	if strings.TrimSpace(d.Root) == "" {
		d.Root = Workspace
	}
	if err := os.MkdirAll(d.Root, 0o755); err != nil {
		return nil, fmt.Errorf("%s could not be made: %w", d.Root, err)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+HealthPath, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "protocol": Protocol})
	})
	mux.HandleFunc("POST "+ExecPath, d.guard(d.exec))
	mux.HandleFunc("POST "+PutPath, d.guard(d.put))
	return mux, nil
}

const Protocol = "errata-exec-v1"

func (d *Daemon) guard(fn func(http.ResponseWriter, *http.Request)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !d.authorised(r) {
			http.Error(w, "no", http.StatusUnauthorized)
			return
		}
		fn(w, r)
	}
}

func (d *Daemon) authorised(r *http.Request) bool {
	given, found := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	return found && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(given)), []byte(strings.TrimSpace(d.Token))) == 1
}

func (d *Daemon) exec(w http.ResponseWriter, r *http.Request) {
	var in Request
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, PutLimit)).Decode(&in); err != nil {
		http.Error(w, "the request is not this daemon's JSON", http.StatusBadRequest)
		return
	}
	if strings.TrimSpace(in.Command) == "" {
		http.Error(w, "there is no command to run", http.StatusBadRequest)
		return
	}
	writeJSON(w, http.StatusOK, d.Run(r.Context(), in))
}

func (d *Daemon) put(w http.ResponseWriter, r *http.Request) {
	var in PutRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, PutLimit)).Decode(&in); err != nil {
		http.Error(w, "the request is not this daemon's JSON", http.StatusBadRequest)
		return
	}
	where, ok := d.resolve(in.Path)
	if !ok {
		http.Error(w, "that path is not under "+d.Root, http.StatusBadRequest)
		return
	}
	if err := os.MkdirAll(path.Dir(where), 0o755); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	if err := os.WriteFile(where, []byte(in.Content), 0o644); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "path": where, "bytes": len(in.Content)})
}

func (d *Daemon) resolve(asked string) (string, bool) {
	asked = strings.TrimSpace(asked)
	if asked == "" {
		return "", false
	}
	if !strings.HasPrefix(asked, "/") {
		asked = d.Root + "/" + asked
	}
	clean := path.Clean(asked)
	if clean != d.Root && !strings.HasPrefix(clean, d.Root+"/") {
		return "", false
	}
	return clean, true
}

func (d *Daemon) Run(ctx context.Context, in Request) Answer {
	timeout := time.Duration(bounded(in.TimeoutMS)) * time.Millisecond
	ctx, stop := context.WithTimeout(ctx, timeout)
	defer stop()
	cmd := exec.CommandContext(ctx, "bash", "-c", in.Command)
	cmd.Dir = d.root()

	cmd.Env = append(os.Environ(), "PWD="+d.root())
	var out, errOut capped
	out.limit, errOut.limit = OutputLimit, OutputLimit
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	answer := Answer{
		Stdout: out.String(), Stderr: errOut.String(),
		Truncated: out.cut || errOut.cut,
	}
	switch {
	case err == nil:
		answer.Exit = 0
	case ctx.Err() != nil:

		answer.Exit = TimedOut
		answer.Stderr = join(answer.Stderr, fmt.Sprintf(
			"the command ran for %s and was stopped", timeout))
	default:
		var exited *exec.ExitError
		if errors.As(err, &exited) {
			answer.Exit = exited.ExitCode()
		} else {
			answer.Exit = 1
			answer.Stderr = join(answer.Stderr, err.Error())
		}
	}
	return answer
}

func (d *Daemon) root() string {
	if strings.TrimSpace(d.Root) == "" {
		return Workspace
	}
	return d.Root
}

func bounded(ms int) int {
	switch {
	case ms <= 0:
		return DefaultTimeoutMS
	case ms > MaxTimeoutMS:
		return MaxTimeoutMS
	default:
		return ms
	}
}

type capped struct {
	limit int
	buf   []byte
	cut   bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.limit - len(c.buf); room > 0 {
		if len(p) <= room {
			c.buf = append(c.buf, p...)
		} else {
			c.buf = append(c.buf, p[:room]...)
			c.cut = true
		}
	} else {
		c.cut = true
	}
	return len(p), nil
}

func (c *capped) String() string { return string(c.buf) }

func join(text, line string) string {
	if strings.TrimSpace(text) == "" {
		return line
	}
	return strings.TrimRight(text, "\n") + "\n" + line
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
