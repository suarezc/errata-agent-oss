package browser

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

const (
	EnvLocalHost = "ERRATA_AGENT_LOCAL_BROWSER_HOST"

	EnvLocalChromium = "ERRATA_AGENT_LOCAL_CHROMIUM"

	EnvPlaywrightBrowsers = "PLAYWRIGHT_BROWSERS_PATH"

	EnvLocalNoVNC = "ERRATA_AGENT_LOCAL_NOVNC"

	envData = "ERRATA_AGENT_DATA"
)

const DefaultNoVNC = "/usr/share/novnc"

const FirstDisplay = 100

const LocalStartWall = 45 * time.Second

type LocalScreen struct{ Width, Height int }

func (s LocalScreen) String() string { return fmt.Sprintf("%dx%d", s.Width, s.Height) }

var LocalScreens = []LocalScreen{
	{1366, 768},
	{1440, 900},
	{1536, 864},
	{1600, 900},
	{1680, 1050},
	{1920, 1080},
}

const screenFile = "size"

type LocalProvider struct {
	Data string

	mu       sync.Mutex
	sessions map[string]*LocalSession

	displays map[int]bool

	queues map[string]*profileQueue

	copies int
}

func NewLocal(data string) *LocalProvider {
	if strings.TrimSpace(data) == "" {
		data = "data"
	}
	SweepCopies(data)
	return &LocalProvider{
		Data:     data,
		sessions: map[string]*LocalSession{},
		displays: map[int]bool{},
		queues:   map[string]*profileQueue{},
	}
}

var (
	localOnce   sync.Once
	localShared *LocalProvider
	localMu     sync.Mutex
)

func SharedLocal() *LocalProvider {
	localOnce.Do(func() {
		data := strings.TrimSpace(os.Getenv(envData))
		if data == "" {
			data = "data"
		}
		provider := NewLocal(data)
		localMu.Lock()
		localShared = provider
		localMu.Unlock()
	})
	localMu.Lock()
	defer localMu.Unlock()
	return localShared
}

func ShutdownLocal() {
	localMu.Lock()
	provider := localShared
	localMu.Unlock()
	if provider != nil {
		provider.Shutdown()
	}
}

func (p *LocalProvider) ID() string { return "local" }

func (p *LocalProvider) Shutdown() {
	p.mu.Lock()
	open := make([]*LocalSession, 0, len(p.sessions))
	for _, session := range p.sessions {
		open = append(open, session)
	}
	p.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	for _, session := range open {
		_ = session.Close(ctx)
	}
}

func (p *LocalProvider) Sessions() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.sessions)
}

func (p *LocalProvider) Open(ctx context.Context, profile string) (Session, error) {
	chromium, err := ChromiumPath()
	if err != nil {
		return nil, err
	}
	for _, tool := range []string{"Xvfb", "x11vnc", "websockify"} {
		if _, err := exec.LookPath(tool); err != nil {
			return nil, fmt.Errorf("the local browser needs %s on PATH (a headful "+
				"Chromium needs a screen, and a screen nobody can watch is not a "+
				"browser this product can hand over) — install xvfb, x11vnc and "+
				"websockify", tool)
		}
	}

	name := sanitiseProfile(profile, AgentProfile)
	dir, err := p.profileDir(name)
	if err != nil {
		return nil, err
	}
	screen, err := screenFor(dir)
	if err != nil {
		return nil, err
	}

	queue := p.queueFor(name)
	session := &LocalSession{
		provider: p, id: shortID(), profile: name,
		userDataDir: dir, screen: screen, queue: queue,
	}
	held, waited, err := queue.take(ctx, session.id)
	session.waitedFor, session.waited = held, waited
	if err != nil {
		return nil, waitError(held, waited, err)
	}

	if err := waitProfileFree(dir, ProfileFreeWall); err != nil {
		queue.give(session.id)
		return nil, waitError(held, waited, err)
	}
	startsFresh(dir)
	if err := keepState(dir, filepath.Join(statesDir(p.Data), name)); err != nil {
		session.stateErr = err.Error()
	}
	if err := session.start(ctx, chromium); err != nil {
		session.stop(ctx)
		p.release(session.display)
		queue.give(session.id)
		return nil, waitError(held, waited, err)
	}
	p.mu.Lock()
	p.sessions[session.id] = session
	p.mu.Unlock()
	return session, nil
}

