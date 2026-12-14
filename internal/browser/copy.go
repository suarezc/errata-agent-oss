package browser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// A read copy is a browser on a copy of a profile, made when it opens. It
// starts with the profile's sign-ins and cookies, and nothing it changes is
// copied back. The writable browser is the one on the profile itself.
const (
	EnvCopies = "ERRATA_AGENT_BROWSER_COPIES"

	DefaultCopies = 3
)

// Copies is how many read copies may be open at once; 0 turns them off.
func Copies() int {
	if raw := strings.TrimSpace(os.Getenv(EnvCopies)); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n >= 0 {
			return n
		}
	}
	return DefaultCopies
}

var ErrCopiesFull = errors.New("every read copy allowed is already open")

var ErrNoCopies = errors.New("this browser opens no read copies")

// Copier is a provider that opens read copies of a profile. OpenCopy returns
// ErrCopiesFull when most copies are already open.
type Copier interface {
	ReadCopies() bool

	OpenCopy(ctx context.Context, profile string, most int) (Session, error)
}

func (p *LocalProvider) ReadCopies() bool { return true }

// CopyInfo is how a read copy was made. From is "profile" when the files were
// copied off the profile, and "state" when the writable browser was running and
// the files came from the state kept at its open, with its cookies read over CDP.
// CopyMs is the file copy alone; Ms is the whole open, Chrome's start included.
type CopyInfo struct {
	From    string
	Bytes   int64
	Files   int
	Cookies int
	CopyMs  int64
	Ms      int64
}

type Copied interface {
	Copy() (CopyInfo, bool)
}

func IsCopy(session Session) bool {
	if copied, ok := session.(Copied); ok {
		_, is := copied.Copy()
		return is
	}
	return false
}

func CopyOf(session Session) (CopyInfo, bool) {
	if copied, ok := session.(Copied); ok {
		return copied.Copy()
	}
	return CopyInfo{}, false
}

// profileState is what carries sign-ins and site state, relative to the
// profile. Caches are left out, and so are the Singleton* locks: a copy that
// holds them is refused or handed to the running Chrome.
var profileState = []string{
	"Local State",
	screenFile,
	"Default/Preferences",
	"Default/Secure Preferences",
	"Default/Cookies",
	"Default/Cookies-journal",
	"Default/Network/Cookies",
	"Default/Network/Cookies-journal",
	"Default/LocalStorage",
	"Default/LocalStorage-journal",
	"Default/Local Storage",
	"Default/IndexedDB",
	"Default/Login Data",
	"Default/Login Data-journal",
	"Default/Login Data For Account",
	"Default/Login Data For Account-journal",
}

func neverCopied(name string) bool {
	return strings.HasPrefix(name, "Singleton") || name == "DevToolsActivePort"
}

// copyState copies the sign-ins and site state of the profile at src into dst.
// It is safe only while no Chrome has src open.
func copyState(src, dst string) (int64, int, error) {
	if err := os.MkdirAll(filepath.Join(dst, "Default"), 0o700); err != nil {
		return 0, 0, err
	}
	var bytes int64
	files := 0
	for _, rel := range profileState {
		from := filepath.Join(src, filepath.FromSlash(rel))
		info, err := os.Lstat(from)
		if err != nil {
			continue
		}
		to := filepath.Join(dst, filepath.FromSlash(rel))
		if !info.IsDir() {
			n, err := copyFile(from, to, info.Mode())
			if err != nil {
				return bytes, files, err
			}
			bytes, files = bytes+n, files+1
			continue
		}
		err = filepath.WalkDir(from, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if neverCopied(entry.Name()) {
				return nil
			}
			rest, _ := filepath.Rel(from, path)
			target := filepath.Join(to, rest)
			if entry.IsDir() {
				return os.MkdirAll(target, 0o700)
			}
			if !entry.Type().IsRegular() {
				return nil
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			n, err := copyFile(path, target, info.Mode())
			bytes, files = bytes+n, files+1
			return err
		})
		if err != nil {
			return bytes, files, err
		}
	}
	return bytes, files, nil
}

