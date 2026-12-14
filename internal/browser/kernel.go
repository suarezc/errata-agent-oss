package browser

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	kernel "github.com/kernel/kernel-go-sdk"
	"github.com/kernel/kernel-go-sdk/shared"
)

const EnvKernelHeadless = "ERRATA_AGENT_KERNEL_HEADLESS"

const EnvKernelStealth = "ERRATA_AGENT_KERNEL_STEALTH"

func stealthOn() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(EnvKernelStealth))) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

type KernelProvider struct {
	client kernel.Client

	Headless bool

	Stealth bool

	mu    sync.Mutex
	gates map[string]*profileGate

	saves map[string]*sync.Mutex
}

type profileGate struct {
	sync.Mutex
	made bool
}

func NewKernel() (*KernelProvider, error) {
	if strings.TrimSpace(os.Getenv(EnvKernelKey)) == "" {
		return nil, fmt.Errorf("no Kernel key — set %s to browse for real", EnvKernelKey)
	}
	return &KernelProvider{
		client:   kernel.NewClient(),
		Headless: os.Getenv(EnvKernelHeadless) == "1",
		Stealth:  stealthOn(),
	}, nil
}

func (p *KernelProvider) ID() string { return "kernel" }

func (p *KernelProvider) Open(ctx context.Context, profile string) (Session, error) {
	params := kernel.BrowserNewParams{
		Headless:       kernel.Bool(p.Headless),
		Stealth:        kernel.Bool(p.Stealth),
		TimeoutSeconds: kernel.Int(int64(KeepSeconds())),
	}
	if name := sanitiseProfile(profile, AgentProfile); name != "" {

		params.Profile = shared.BrowserProfileParam{
			Name: kernel.String(name), SaveChanges: kernel.Bool(true),
		}
	}
	created, err := p.client.Browsers.New(ctx, params)
	if err != nil && params.Profile.Name.Valid() && strings.Contains(err.Error(), "profile not found") {

		if createErr := p.ensureProfile(ctx, params.Profile.Name.Value); createErr != nil {
			return nil, fmt.Errorf("kernel would not create profile %q: %w",
				params.Profile.Name.Value, createErr)
		}
		created, err = p.client.Browsers.New(ctx, params)
	}
	if err != nil {
		return nil, fmt.Errorf("kernel would not open a browser: %w", err)
	}
	session := &KernelSession{
		client:    &p.client,
		sessionID: created.SessionID,
		liveView:  created.BrowserLiveViewURL,
		cdpWsURL:  created.CdpWsURL,
	}
	if params.Profile.Name.Valid() {
		session.profile = params.Profile.Name.Value
		session.saveLock = p.saveLockFor(session.profile)
	}
	return session, nil
}

func (p *KernelProvider) saveLockFor(name string) *sync.Mutex {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.saves == nil {
		p.saves = map[string]*sync.Mutex{}
	}
	lock, found := p.saves[name]
	if !found {
		lock = &sync.Mutex{}
		p.saves[name] = lock
	}
	return lock
}

func (p *KernelProvider) ensureProfile(ctx context.Context, name string) error {
	gate := p.gateFor(name)
	gate.Lock()
	defer gate.Unlock()
	if gate.made {

		return nil
	}
	_, err := p.client.Profiles.New(ctx, kernel.ProfileNewParams{Name: kernel.String(name)})
	if err != nil && !conflict(err) {
		return err
	}
	gate.made = true
	return nil
}

func (p *KernelProvider) gateFor(name string) *profileGate {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.gates == nil {
		p.gates = map[string]*profileGate{}
	}
	gate, found := p.gates[name]
	if !found {
		gate = &profileGate{}
		p.gates[name] = gate
	}
	return gate
}

func conflict(err error) bool {
	var api *kernel.Error
	return errors.As(err, &api) && api.StatusCode == http.StatusConflict
}

func (p *KernelProvider) Tools(ctx context.Context, session Session) (Toolbox, error) {
	return StartPlaywrightMCP(ctx, session.CDPURL())
}