func (p *LocalProvider) Tools(ctx context.Context, session Session) (Toolbox, error) {
	return StartPlaywrightMCP(ctx, session.CDPURL())
}

func (p *LocalProvider) Reattach(_ context.Context, sessionID string) (Session, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("no local browser session id to reattach to")
	}
	p.mu.Lock()
	session, found := p.sessions[sessionID]
	p.mu.Unlock()
	if !found {
		return nil, fmt.Errorf("this box has no browser %s any more", sessionID)
	}
	if session.Closed() {
		return nil, fmt.Errorf("the local browser %s was closed", sessionID)
	}
	return session, nil
}

func (p *LocalProvider) forget(id string) {
	p.mu.Lock()
	delete(p.sessions, id)
	p.mu.Unlock()
}

func (p *LocalProvider) profileDir(name string) (string, error) {
	dir := filepath.Join(p.Data, "browsers", "profiles", name)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	return dir, nil
}

type LocalSession struct {
	provider    *LocalProvider
	id          string
	profile     string
	userDataDir string
	screen      LocalScreen

	queue *profileQueue

	copy *CopyInfo

	stateErr string

	waitedFor string
	waited    time.Duration

	display   int
	debugPort int
	vncPort   int
	webPort   int
	cdpURL    string
	liveView  string
	// vncPass is the file x11vnc reads this session's password from.
	vncPass string

	chrome     *exec.Cmd
	websockify *exec.Cmd
	x11vnc     *exec.Cmd
	xvfb       *exec.Cmd

	xvfbGone    chan struct{}
	ownsDisplay bool

	chromeGone chan struct{}

	mu     sync.Mutex
	closed bool
}

func (s *LocalSession) SessionID() string { return s.id }

func (s *LocalSession) CDPURL() string { return s.cdpURL }

func (s *LocalSession) LiveViewURL() string { return s.liveView }

func (s *LocalSession) Display() string { return fmt.Sprintf(":%d", s.display) }

func (s *LocalSession) Screen() LocalScreen { return s.screen }

func (s *LocalSession) Profile() string { return s.profile }

func (s *LocalSession) Waited() (string, time.Duration) {
	return s.waitedFor, s.waited
}

func (s *LocalSession) UserDataDir() string { return s.userDataDir }

func (s *LocalSession) PIDs() []int {
	out := []int{}
	for _, cmd := range []*exec.Cmd{s.chrome, s.websockify, s.x11vnc, s.xvfb} {
		if cmd != nil && cmd.Process != nil {
			out = append(out, cmd.Process.Pid)
		}
	}
	return out
}

func (s *LocalSession) Closed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

func (s *LocalSession) Details() map[string]any {
	details := map[string]any{"display": s.Display(), "screen": s.screen.String()}
	if s.copy != nil {
		details["copy"] = true
	}
	if s.stateErr != "" {
		details["stateError"] = s.stateErr
	}
	return details
}

func (s *LocalSession) Screenshot(ctx context.Context) ([]byte, error) {
	if s.Closed() {
		return nil, fmt.Errorf("the local browser %s is closed", s.id)
	}
	return cdpScreenshot(ctx, s.debugBase())
}

func (s *LocalSession) PageShot(ctx context.Context) ([]byte, error) {
	if s.Closed() {
		return nil, fmt.Errorf("the local browser %s is closed", s.id)
	}
	return cdpPageShot(ctx, s.debugBase())
}

func (s *LocalSession) Print(ctx context.Context, html string) ([]byte, error) {
	if s.Closed() {
		return nil, fmt.Errorf("the local browser %s is closed", s.id)
	}
	return cdpPrintPDF(ctx, s.debugBase(), html)
}

