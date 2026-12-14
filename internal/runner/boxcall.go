package runner

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"strings"
	"sync"

	"errata-agent/internal/files"
	"errata-agent/internal/model"
	"errata-agent/internal/store"
	"errata-agent/internal/turnlog"
)

// A BoxCall is one bash command running on a leased box. Its token
// lets the errata calls of that command reach the server, and it stops working when
// the command returns.
type BoxCall struct {
	kit *instruments

	Channel string
	VMID    int
	Address string

	mu    sync.Mutex
	shown []shownPicture

	// fetched holds the artifact ids this command read with Get.
	fetched map[string]bool
}

type shownPicture struct {
	note    string
	picture files.Picture
	path    string

	// artifact is the id the picture was read from, when this command fetched it.
	artifact string
}

// ShownMost is the most pictures one command shows the model.
const ShownMost = 8

type boxCalls struct {
	mu   sync.Mutex
	open map[string]*BoxCall
}

type boxCallKey struct{}

func withBoxCall(ctx context.Context, call *BoxCall) context.Context {
	return context.WithValue(ctx, boxCallKey{}, call)
}

func boxCallIn(ctx context.Context) *BoxCall {
	call, _ := ctx.Value(boxCallKey{}).(*BoxCall)
	return call
}

const (
	BridgeURLVar   = "ERRATA_SERVER_URL"
	BridgeTokenVar = "ERRATA_SERVER_TOKEN"
)

// armBoxCall gives the command in ctx a token when the channel holds a leased box
// and this server knows the address a box reaches it on. The prefix exports the
// address and the token to the command.
func (r *Runner) armBoxCall(ctx context.Context, channel string) (string, func()) {
	call := boxCallIn(ctx)
	home := strings.TrimSpace(r.BoxHome)
	if call == nil || home == "" || r.Store == nil {
		return "", func() {}
	}
	token, done, err := r.openBoxCall(call, channel)
	if err != nil {
		return "", func() {}
	}
	prefix := fmt.Sprintf("export %s=%s %s=%s\n",
		BridgeURLVar, shellQuote(home), BridgeTokenVar, shellQuote(token))
	return prefix, done
}

// OpenBoxCall opens a call for a command of this task and step on the channel's
// leased box, and returns its token and the function that ends it.
func (r *Runner) OpenBoxCall(task store.Task, step store.Step, channel string) (*BoxCall, string, func(), error) {
	call := &BoxCall{kit: &instruments{runner: r, task: task, step: step,
		eventIDs: ids(task.ID, step.ID)}}
	token, done, err := r.openBoxCall(call, channel)
	return call, token, done, err
}

func (r *Runner) openBoxCall(call *BoxCall, channel string) (string, func(), error) {
	box, found, err := r.Store.BoxOfChannel(channel)
	if err != nil {
		return "", nil, err
	}
	if !found {
		return "", nil, fmt.Errorf("no box is leased to %s", channel)
	}
	raw := make([]byte, 16)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	token := hex.EncodeToString(raw)
	call.Channel, call.VMID, call.Address = channel, box.VMID, box.Address

	r.calls.mu.Lock()
	if r.calls.open == nil {
		r.calls.open = map[string]*BoxCall{}
	}
	r.calls.open[token] = call
	r.calls.mu.Unlock()
	return token, func() {
		r.calls.mu.Lock()
		delete(r.calls.open, token)
		r.calls.mu.Unlock()
	}, nil
}

func shellQuote(text string) string {
	return "'" + strings.ReplaceAll(text, "'", `'\''`) + "'"
}

var (
	ErrNoBoxCall = errors.New("no command on a leased box holds that token")
	ErrNotTheBox = errors.New("the request did not come from the box the command runs on")
)

// BoxCallFor returns the running command a request's token belongs to. The box must
// still be the channel's leased box, and the request must come from its address.
func (r *Runner) BoxCallFor(token, remote string) (*BoxCall, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrNoBoxCall
	}
	var call *BoxCall
	r.calls.mu.Lock()
	for held, one := range r.calls.open {
		if subtle.ConstantTimeCompare([]byte(held), []byte(token)) == 1 {
			call = one
		}
	}
	r.calls.mu.Unlock()
	if call == nil {
		return nil, ErrNoBoxCall
	}
	box, found, err := r.Store.BoxOfChannel(call.Channel)
	if err != nil || !found || box.VMID != call.VMID {
		return nil, ErrNoBoxCall
	}
	if hostOf(box.Address) != hostOf(remote) {
		return nil, ErrNotTheBox
	}
	return call, nil
}

func hostOf(address string) string {
	address = strings.TrimSpace(address)
	if strings.Contains(address, "://") {
		if parsed, err := url.Parse(address); err == nil {
			address = parsed.Host
		}
	}
	if host, _, err := net.SplitHostPort(address); err == nil {
		address = host
	}
	return strings.Trim(address, "[]")
}

var ErrShownMost = fmt.Errorf("this command has shown %d pictures, the most one command shows",
	ShownMost)

// Show keeps a picture to follow the command's output. It is written under the step
// before the model sees it. from is the artifact id the box read it from, and counts
// only when this command fetched that artifact. Otherwise sum, the sha256 of the file
// the picture was read from, names the artifact a box on this channel fetched as it.
func (c *BoxCall) Show(from, sum, note string, raw []byte) (int, error) {
	known := c.fetchedAs(sum)
	picture, err := files.Viewable(raw)
	if err != nil {
		return 0, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.shown) >= ShownMost {
		return len(c.shown), ErrShownMost
	}
	kit := c.kit
	ext := files.Ext(picture.Type)
	path := ""
	for n := len(c.shown) + 1; n < 10_000; n++ {
		candidate := turnlog.FilePath(kit.task.ID, kit.step.ID, fmt.Sprintf("shown-%d%s", n, ext))
		err := turnlog.WriteFile(kit.runner.Store.DataDir(), candidate, picture.Data)
		if err == nil {
			path = candidate
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return len(c.shown), err
		}
	}
	from = kit.runner.Store.ResolveID(strings.TrimSpace(from))
	if !c.fetched[from] {
		from = known
	}
	c.shown = append(c.shown, shownPicture{note: oneLine(clipRunes(note, 200)),
		picture: picture, path: path, artifact: from})
	return len(c.shown), nil
}

func (c *BoxCall) items() []model.Item {
	c.mu.Lock()
	defer c.mu.Unlock()
	out := make([]model.Item, 0, len(c.shown))
	for _, one := range c.shown {
		out = append(out, model.ImageItem(one.note,
			base64.StdEncoding.EncodeToString(one.picture.Data), one.picture.Type, one.path))
		c.kit.runner.shown(c.kit.task, c.kit.step, one.artifact, c.kit.channel)
	}
	return out
}

func (c *BoxCall) fetchedOne(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.fetched == nil {
		c.fetched = map[string]bool{}
	}
	c.fetched[id] = true
}
