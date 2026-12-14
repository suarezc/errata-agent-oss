package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

type StreamEventType string

const (
	EventText StreamEventType = "text"

	EventStatus StreamEventType = "status"

	EventWarning StreamEventType = "warning"

	// EventCall announces a function call item by name before its arguments stream.
	EventCall StreamEventType = "call"
)

type StreamEvent struct {
	Type    StreamEventType
	Text    string
	Message string
	Name    string
}

func TextEvent(text string) StreamEvent {
	return StreamEvent{Type: EventText, Text: text}
}

func CallEvent(name string) StreamEvent {
	return StreamEvent{Type: EventCall, Name: name}
}

type ModelInput struct {
	System string
	User   string

	Items []Item

	Tools []ToolDef

	ToolChoice string

	ParallelToolCalls *bool

	ImageBase64 string
	ImageMIME   string

	WebSearch bool
	// WebDomains limits the hosted web search to these domains and their
	// subdomains. Empty searches the whole web.
	WebDomains []string

	Effort string

	ServiceTier string

	CacheBoundary int
}

type Usage struct {
	InputTokens     int
	OutputTokens    int
	CacheReadTokens int
}

func (u *Usage) Tokens() int64 {
	if u == nil {
		return 0
	}
	return int64(u.InputTokens) + int64(u.OutputTokens)
}

type ModelOutput struct {
	Text string

	hold <-chan struct{}

	unannounced bool

	Calls []FunctionCall

	Carry []json.RawMessage

	Reasoning []string

	Provider string

	Model string

	Searches []Search

	Usage      *Usage
	StopReason string
	DurationMs int64

	// FirstOutputAt is when the first output item or delta of the stream arrived. It is zero when the provider did not stream.
	FirstOutputAt time.Time

	Params map[string]any
}

type Search struct {
	ID string

	// StartedAt is when the first stream event for this call arrived, and DoneAt is when the event that finished it arrived.
	// A call that only the final response names has both set to when that response arrived.
	StartedAt time.Time
	DoneAt    time.Time

	Action string

	Query   string
	Queries []string
	URL     string

	Cited []Citation

	Retrieved []string
	Results   []SearchResult
}

type Citation struct {
	URL   string
	Title string
}

type SearchResult struct {
	Title   string
	URL     string
	Snippet string
}

func (s Search) CitedURLs() []string {
	urls := make([]string, 0, len(s.Cited))
	for _, cited := range s.Cited {
		urls = append(urls, cited.URL)
	}
	return urls
}

type Provider interface {
	ID() string
	Complete(ctx context.Context, input ModelInput, model string, onStream func(StreamEvent)) (ModelOutput, error)

	ListModels(ctx context.Context) ([]string, error)
}

type HostedSearcher interface {
	HostedSearch() bool
}

func HasWebSearch(p Provider) bool {
	hosted, ok := p.(HostedSearcher)
	return ok && hosted.HostedSearch()
}

// DomainFilterer is a provider whose hosted search takes a domain list.
// DomainFilter returns why it cannot take one, or nil.
type DomainFilterer interface {
	DomainFilter() error
}

// DomainFilter returns why the provider's hosted search takes no domain list, or nil.
func DomainFilter(p Provider) error {
	if f, ok := p.(DomainFilterer); ok {
		return f.DomainFilter()
	}
	return fmt.Errorf("the %s provider's hosted search takes no domain list", p.ID())
}

func ErrNoWebSearch(provider string) error {
	return fmt.Errorf("web search is not available on this provider (%s) — "+
		"read a page with `open` or the browser instead, or sign in with "+
		"`errata-agent login` to search on the owner's Codex plan", provider)
}

const OnePixelPNGBase64 = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk" +
	"YPhfDwAChwGA60e6kgAAAABJRU5ErkJggg=="

type Rejecter interface {
	Rejected() bool
}

func IsRejected(err error) bool {
	var r Rejecter
	return errors.As(err, &r) && r.Rejected()
}