func (s *LocalSession) Close(ctx context.Context) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.mu.Unlock()

	err := s.stop(ctx)
	if s.provider != nil {
		s.provider.release(s.display)
		s.provider.forget(s.id)
	}

	if s.queue != nil {
		s.queue.give(s.id)
	}
	if s.copy != nil {
		if removeErr := os.RemoveAll(s.userDataDir); err == nil {
			err = removeErr
		}
		if s.provider != nil {
			s.provider.unreserveCopy()
		}
	}
	return err
}

func (s *LocalSession) stop(ctx context.Context) error {
	err := s.quitChromium(ctx)
	endProcess(s.websockify, time.Second, nil)
	endProcess(s.x11vnc, time.Second, nil)
	if s.vncPass != "" {
		os.Remove(s.vncPass)
	}
	endProcess(s.xvfb, time.Second, s.xvfbGone)
	if s.display > 0 {
		if s.ownsDisplay {

			os.Remove(displayLock(s.display))
		}
		os.Remove(displayClaim(s.display))
	}

	clearProfileLock(s.userDataDir)
	return err
}

const ChromiumQuit = 10 * time.Second

func (s *LocalSession) quitChromium(ctx context.Context) error {
	if s.chrome == nil || s.chrome.Process == nil {
		return nil
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ChromiumQuit)
	defer cancel()
	if s.cdpURL != "" {

		_, _ = cdpCall(ctx, s.cdpURL, "Browser.close", nil)
	}
	if s.waitGone(ChromiumQuit) {
		return nil
	}

	pid := s.chrome.Process.Pid
	_ = syscall.Kill(pid, syscall.SIGTERM)
	if s.waitGone(ChromiumQuit) {
		return nil
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	if s.waitGone(ChromiumQuit) {
		return fmt.Errorf("the browser would not quit and had to be killed")
	}
	return fmt.Errorf("the browser %d would not stop, and its profile %s is "+
		"still held", pid, s.userDataDir)
}

func (s *LocalSession) waitGone(wall time.Duration) bool {
	if s.chromeGone == nil {
		return true
	}
	select {
	case <-s.chromeGone:
		return true
	case <-time.After(wall):
		return false
	}
}

func (s *LocalSession) debugBase() string {
	return fmt.Sprintf("http://127.0.0.1:%d", s.debugPort)
}

func (s *LocalSession) start(ctx context.Context, chromium string) error {
	display, err := s.provider.claimDisplay()
	if err != nil {
		return err
	}
	s.display = display

	if err := s.startXvfb(); err != nil {
		return err
	}
	if err := s.startChromium(ctx, chromium); err != nil {
		return err
	}
	if err := s.startLiveView(); err != nil {
		return err
	}
	return nil
}

const DisplayTries = 8

func (s *LocalSession) startXvfb() error {
	deadline := time.Now().Add(LocalStartWall)
	tried, why := []string{}, ""
	for try := 0; try < DisplayTries; try++ {
		tried = append(tried, s.Display())
		owned, lost, err := s.takeDisplay(deadline)
		if err != nil {
			return err
		}
		if owned {
			return nil
		}
		why = lost
		s.provider.release(s.display)
		if time.Now().After(deadline) {
			break
		}
		next, err := s.provider.claimDisplay()
		if err != nil {
			return err
		}
		s.display = next
	}
	return fmt.Errorf("no screen of this session's own: tried %s, and %s",
		strings.Join(tried, ", "), why)
}

func (s *LocalSession) takeDisplay(deadline time.Time) (owned bool, lost string, err error) {

	cmd := exec.Command("Xvfb", fmt.Sprintf(":%d", s.display),
		"-screen", "0", fmt.Sprintf("%dx%dx24", s.screen.Width, s.screen.Height),
		"-nolisten", "tcp")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := spawn(cmd); err != nil {
		return false, "", fmt.Errorf("Xvfb would not start: %w", err)
	}
	gone := make(chan struct{})
	go func(process *os.Process) {
		_, _ = process.Wait()
		close(gone)
	}(cmd.Process)
	s.xvfb, s.xvfbGone = cmd, gone

	socket := displaySocket(s.display)
	up := waitFor(time.Until(deadline), func() bool {
		if _, err := os.Stat(socket); err == nil {
			return true
		}
		return exited(gone)
	})
	held, locked := xLockHolder(s.display)
	switch {
	case up != nil:
		lost = fmt.Sprintf("Xvfb never took display %s", s.Display())
	case exited(gone):
		lost = fmt.Sprintf("the Xvfb started on %s is already gone", s.Display())
	case !locked || held != cmd.Process.Pid:
		lost = fmt.Sprintf("%s is process %d's", s.Display(), held)
	default:
		s.ownsDisplay = true
		return true, "", nil
	}
	if !exited(gone) {
		endProcess(cmd, time.Second, gone)
	}
	s.xvfb, s.xvfbGone = nil, nil
	return false, lost, nil
}

func exited(gone <-chan struct{}) bool {
	select {
	case <-gone:
		return true
	default:
		return false
	}
}

func (s *LocalSession) startChromium(ctx context.Context, chromium string) error {

	args := []string{

		"--remote-debugging-port=0",

		"--user-data-dir=" + s.userDataDir,

		fmt.Sprintf("--window-size=%d,%d", s.screen.Width, s.screen.Height),
		"--window-position=0,0",

		"--no-first-run",
		"--no-default-browser-check",

		// The debugging port alone sets navigator.webdriver; a person's browser
		// reports false.
		"--disable-blink-features=AutomationControlled",

		"--disable-features=TranslateUI",
		"about:blank",
	}

	portFile := filepath.Join(s.userDataDir, "DevToolsActivePort")
	os.Remove(portFile)

	cmd := exec.Command(chromium, args...)
	cmd.Env = append(os.Environ(), "DISPLAY="+s.Display())
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	spawned := time.Now()
	if err := spawn(cmd); err != nil {
		return fmt.Errorf("the browser would not start: %w", err)
	}
	s.chrome = cmd

	s.chromeGone = make(chan struct{})
	go func(process *os.Process, gone chan struct{}) {
		_, _ = process.Wait()
		close(gone)
	}(cmd.Process, s.chromeGone)

	handedOff := false
	if err := waitFor(LocalStartWall, func() bool {
		select {
		case <-s.chromeGone:
			handedOff = true
			return true
		default:
		}

		info, err := os.Stat(portFile)
		if err != nil || info.ModTime().Before(spawned) {
			return false
		}
		port, _ := readDevToolsPort(portFile)
		return port > 0
	}); err != nil {
		return fmt.Errorf("the browser never published a DevTools port in %s", portFile)
	}
	if handedOff {
		return fmt.Errorf("the browser exited as it started: it handed its launch "+
			"to another Chromium already holding %s", s.userDataDir)
	}
	port, err := readDevToolsPort(portFile)
	if err != nil {
		return err
	}
	s.debugPort = port
	url, err := cdpBrowserURL(ctx, s.debugBase())
	if err != nil {
		return fmt.Errorf("the browser's DevTools endpoint would not answer: %w", err)
	}
	s.cdpURL = url
	return nil
}

func (s *LocalSession) startLiveView() error {
	vncPort, err := freePort()
	if err != nil {
		return err
	}
	webPort, err := freePort()
	if err != nil {
		return err
	}
	s.vncPort, s.webPort = vncPort, webPort

	password, file, err := liveViewPassword()
	if err != nil {
		return err
	}
	s.vncPass = file
	vnc := exec.Command("x11vnc", "-display", s.Display(), "-localhost", "-passwdfile", file,
		"-forever", "-shared", "-rfbport", strconv.Itoa(vncPort))
	vnc.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := spawn(vnc); err != nil {
		return fmt.Errorf("x11vnc would not start: %w", err)
	}
	s.x11vnc = vnc
	if err := waitFor(LocalStartWall, func() bool { return listening(vncPort) }); err != nil {
		return fmt.Errorf("x11vnc never listened on %d", vncPort)
	}

	host := LocalHost()
	web := exec.Command("websockify", "--web", noVNCDir(), liveViewListen(host, webPort),
		fmt.Sprintf("localhost:%d", vncPort))
	web.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := spawn(web); err != nil {
		return fmt.Errorf("websockify would not start: %w", err)
	}
	s.websockify = web
	if err := waitFor(LocalStartWall, func() bool { return listening(webPort) || listeningAt(host, webPort) }); err != nil {
		return fmt.Errorf("websockify never listened on %d", webPort)
	}

	s.liveView = fmt.Sprintf("http://%s:%d/vnc.html?autoconnect=1&resize=scale&password=%s",
		host, webPort, password)
	return nil
}

// liveViewPassword makes the password one session's live view asks for, and
// the file x11vnc reads it from. VNC uses the first eight characters.
func liveViewPassword() (password, file string, err error) {
	raw := make([]byte, 4)
	if _, err := rand.Read(raw); err != nil {
		return "", "", err
	}
	password = hex.EncodeToString(raw)
	f, err := os.CreateTemp("", "errata-vnc-")
	if err != nil {
		return "", "", err
	}
	defer f.Close()
	if _, err := f.WriteString(password + "\n"); err != nil {
		os.Remove(f.Name())
		return "", "", err
	}
	return password, f.Name(), nil
}

// liveViewListen is the address the live view listens on: the one address
// its link names when that is an address of this machine, and every address
// when the link names a host that reaches this machine some other way.
func liveViewListen(host string, port int) string {
	ip := net.ParseIP(host)
	if ip == nil {
		return strconv.Itoa(port)
	}
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return strconv.Itoa(port)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.Equal(ip) {
			return net.JoinHostPort(host, strconv.Itoa(port))
		}
	}
	return strconv.Itoa(port)
}