func copyFile(from, to string, mode fs.FileMode) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(to), 0o700); err != nil {
		return 0, err
	}
	in, err := os.Open(from)
	if err != nil {
		return 0, err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, mode.Perm()|0o600)
	if err != nil {
		return 0, err
	}
	n, err := io.Copy(out, in)
	if closeErr := out.Close(); err == nil {
		err = closeErr
	}
	return n, err
}

// keepState replaces the kept state of a profile with a fresh copy of it, made
// while no Chrome has it open. A read copy opened while the writable browser
// runs starts from it.
func keepState(profileDir, stateDir string) error {
	fresh := stateDir + ".new-" + shortID()
	if _, _, err := copyState(profileDir, fresh); err != nil {
		os.RemoveAll(fresh)
		return err
	}
	old := stateDir + ".old-" + shortID()
	if err := os.Rename(stateDir, old); err != nil && !errors.Is(err, fs.ErrNotExist) {
		os.RemoveAll(fresh)
		return err
	}
	if err := os.Rename(fresh, stateDir); err != nil {
		os.RemoveAll(fresh)
		return err
	}
	os.RemoveAll(old)
	return nil
}

func copiesDir(data string) string { return filepath.Join(data, "browsers", "copies") }

func statesDir(data string) string { return filepath.Join(data, "browsers", "state") }

// SweepCopies removes every read copy's directory under data, and returns how
// many it removed. It runs when nothing has a copy open: at start.
func SweepCopies(data string) int {
	if strings.TrimSpace(data) == "" {
		return 0
	}
	entries, err := os.ReadDir(copiesDir(data))
	if err != nil {
		return 0
	}
	removed := 0
	for _, entry := range entries {
		if os.RemoveAll(filepath.Join(copiesDir(data), entry.Name())) == nil {
			removed++
		}
	}
	return removed
}

type cdpCookie struct {
	Name         string          `json:"name"`
	Value        string          `json:"value"`
	Domain       string          `json:"domain"`
	Path         string          `json:"path"`
	Expires      float64         `json:"expires"`
	HTTPOnly     bool            `json:"httpOnly"`
	Secure       bool            `json:"secure"`
	Session      bool            `json:"session"`
	SameSite     string          `json:"sameSite,omitempty"`
	Priority     string          `json:"priority,omitempty"`
	SourceScheme string          `json:"sourceScheme,omitempty"`
	SourcePort   int             `json:"sourcePort,omitempty"`
	PartitionKey json.RawMessage `json:"partitionKey,omitempty"`
}

func (c cdpCookie) param() map[string]any {
	out := map[string]any{
		"name": c.Name, "value": c.Value, "domain": c.Domain, "path": c.Path,
		"httpOnly": c.HTTPOnly, "secure": c.Secure,
	}
	if !c.Session && c.Expires > 0 {
		out["expires"] = c.Expires
	}
	for key, value := range map[string]string{
		"sameSite": c.SameSite, "priority": c.Priority, "sourceScheme": c.SourceScheme,
	} {
		if value != "" {
			out[key] = value
		}
	}
	if c.SourcePort > 0 {
		out["sourcePort"] = c.SourcePort
	}
	if len(c.PartitionKey) > 0 && string(c.PartitionKey) != "null" {
		var key any
		if json.Unmarshal(c.PartitionKey, &key) == nil {
			out["partitionKey"] = key
		}
	}
	return out
}

