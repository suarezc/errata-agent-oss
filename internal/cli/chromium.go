package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"
)

// ChromiumVar names a Chromium binary for print when the one on PATH is not wanted.
const ChromiumVar = "ERRATA_CHROMIUM"

var chromiumNames = []string{"chromium", "chromium-browser", "google-chrome",
	"google-chrome-stable", "chrome", "headless_shell"}

func findChromium() (string, error) {
	if named := strings.TrimSpace(os.Getenv(ChromiumVar)); named != "" {
		if _, err := os.Stat(named); err != nil {
			return "", fmt.Errorf("%s names %s, which is not there", ChromiumVar, named)
		}
		return named, nil
	}
	for _, name := range chromiumNames {
		if found, err := exec.LookPath(name); err == nil {
			return found, nil
		}
	}
	return "", fmt.Errorf("no Chromium is on this box: none of %s is on PATH",
		strings.Join(chromiumNames, ", "))
}

type imageCheck struct {
	Src string `json:"src"`
	OK  bool   `json:"ok"`
	Why string `json:"why,omitempty"`
}

type printed struct {
	Images []imageCheck
	PDF    []byte
}

func (p printed) broken() []imageCheck {
	var out []imageCheck
	for _, one := range p.Images {
		if !one.OK {
			out = append(out, one)
		}
	}
	return out
}

// imageWait is how long print waits for one image before it counts as not loaded.
const imageWait = 20 * time.Second

// checkImages runs in the page after its load event. An image counts as loaded when
// the browser decoded it; img.decode() rejects for an image that did not load.
var checkImages = `(async () => {
  const wait = (ms, value) => new Promise(done => setTimeout(() => done(value), ms));
  const images = Array.from(document.images);
  for (const img of images) { if (img.loading === 'lazy') img.loading = 'eager'; }
  const checks = images.map(async img => {
    const src = img.getAttribute('src') || img.currentSrc || '';
    if (!src) return {src: '(no src)', ok: false, why: 'the img has no src'};
    const decoded = await Promise.race([
      img.decode().then(() => 'ok', () => 'did not load'),
      wait(` + fmt.Sprint(imageWait.Milliseconds()) + `, 'did not load in ` +
	fmt.Sprint(int(imageWait.Seconds())) + ` seconds'),
    ]);
    const ok = decoded === 'ok' && img.complete;
    return {src, ok, why: ok ? '' : decoded};
  });
  const out = await Promise.all(checks);
  if (document.fonts && document.fonts.ready) await document.fonts.ready;
  return JSON.stringify(out);
})()`

// printPage opens the page in headless Chromium over --remote-debugging-pipe, checks
// every image, and prints a PDF only when every image loaded.
func printPage(ctx context.Context, chromium, page string) (printed, error) {
	profile, err := os.MkdirTemp("", "errata-print-")
	if err != nil {
		return printed{}, err
	}
	defer os.RemoveAll(profile)

	toChrome, ours, err := os.Pipe()
	if err != nil {
		return printed{}, err
	}
	theirs, fromChrome, err := os.Pipe()
	if err != nil {
		toChrome.Close()
		ours.Close()
		return printed{}, err
	}
	var stderr bytes.Buffer
	cmd := exec.Command(chromium, "--headless", "--no-sandbox", "--disable-gpu",
		"--disable-dev-shm-usage", "--no-first-run", "--no-default-browser-check",
		"--hide-scrollbars", "--mute-audio", "--remote-debugging-pipe",
		"--user-data-dir="+profile, "about:blank")
	cmd.ExtraFiles = []*os.File{toChrome, fromChrome}
	cmd.Stderr = &capped{buf: &stderr, limit: 8 << 10}
	if err := cmd.Start(); err != nil {
		for _, f := range []*os.File{toChrome, ours, theirs, fromChrome} {
			f.Close()
		}
		return printed{}, fmt.Errorf("Chromium would not start: %w", err)
	}
	toChrome.Close()
	fromChrome.Close()
	exited := make(chan struct{})
	go func() { _ = cmd.Wait(); close(exited) }()
	cdp := newPipeCDP(ours, theirs)
	defer func() {
		_, _ = cdp.send(context.Background(), "", "Browser.close", nil, time.Second)
		ours.Close()
		select {
		case <-exited:
		case <-time.After(5 * time.Second):
			_ = cmd.Process.Kill()
			<-exited
		}
		theirs.Close()
	}()

	out, err := drive(ctx, cdp, page)
	if err != nil && strings.TrimSpace(stderr.String()) != "" && errors.Is(err, errPipeClosed) {
		err = fmt.Errorf("%w; Chromium said: %s", err, lastLine(stderr.String()))
	}
	return out, err
}

