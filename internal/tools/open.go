package tools

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"errata-agent/internal/files"
	"errata-agent/internal/mcp"
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

const EventPageOpened = "page.opened"

const (
	OpenTimeout = 10 * time.Second

	OpenMaxBytes = 4 << 20

	OpenHeadChars = 3000

	OpenMaxRedirects = 10
)

const OpenAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 " +
	"(KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"

type Page struct {
	URL      string
	FinalURL string
	Status   int
	Kind     string
	Title    string
	Text     string
	Pages    int

	Capped bool

	Line string

	Reason string
}

func (p Page) Readable() bool {
	switch p.Kind {
	case PageText, PageHTML, PagePDF, PageBlocked, PageSignin, PageScript:
		return true
	}
	return false
}

func OpenPage(ctx context.Context, client *http.Client, address string) Page {
	asked := strings.TrimSpace(address)
	target, reason, err := openable(asked)
	if err != nil {
		return Page{URL: asked, Kind: PageError, Reason: reason,
			Line: fmt.Sprintf("%q is not an address this tool can open: %s", asked, err)}
	}
	page := Page{URL: target, FinalURL: target}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		page.Kind, page.Reason = PageError, schema.ReasonProviderError
		page.Line = "the page could not be asked for: " + err.Error()
		return page
	}

	request.Header.Set("User-Agent", OpenAgent)
	request.Header.Set("Accept", "text/html,application/xhtml+xml,text/plain;q=0.9,*/*;q=0.8")
	request.Header.Set("Accept-Language", "en-US,en;q=0.9")

	response, err := openClient(client).Do(request)
	if err != nil {
		page.Kind, page.Reason = PageError, schema.ReasonProviderError
		page.Line = fmt.Sprintf("the page at %s could not be reached: %s",
			target, oneLine(err.Error()))
		if timedOut(err) {
			page.Line = fmt.Sprintf("the page at %s did not answer within %s",
				target, OpenTimeout)
		}
		return page
	}
	defer func() { _ = response.Body.Close() }()
	if response.Request != nil && response.Request.URL != nil {
		page.FinalURL = response.Request.URL.String()
	}
	page.Status = response.StatusCode
	body, err := io.ReadAll(io.LimitReader(response.Body, OpenMaxBytes+1))
	if err != nil && len(body) == 0 {
		page.Kind, page.Reason = PageError, schema.ReasonProviderError
		page.Line = fmt.Sprintf("the page at %s stopped part way: %s",
			page.FinalURL, oneLine(err.Error()))
		if timedOut(err) {
			page.Line = fmt.Sprintf("the page at %s did not answer within %s",
				page.FinalURL, OpenTimeout)
		}
		return page
	}
	if len(body) > OpenMaxBytes {
		body, page.Capped = body[:OpenMaxBytes], true
	}
	readPage(ctx, &page, response.Header.Get("Content-Type"), string(body))
	return page
}

func readPage(ctx context.Context, page *Page, contentType, body string) {
	switch {
	case page.Status == http.StatusForbidden || page.Status == http.StatusTooManyRequests:
		page.Kind, page.Reason = PageBlocked, schema.ReasonProviderError
		page.Line = fmt.Sprintf("the site answered HTTP %d %s at %s",
			page.Status, http.StatusText(page.Status), page.FinalURL)
		if said := saidBriefly(text(contentType, body)); said != "" {
			page.Line += ", and said: " + said
		}
		return
	case page.Status >= 400:
		page.Kind, page.Reason = PageError, schema.ReasonProviderError
		page.Line = fmt.Sprintf("the site answered HTTP %d %s and no page at %s",
			page.Status, http.StatusText(page.Status), page.FinalURL)
		return
	}
	kind := mediaType(contentType, body)
	switch {
	// A site may send a PDF as application/octet-stream or with no type at all.
	case kind == "application/pdf" || strings.HasPrefix(body, "%PDF-"):
		readPDF(ctx, page, body)
		return
	case kind == "text/html" || kind == "application/xhtml+xml":
	case strings.HasPrefix(kind, "text/") || strings.Contains(kind, "json"):
		page.Kind, page.Text = PageText, strings.TrimSpace(body)
		return
	default:
		page.Kind, page.Reason = PageError, ReasonNotText
		page.Line = fmt.Sprintf("the page at %s came back as %s, which this tool does "+
			"not read as text", page.FinalURL, kind)
		return
	}
	title, text := HTMLText(body, page.FinalURL)
	page.Title, page.Text = title, text

	switch marker := refusesTheReader(body, text); {
	case marker != "":
		page.Kind = PageBlocked
		page.Line = fmt.Sprintf("the body at %s is a check on who is reading: %q is in "+
			"what came back", page.FinalURL, marker)
		if said := saidBriefly(text); said != "" {
			page.Line += ", and it says: " + said
		}
	case asksForAPassword(body, text):
		page.Kind = PageSignin
		page.Line = fmt.Sprintf("the body at %s asks for a password", page.FinalURL)
	case drawsItself(body, text):
		page.Kind = PageScript
		page.Line = fmt.Sprintf("the body at %s carries almost no text: it draws itself "+
			"with scripts", page.FinalURL)
	default:
		page.Kind = PageHTML
	}

	if page.Kind != PageHTML && strings.TrimSpace(page.Text) == "" {
		page.Reason = ReasonEmptyAnswer
	}
}