// cdpCookies reads every cookie of the browser at the browser-level CDP
// endpoint wsURL, session cookies too.
func cdpCookies(ctx context.Context, wsURL string) ([]cdpCookie, error) {
	raw, err := cdpCall(ctx, wsURL, "Storage.getCookies", map[string]any{})
	if err != nil {
		return nil, err
	}
	var got struct {
		Cookies []cdpCookie `json:"cookies"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		return nil, fmt.Errorf("Storage.getCookies answered %s: %w", oneLineOf(raw), err)
	}
	return got.Cookies, nil
}

// loadCookies replaces every cookie of the browser at wsURL with cookies.
func loadCookies(ctx context.Context, wsURL string, cookies []cdpCookie) error {
	if _, err := cdpCall(ctx, wsURL, "Storage.clearCookies", map[string]any{}); err != nil {
		return err
	}
	if len(cookies) == 0 {
		return nil
	}
	params := make([]any, 0, len(cookies))
	for _, cookie := range cookies {
		params = append(params, cookie.param())
	}
	_, err := cdpCall(ctx, wsURL, "Storage.setCookies", map[string]any{"cookies": params})
	return err
}

func oneLineOf(raw []byte) string {
	text := strings.Join(strings.Fields(string(raw)), " ")
	if len(text) > 200 {
		text = text[:200] + "…"
	}
	return text
}

// OpenCopy opens a read copy of the profile, on a display and a live view of
// its own. While the writable browser runs, the files come from the state kept
// when it opened, and its cookies are read over CDP and loaded into the copy.
func (p *LocalProvider) OpenCopy(ctx context.Context, profile string, most int) (Session, error) {
	chromium, err := ChromiumPath()
	if err != nil {
		return nil, err
	}
	if !p.reserveCopy(most) {
		return nil, ErrCopiesFull
	}
	reserved := true
	defer func() {
		if reserved {
			p.unreserveCopy()
		}
	}()

	name := sanitiseProfile(profile, AgentProfile)
	src, err := p.profileDir(name)
	if err != nil {
		return nil, err
	}
	screen, err := screenFor(src)
	if err != nil {
		return nil, err
	}
	id := shortID()
	dir := filepath.Join(copiesDir(p.Data), id)
	started := time.Now()
	info := CopyInfo{From: "profile"}
	var cookies []cdpCookie
	if pid, held := lockHolder(src); held && processAlive(pid) {
		info.From = "state"
		src = filepath.Join(statesDir(p.Data), name)
		if writable := p.writable(name); writable != nil && writable.cdpURL != "" {
			read, err := cdpCookies(ctx, writable.cdpURL)
			if err != nil {
				return nil, fmt.Errorf("the writable browser's cookies could not be read: %w", err)
			}
			cookies = read
		}
	}
	copying := time.Now()
	bytes, files, err := copyState(src, dir)
	if err != nil {
		os.RemoveAll(dir)
		return nil, fmt.Errorf("the profile could not be copied: %w", err)
	}
	info.Bytes, info.Files = bytes, files
	info.CopyMs = time.Since(copying).Milliseconds()

	session := &LocalSession{
		provider: p, id: id, profile: name, userDataDir: dir, screen: screen,
		copy: &info,
	}
	startsFresh(dir)
	if err := session.start(ctx, chromium); err != nil {
		session.stop(ctx)
		p.release(session.display)
		os.RemoveAll(dir)
		return nil, err
	}
	if info.From == "state" {
		if err := loadCookies(ctx, session.cdpURL, cookies); err != nil {
			_ = session.Close(context.WithoutCancel(ctx))
			reserved = false
			return nil, fmt.Errorf("the cookies could not be loaded into the copy: %w", err)
		}
		info.Cookies = len(cookies)
	}
	info.Ms = time.Since(started).Milliseconds()
	p.mu.Lock()
	p.sessions[session.id] = session
	p.mu.Unlock()
	reserved = false
	return session, nil
}

func (p *LocalProvider) reserveCopy(most int) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.copies >= most {
		return false
	}
	p.copies++
	return true
}

func (p *LocalProvider) unreserveCopy() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.copies > 0 {
		p.copies--
	}
}

func (p *LocalProvider) writable(name string) *LocalSession {
	queue := p.queueFor(name)
	queue.mu.Lock()
	holder := queue.holder
	queue.mu.Unlock()
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.sessions[holder]
}

func (s *LocalSession) Copy() (CopyInfo, bool) {
	if s.copy == nil {
		return CopyInfo{}, false
	}
	return *s.copy, true
}