func drive(ctx context.Context, cdp *pipeCDP, page string) (printed, error) {
	const step = 30 * time.Second
	// The first command waits for Chromium to start, which takes close to 30s on a
	// loaded machine the first time.
	const start = 90 * time.Second
	created, err := cdp.send(ctx, "", "Target.createTarget", map[string]any{"url": "about:blank"}, start)
	if err != nil {
		return printed{}, err
	}
	var target struct {
		TargetID string `json:"targetId"`
	}
	_ = json.Unmarshal(created, &target)
	attached, err := cdp.send(ctx, "", "Target.attachToTarget",
		map[string]any{"targetId": target.TargetID, "flatten": true}, step)
	if err != nil {
		return printed{}, err
	}
	var session struct {
		SessionID string `json:"sessionId"`
	}
	_ = json.Unmarshal(attached, &session)
	sid := session.SessionID
	if _, err := cdp.send(ctx, sid, "Page.enable", nil, step); err != nil {
		return printed{}, err
	}
	address := (&url.URL{Scheme: "file", Path: page}).String()
	navigated, err := cdp.send(ctx, sid, "Page.navigate", map[string]any{"url": address}, step)
	if err != nil {
		return printed{}, err
	}
	var nav struct {
		ErrorText string `json:"errorText"`
	}
	_ = json.Unmarshal(navigated, &nav)
	if nav.ErrorText != "" {
		return printed{}, fmt.Errorf("Chromium could not open the page: %s", nav.ErrorText)
	}
	if err := cdp.await(ctx, sid, "Page.loadEventFired", step); err != nil {
		return printed{}, err
	}
	evaluated, err := cdp.send(ctx, sid, "Runtime.evaluate", map[string]any{
		"expression": checkImages, "awaitPromise": true, "returnByValue": true,
	}, imageWait+step)
	if err != nil {
		return printed{}, err
	}
	var value struct {
		Result struct {
			Value string `json:"value"`
		} `json:"result"`
		Exception *struct {
			Text string `json:"text"`
		} `json:"exceptionDetails"`
	}
	if err := json.Unmarshal(evaluated, &value); err != nil || value.Exception != nil {
		return printed{}, errors.New("the image check did not run in the page")
	}
	var out printed
	if err := json.Unmarshal([]byte(value.Result.Value), &out.Images); err != nil {
		return printed{}, errors.New("the image check gave an answer that could not be read")
	}
	if len(out.broken()) > 0 {
		return out, nil
	}
	pdf, err := cdp.send(ctx, sid, "Page.printToPDF", map[string]any{
		"printBackground": true, "preferCSSPageSize": true,
	}, 2*step)
	if err != nil {
		return printed{}, err
	}
	var data struct {
		Data string `json:"data"`
	}
	if err := json.Unmarshal(pdf, &data); err != nil {
		return printed{}, err
	}
	out.PDF, err = base64.StdEncoding.DecodeString(data.Data)
	return out, err
}

var errPipeClosed = errors.New("Chromium stopped answering")

type cdpMessage struct {
	ID        int             `json:"id,omitempty"`
	Method    string          `json:"method,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	SessionID string          `json:"sessionId,omitempty"`
	Error     *struct {
		Message string `json:"message"`
	} `json:"error,omitempty"`
}

// pipeCDP speaks the DevTools protocol over the pipe pair Chromium opens with
// --remote-debugging-pipe: one JSON message per write, each ended by a NUL byte.
type pipeCDP struct {
	write    *os.File
	messages chan cdpMessage
	next     int
	seen     []cdpMessage
}

func newPipeCDP(write, read *os.File) *pipeCDP {
	p := &pipeCDP{write: write, messages: make(chan cdpMessage, 64)}
	go func() {
		defer close(p.messages)
		reader := bufio.NewReaderSize(read, 1<<20)
		for {
			raw, err := reader.ReadBytes(0)
			if len(raw) > 1 {
				var msg cdpMessage
				if json.Unmarshal(raw[:len(raw)-1], &msg) == nil {
					p.messages <- msg
				}
			}
			if err != nil {
				return
			}
		}
	}()
	return p
}

func (p *pipeCDP) send(ctx context.Context, session, method string, params map[string]any,
	within time.Duration) (json.RawMessage, error) {

	p.next++
	id := p.next
	request := map[string]any{"id": id, "method": method}
	if params != nil {
		request["params"] = params
	}
	if session != "" {
		request["sessionId"] = session
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	if _, err := p.write.Write(append(raw, 0)); err != nil {
		return nil, errPipeClosed
	}
	var answer json.RawMessage
	var refused error
	err = p.until(ctx, within, method, func(msg cdpMessage) bool {
		if msg.ID != id {
			return false
		}
		answer = msg.Result
		if msg.Error != nil {
			refused = errors.New(method + ": " + msg.Error.Message)
		}
		return true
	})
	if err != nil {
		return nil, err
	}
	return answer, refused
}

func (p *pipeCDP) await(ctx context.Context, session, event string, within time.Duration) error {
	for i, msg := range p.seen {
		if msg.Method == event && msg.SessionID == session {
			p.seen = append(p.seen[:i], p.seen[i+1:]...)
			return nil
		}
	}
	return p.until(ctx, within, event, func(msg cdpMessage) bool {
		return msg.Method == event && msg.SessionID == session
	})
}

func (p *pipeCDP) until(ctx context.Context, within time.Duration, what string,
	match func(cdpMessage) bool) error {

	timer := time.NewTimer(within)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return fmt.Errorf("%s did not finish: %w", what, ctx.Err())
		case <-timer.C:
			return fmt.Errorf("%s did not finish in %s", what, within)
		case msg, open := <-p.messages:
			if !open {
				return errPipeClosed
			}
			if match(msg) {
				return nil
			}
			if msg.Method != "" {
				p.seen = append(p.seen, msg)
			}
		}
	}
}

type capped struct {
	buf   *bytes.Buffer
	limit int
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.limit - c.buf.Len(); room > 0 {
		c.buf.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func lastLine(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return strings.TrimSpace(lines[len(lines)-1])
}