// readPDF reads the text layer of a PDF on this machine. A PDF cut at
// OpenMaxBytes is not read: the table that locates its pages is at the end.
func readPDF(ctx context.Context, page *Page, body string) {
	page.Kind = PagePDF
	if page.Capped {
		page.Capped, page.Reason = false, ReasonTooLarge
		page.Line = fmt.Sprintf("the PDF at %s is larger than the %d-megabyte read limit, "+
			"so it was not read", page.FinalURL, OpenMaxBytes>>20)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, OpenTimeout)
	defer cancel()
	reading := files.PDFText(ctx, []byte(body))
	page.Pages, page.Title = reading.Pages, reading.Title
	if reading.Status != files.StatusPDF {
		page.Reason = ReasonNotText
		page.Line = fmt.Sprintf("the PDF at %s could not be read: %s", page.FinalURL,
			oneLine(reading.Detail))
		return
	}
	text := strings.TrimSpace(strings.ReplaceAll(reading.Text, "\f", "\n\n"))
	if text == "" {
		page.Reason = ReasonEmptyAnswer
		page.Line = fmt.Sprintf("the PDF at %s has %s and no text layer: pdftotext "+
			"found no words in it", page.FinalURL, pagesOf(page.Pages))
		return
	}
	if len(text) > OpenMaxBytes {
		cut := OpenMaxBytes
		for cut > 0 && !utf8.RuneStart(text[cut]) {
			cut--
		}
		text, page.Capped = text[:cut], true
	}
	page.Text = text
}

func pagesOf(n int) string {
	if n == 1 {
		return "1 page"
	}
	return fmt.Sprintf("%d pages", n)
}

const SaidChars = 200

func saidBriefly(text string) string {
	said := oneLine(strings.TrimSpace(text))
	if said == "" {
		return ""
	}
	if runes := []rune(said); len(runes) > SaidChars {
		said = string(runes[:SaidChars-1]) + "…"
	}
	return strconv.Quote(said)
}

func text(contentType, body string) string {
	switch kind := mediaType(contentType, body); {
	case kind == "text/html" || kind == "application/xhtml+xml":
		_, said := HTMLText(body, "")
		return said
	case strings.HasPrefix(kind, "text/"):
		return body
	}
	return ""
}

func mediaType(contentType, body string) string {
	if kind, _, err := mime.ParseMediaType(contentType); err == nil && kind != "" {
		return strings.ToLower(kind)
	}
	if strings.HasPrefix(strings.TrimSpace(body), "<") {
		return "text/html"
	}
	return "text/plain"
}

func openable(address string) (string, string, error) {
	if address == "" {
		return "", schema.ReasonNothingGiven, errors.New("it is empty")
	}
	if !strings.Contains(address, "://") {
		address = "https://" + address
	}
	parsed, err := url.Parse(address)
	if err != nil {
		return "", ReasonNotPublicWeb, errors.New(oneLine(err.Error()))
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
	default:
		return "", ReasonNotPublicWeb, fmt.Errorf("%s is not the public web", parsed.Scheme)
	}
	if parsed.Host == "" {
		return "", ReasonNoSiteNamed, errors.New("it names no site")
	}
	parsed.User = nil
	return DocumentAsText(parsed.String()), "", nil
}

func openClient(client *http.Client) *http.Client {
	if client != nil {
		return client
	}
	return &http.Client{
		Timeout:   OpenTimeout,
		Jar:       nil,
		Transport: openTransport(),
		CheckRedirect: func(request *http.Request, via []*http.Request) error {
			if len(via) >= OpenMaxRedirects {
				return fmt.Errorf("it redirected more than %d times", OpenMaxRedirects)
			}

			request.Header.Del("Cookie")
			request.Header.Del("Authorization")
			return nil
		},
	}
}