func (p *KernelProvider) Reattach(ctx context.Context, sessionID string) (Session, error) {
	if strings.TrimSpace(sessionID) == "" {
		return nil, errors.New("no Kernel session id to reattach to")
	}
	got, err := p.client.Browsers.Get(ctx, sessionID, kernel.BrowserGetParams{})
	if err != nil {
		return nil, fmt.Errorf("kernel has no browser %s any more: %w", sessionID, err)
	}
	if !got.DeletedAt.IsZero() {
		return nil, fmt.Errorf("kernel browser %s was deleted at %s",
			sessionID, got.DeletedAt.Format(time.RFC3339))
	}
	if strings.TrimSpace(got.CdpWsURL) == "" {
		return nil, fmt.Errorf("kernel browser %s has no CDP endpoint any more", sessionID)
	}

	return &KernelSession{
		client:    &p.client,
		sessionID: got.SessionID,
		liveView:  got.BrowserLiveViewURL,
		cdpWsURL:  got.CdpWsURL,
		profile:   AgentProfile,
		saveLock:  p.saveLockFor(AgentProfile),
	}, nil
}

type KernelSession struct {
	client    *kernel.Client
	sessionID string
	liveView  string
	cdpWsURL  string

	profile  string
	saveLock *sync.Mutex
}

func (s *KernelSession) Profile() string { return s.profile }

func (s *KernelSession) SessionID() string { return s.sessionID }

func (s *KernelSession) CDPURL() string { return s.cdpWsURL }

func (s *KernelSession) LiveViewURL() string { return s.liveView }

func (s *KernelSession) Screenshot(ctx context.Context) ([]byte, error) {
	res, err := s.client.Browsers.Computer.CaptureScreenshot(ctx, s.sessionID,
		kernel.BrowserComputerCaptureScreenshotParams{})
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	png, err := io.ReadAll(res.Body)
	if err != nil {
		return nil, err
	}
	if len(png) == 0 {
		return nil, errors.New("kernel answered the screenshot with no bytes")
	}
	return png, nil
}

func (s *KernelSession) PageShot(ctx context.Context) ([]byte, error) {
	const code = `const shot = await page.screenshot({ type: 'png', fullPage: true }); ` +
		`return shot.toString('base64');`
	text, err := s.Execute(ctx, code)
	if err != nil {
		return nil, err
	}
	png, err := base64.StdEncoding.DecodeString(strings.TrimSpace(text))
	if err != nil {
		return nil, fmt.Errorf("kernel's page capture did not come back as base64: %w", err)
	}
	if len(png) == 0 {
		return nil, errors.New("kernel answered the page capture with no bytes")
	}
	return png, nil
}

func (s *KernelSession) Execute(ctx context.Context, code string) (string, error) {
	res, err := s.client.Browsers.Playwright.Execute(ctx, s.sessionID,
		kernel.BrowserPlaywrightExecuteParams{Code: code})
	if err != nil {
		return "", err
	}
	if res == nil {
		return "", errors.New("kernel answered the execution with nothing")
	}
	if !res.Success {
		reason := strings.TrimSpace(res.Error)
		if reason == "" {
			reason = strings.TrimSpace(res.Stderr)
		}
		if reason == "" {
			reason = "kernel refused the execution and did not say why"
		}
		return "", errors.New(reason)
	}
	if text, ok := res.Result.(string); ok {
		return text, nil
	}
	if res.Result == nil {
		return "", nil
	}
	return fmt.Sprint(res.Result), nil
}

func (s *KernelSession) Print(ctx context.Context, html string) ([]byte, error) {
	body, err := json.Marshal(html)
	if err != nil {
		return nil, err
	}
	code := fmt.Sprintf(`await page.setContent(%s, { waitUntil: 'load' }); `+
		`const printed = await page.pdf({ printBackground: true, `+
		`width: '%gin', height: '%gin', preferCSSPageSize: true }); `+
		`return printed.toString('base64');`,
		body, PaperWidthInches, PaperHeightInches)
	answer, err := s.Execute(ctx, code)
	if err != nil {
		return nil, err
	}
	pdf, err := base64.StdEncoding.DecodeString(strings.TrimSpace(answer))
	if err != nil {
		return nil, fmt.Errorf("the print did not come back as base64: %w", err)
	}
	if len(pdf) == 0 {
		return nil, errors.New("kernel answered the print with no bytes")
	}
	return pdf, nil
}

func (s *KernelSession) Close(ctx context.Context) error {
	if s.saveLock != nil {
		s.saveLock.Lock()
		defer s.saveLock.Unlock()
	}
	return s.client.Browsers.DeleteByID(ctx, s.sessionID)
}