func (p *LocalProvider) Waiting(profile string) []string {
	return p.queueFor(sanitiseProfile(profile, AgentProfile)).queued()
}

func (p *LocalProvider) queueFor(name string) *profileQueue {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.queues == nil {
		p.queues = map[string]*profileQueue{}
	}
	queue, found := p.queues[name]
	if !found {
		queue = newProfileQueue()
		p.queues[name] = queue
	}
	return queue
}

const ProfileFreeWall = 10 * time.Second

var profileLock = []string{
	"SingletonLock", "SingletonSocket", "SingletonCookie", "DevToolsActivePort",
}

func waitProfileFree(dir string, wall time.Duration) error {
	deadline := time.Now().Add(wall)
	for {
		pid, held := lockHolder(dir)
		switch {
		case !held:

			os.Remove(filepath.Join(dir, "DevToolsActivePort"))
			return nil
		case !processAlive(pid):

			clearProfileLock(dir)
			return nil
		case time.Now().After(deadline):
			return fmt.Errorf("the browser profile %s is still held by process %d "+
				"after %s — a second browser cannot open it, and one that tried "+
				"would be handed that one's tabs", dir, pid, wall)
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func lockHolder(dir string) (int, bool) {
	target, err := os.Readlink(filepath.Join(dir, "SingletonLock"))
	if err != nil {
		if _, statErr := os.Lstat(filepath.Join(dir, "SingletonLock")); statErr != nil {
			return 0, false
		}
		return 0, true
	}
	at := strings.LastIndex(target, "-")
	if at < 0 {
		return 0, true
	}
	pid, err := strconv.Atoi(target[at+1:])
	if err != nil || pid <= 0 {
		return 0, true
	}
	return pid, true
}

func processAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

func clearProfileLock(dir string) {
	if strings.TrimSpace(dir) == "" {
		return
	}
	for _, name := range profileLock {
		os.Remove(filepath.Join(dir, name))
	}
}

const StartupNewTab = 5

func startsFresh(dir string) {
	path := filepath.Join(dir, "Default", "Preferences")
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	var all map[string]any
	if json.Unmarshal(raw, &all) != nil {
		return
	}
	profile, _ := all["profile"].(map[string]any)
	if profile == nil {
		profile = map[string]any{}
		all["profile"] = profile
	}
	profile["exit_type"] = "Normal"
	profile["exited_cleanly"] = true
	session, _ := all["session"].(map[string]any)
	if session == nil {
		session = map[string]any{}
		all["session"] = session
	}
	session["restore_on_startup"] = StartupNewTab
	session["startup_urls"] = []any{}
	rewritten, err := json.Marshal(all)
	if err != nil {
		return
	}
	_ = os.WriteFile(path, rewritten, 0o600)
}

var displayTmp = "/tmp"

func displaySocket(n int) string {
	return filepath.Join(displayTmp, ".X11-unix", fmt.Sprintf("X%d", n))
}

func displayLock(n int) string {
	return filepath.Join(displayTmp, fmt.Sprintf(".X%d-lock", n))
}

func displayClaim(n int) string {
	return filepath.Join(displayTmp, fmt.Sprintf(".errata-display-%d", n))
}

func (p *LocalProvider) claimDisplay() (int, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for n := FirstDisplay; n < FirstDisplay+900; n++ {
		if p.displays[n] || !displayFree(n) || !takeClaim(n) {
			continue
		}
		p.displays[n] = true
		return n, nil
	}
	return 0, errors.New("no free X display on this box")
}

func (p *LocalProvider) release(display int) {
	if display <= 0 {
		return
	}
	p.mu.Lock()
	delete(p.displays, display)
	p.mu.Unlock()
	os.Remove(displayClaim(display))
}

func displayFree(n int) bool {
	if answering(displaySocket(n)) {
		return false
	}
	pid, locked := xLockHolder(n)
	return !locked || (pid > 0 && !processAlive(pid))
}

func xLockHolder(n int) (int, bool) {
	raw, err := os.ReadFile(displayLock(n))
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil || pid <= 0 {
		return 0, true
	}
	return pid, true
}

func takeClaim(n int) bool {
	mine, err := os.CreateTemp(displayTmp, ".errata-claim-*")
	if err != nil {
		return false
	}
	defer os.Remove(mine.Name())
	if _, err := fmt.Fprintf(mine, "%d\n", os.Getpid()); err != nil {
		mine.Close()
		return false
	}
	if err := mine.Close(); err != nil {
		return false
	}
	for try := 0; try < 2; try++ {
		if os.Link(mine.Name(), displayClaim(n)) == nil {
			return true
		}
		raw, err := os.ReadFile(displayClaim(n))
		if err != nil {
			return false
		}
		pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
		if err == nil && pid > 0 && processAlive(pid) {
			return false
		}
		if os.Remove(displayClaim(n)) != nil {
			return false
		}
	}
	return false
}

func answering(path string) bool {
	conn, err := net.DialTimeout("unix", path, 300*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func LocalHost() string {
	if host := strings.TrimSpace(os.Getenv(EnvLocalHost)); host != "" {
		return host
	}
	addrs, err := net.InterfaceAddrs()
	if err == nil {
		for _, a := range addrs {
			if n, ok := a.(*net.IPNet); ok && !n.IP.IsLoopback() && n.IP.To4() != nil {
				return n.IP.String()
			}
		}
	}

	return "127.0.0.1"
}

func noVNCDir() string {
	if dir := strings.TrimSpace(os.Getenv(EnvLocalNoVNC)); dir != "" {
		return dir
	}
	return DefaultNoVNC
}

func ChromiumPath() (string, error) {
	if named := strings.TrimSpace(os.Getenv(EnvLocalChromium)); named != "" {
		if _, err := os.Stat(named); err != nil {
			return "", fmt.Errorf("%s names %s, which is not there", EnvLocalChromium, named)
		}
		return named, nil
	}
	for _, installed := range GoogleChrome {
		if _, err := os.Stat(installed); err == nil {
			return installed, nil
		}
	}
	root := playwrightBrowsersRoot()
	if root == "" {
		return "", errors.New(MissingChromium)
	}

	var found []string
	for _, pattern := range []string{
		filepath.Join(root, "chromium-*", "chrome-linux64", "chrome"),
		filepath.Join(root, "chromium-*", "chrome-linux", "chrome"),
	} {
		matches, _ := filepath.Glob(pattern)
		found = append(found, matches...)
	}
	if len(found) == 0 {
		return "", errors.New(MissingChromium)
	}
	sort.Slice(found, func(i, j int) bool {
		return buildNumber(found[i]) > buildNumber(found[j])
	})
	return found[0], nil
}

// GoogleChrome is where the google-chrome-stable package puts Chrome. It is
// taken before Playwright's Chrome for Testing.
var GoogleChrome = []string{"/opt/google/chrome/chrome"}

const MissingChromium = "no Google Chrome or Playwright Chromium on this box — install " +
	"google-chrome-stable, run `npx playwright install chromium`, or set " + EnvLocalChromium +
	" to the headful chrome binary to use"

func playwrightBrowsersRoot() string {
	if named := strings.TrimSpace(os.Getenv(EnvPlaywrightBrowsers)); named != "" {

		if named == "0" {
			return ""
		}
		return named
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	return filepath.Join(home, ".cache", "ms-playwright")
}

func buildNumber(path string) int {
	for _, part := range strings.Split(path, string(filepath.Separator)) {
		if rest, found := strings.CutPrefix(part, "chromium-"); found {
			n, _ := strconv.Atoi(rest)
			return n
		}
	}
	return 0
}

func screenFor(dir string) (LocalScreen, error) {
	if kept, err := os.ReadFile(filepath.Join(dir, screenFile)); err == nil {
		if screen, ok := parseScreen(string(kept)); ok {
			return screen, nil
		}
	}
	screen := LocalScreens[randomIndex(len(LocalScreens))]
	if err := os.WriteFile(filepath.Join(dir, screenFile),
		[]byte(screen.String()+"\n"), 0o600); err != nil {
		return LocalScreen{}, err
	}
	return screen, nil
}

func parseScreen(text string) (LocalScreen, bool) {
	width, height, found := strings.Cut(strings.TrimSpace(text), "x")
	if !found {
		return LocalScreen{}, false
	}
	w, err := strconv.Atoi(strings.TrimSpace(width))
	if err != nil || w <= 0 {
		return LocalScreen{}, false
	}
	h, err := strconv.Atoi(strings.TrimSpace(height))
	if err != nil || h <= 0 {
		return LocalScreen{}, false
	}
	return LocalScreen{Width: w, Height: h}, true
}

func randomIndex(n int) int {
	var b [2]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 0
	}
	return int(uint16(b[0])<<8|uint16(b[1])) % n
}

func shortID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 16)
	}
	return hex.EncodeToString(b[:])
}

func readDevToolsPort(path string) (int, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	first, _, _ := strings.Cut(string(raw), "\n")
	port, err := strconv.Atoi(strings.TrimSpace(first))
	if err != nil {
		return 0, fmt.Errorf("%s does not start with a port: %w", path, err)
	}
	return port, nil
}

func freePort() (int, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer listener.Close()
	return listener.Addr().(*net.TCPAddr).Port, nil
}

func listening(port int) bool { return listeningAt("127.0.0.1", port) }

func listeningAt(host string, port int) bool {
	conn, err := net.DialTimeout("tcp", net.JoinHostPort(host, strconv.Itoa(port)), 300*time.Millisecond)
	if err != nil {
		return false
	}
	conn.Close()
	return true
}

func waitFor(wall time.Duration, done func() bool) error {
	deadline := time.Now().Add(wall)
	for {
		if done() {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("timed out")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func endProcess(cmd *exec.Cmd, grace time.Duration, gone <-chan struct{}) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	stopped := gone
	if stopped == nil {
		waited := make(chan struct{})
		go func() {
			_, _ = cmd.Process.Wait()
			close(waited)
		}()
		stopped = waited
	}
	select {
	case <-stopped:
	case <-time.After(grace):

		_ = syscall.Kill(-pid, syscall.SIGKILL)
		select {
		case <-stopped:
		case <-time.After(2 * time.Second):
		}
	}
}