// EnvOpenPrivate lets open reach loopback and private addresses. A trial
// server sets it, because its test site is on this machine.
const EnvOpenPrivate = "ERRATA_AGENT_TRIAL"

// openTransport dials public addresses only, on the first request and on
// every redirect, so a page cannot send open to this machine or its network.
func openTransport() http.RoundTripper {
	dialer := &net.Dialer{Timeout: 15 * time.Second}
	// Behind a proxy the dial is to the proxy, which makes the request.
	probe, _ := http.NewRequest(http.MethodGet, "https://example.com/", nil)
	proxy, _ := http.ProxyFromEnvironment(probe)
	if strings.TrimSpace(os.Getenv(EnvOpenPrivate)) != "1" && proxy == nil {
		dialer.Control = mcp.PublicOnly
	}
	return &http.Transport{
		Proxy: http.ProxyFromEnvironment, DialContext: dialer.DialContext,
		TLSHandshakeTimeout: 10 * time.Second, ResponseHeaderTimeout: OpenTimeout,
		MaxIdleConns: 8, IdleConnTimeout: time.Minute,
	}
}

func timedOut(err error) bool {
	var timeout net.Error
	return errors.Is(err, context.DeadlineExceeded) ||
		(errors.As(err, &timeout) && timeout.Timeout())
}

const (
	ReasonNotPublicWeb = "not_public_web"

	ReasonNoSiteNamed = "no_site_named"

	ReasonNotText = "not_text"

	ReasonEmptyAnswer = "empty_answer"

	ReasonTooLarge = "too_large"
)

func (s *Set) open(ctx context.Context, address string) (string, error) {
	if strings.TrimSpace(address) == "" {
		return schema.Answer(schema.OpenResult{
			Status: schema.StatusRefused, Reason: schema.ReasonNothingGiven}), nil
	}
	page := OpenPage(ctx, s.HTTP, address)
	artifact := store.Artifact{}
	if page.Readable() && page.Text != "" {
		meta := map[string]any{
			"url": page.FinalURL, "openedKind": page.Kind, "status": page.Status,
		}
		if page.Pages > 0 {
			meta["pages"] = page.Pages
		}
		written, err := s.Store.AddArtifact(store.ArtifactInput{
			TaskID: s.TaskID, EntryID: s.Store.EntryUnder(s.TaskID),
			StepID: s.StepID, Kind: store.KindSource,
			Title: pageTitle(page), Body: page.Text,
			Meta: store.WithSources(meta, []store.Source{{
				URL: page.FinalURL, Retrieved: time.Now().UTC().Format(time.RFC3339),
			}}),
		})
		if err != nil {
			return "", err
		}
		artifact = written
	}
	answer := OpenAnswer(page, artifact)

	recorded := answer
	recorded.Text = ""
	_ = s.Store.Append(EventPageOpened, store.EventIDs{
		TaskID: s.TaskID, StepID: s.StepID, ArtifactID: artifact.ID,
	}, recorded)
	return schema.Answer(answer), nil
}

func pageTitle(page Page) string {
	if title := collapse(page.Title); title != "" {
		return title
	}
	return page.FinalURL
}

func OpenAnswer(page Page, artifact store.Artifact) schema.OpenResult {
	out := schema.OpenResult{
		Status: schema.StatusOK, URL: page.FinalURL, Kind: page.Kind, HTTP: page.Status,
		Pages: page.Pages, Capped: page.Capped,
	}
	if page.FinalURL != page.URL {
		out.Asked = page.URL
	}
	switch {
	case page.Line != "" && page.Text == "":
		out.Status, out.Reason, out.Detail = statusOf(page.Reason), page.Reason, page.Line
		return out
	case page.Text == "":
		out.Status, out.Reason = schema.StatusRefused, ReasonEmptyAnswer
		return out
	}

	out.Detail = page.Line
	whole := []rune(page.Text)
	head := whole
	if len(head) > OpenHeadChars {
		head = head[:OpenHeadChars]
		out.Status = schema.StatusCut
	}
	out.Artifact, out.Title = artifact.ID, pageTitle(page)
	out.Chars, out.Shown, out.Text = len(whole), len(head), string(head)
	return out
}

func statusOf(reason string) string {
	if reason == schema.ReasonProviderError {
		return schema.StatusError
	}
	return schema.StatusRefused
}
