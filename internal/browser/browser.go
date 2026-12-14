package browser

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/mcp"
)

type Session interface {
	Screenshot(ctx context.Context) ([]byte, error)

	CDPURL() string

	LiveViewURL() string

	Close(ctx context.Context) error
}

// PageShooter captures the whole page, the part below the screen as well as
// the part on it.
type PageShooter interface {
	PageShot(ctx context.Context) ([]byte, error)
}

// PageShotTallest is the most CSS pixels of a page's height a whole-page
// capture holds; Chrome refuses captures much taller than this.
const PageShotTallest = 12000

type Toolbox interface {
	Tools(ctx context.Context) ([]mcp.Tool, error)

	Call(ctx context.Context, name string, args map[string]any) (mcp.CallResult, error)

	Close() error
}

type Detailed interface {
	Details() map[string]any
}

func Details(session Session) map[string]any {
	if detailed, ok := session.(Detailed); ok {
		return detailed.Details()
	}
	return nil
}

type Queued interface {
	Waited() (string, time.Duration)
}

func Waited(session Session) (string, time.Duration) {
	if queued, ok := session.(Queued); ok {
		return queued.Waited()
	}
	return "", 0
}

const AgentProfile = "agent"

type Provider interface {
	ID() string

	Open(ctx context.Context, profile string) (Session, error)

	Tools(ctx context.Context, session Session) (Toolbox, error)

	Reattach(ctx context.Context, sessionID string) (Session, error)
}

const (
	EnvBrowser = "ERRATA_AGENT_BROWSER"

	EnvKernelKey = "KERNEL_API_KEY"

	EnvKeepSeconds = "ERRATA_AGENT_BROWSER_KEEP_SECONDS"
)

const DefaultKeepSeconds = 1800

func KeepSeconds() int {
	if raw := strings.TrimSpace(os.Getenv(EnvKeepSeconds)); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	return DefaultKeepSeconds
}

func KeepWindow() time.Duration { return time.Duration(KeepSeconds()) * time.Second }

func Window(d time.Duration) string {
	switch {
	case d >= 2*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	case d >= time.Hour:
		return fmt.Sprintf("%d hour %d minutes", int(d.Hours()),
			int(d.Minutes())%60)
	case d >= 2*time.Minute:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d >= time.Minute:
		return "1 minute"
	default:
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	}
}

var ErrBrowser = errors.New("browser")

func FromEnv() (Provider, error) {
	asked := strings.ToLower(strings.TrimSpace(os.Getenv(EnvBrowser)))
	switch asked {
	case "", "fake":
		return NewFake(), nil
	case "local":
		return SharedLocal(), nil
	case "kernel":
		if strings.TrimSpace(os.Getenv(EnvKernelKey)) == "" {
			return nil, fmt.Errorf(
				"%w: %s=kernel but %s is empty — source .env (scripts/serve.sh does) or set %s=fake",
				ErrBrowser, EnvBrowser, EnvKernelKey, EnvBrowser)
		}
		kernel, err := NewKernel()
		if err != nil {
			return nil, fmt.Errorf("%w: %s=kernel: %w", ErrBrowser, EnvBrowser, err)
		}
		return kernel, nil
	}
	return nil, fmt.Errorf("%w: %s=%q is not local, kernel or fake",
		ErrBrowser, EnvBrowser, asked)
}

var OnePixelPNG = mustDecode(
	"iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNkYPhfDwAChwGA60e6kgAAAABJRU5ErkJggg==")

var OnePagePDF = []byte("%PDF-1.4\n" +
	"1 0 obj<</Type/Catalog/Pages 2 0 R>>endobj\n" +
	"2 0 obj<</Type/Pages/Kids[3 0 R]/Count 1>>endobj\n" +
	"3 0 obj<</Type/Page/Parent 2 0 R/MediaBox[0 0 612 792]>>endobj\n" +
	"trailer<</Root 1 0 R/Size 4>>\n%%EOF\n")

func mustDecode(b64 string) []byte {
	raw, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		panic("browser: " + err.Error())
	}
	return raw
}
