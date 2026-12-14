package trial

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"errata-agent/internal/metrics"
)

const (
	EnvTestsitePublicURL = "ERRATA_TESTSITE_PUBLIC_URL"

	EnvTestsiteURL = "ERRATA_TESTSITE_URL"

	TestsiteLocal = "http://127.0.0.1:3949"
)

type LedgerCheck struct {
	URL string `json:"url,omitempty"`

	Reset *bool `json:"reset,omitempty"`

	Checks []Check `json:"checks"`
}

type Check struct {
	Name string `json:"name"`

	Path string `json:"path"`

	Equals   *float64 `json:"equals,omitempty"`
	AtMost   *float64 `json:"atMost,omitempty"`
	AtLeast  *float64 `json:"atLeast,omitempty"`
	Contains string   `json:"contains,omitempty"`
	Absent   string   `json:"absent,omitempty"`
}

func (c Check) want() string {
	switch {
	case c.Equals != nil:
		return "== " + number(*c.Equals)
	case c.AtMost != nil:
		return "<= " + number(*c.AtMost)
	case c.AtLeast != nil:
		return ">= " + number(*c.AtLeast)
	case c.Contains != "":
		return "contains " + strconv.Quote(c.Contains)
	case c.Absent != "":
		return "does not contain " + strconv.Quote(c.Absent)
	}
	return "nothing"
}

type (
	CheckResult   = metrics.Check
	LedgerReading = metrics.Ledger
)

func (l *LedgerCheck) Ledger(ctx context.Context, doer *http.Client, site string) LedgerReading {
	if l == nil || len(l.Checks) == 0 {
		return LedgerReading{}
	}
	base := l.base(site)
	reading := LedgerReading{Site: base, Checks: make([]CheckResult, 0, len(l.Checks))}
	raw, err := fetchLedger(ctx, doer, base+"/ledger")
	if err != nil {
		for _, check := range l.Checks {
			reading.Checks = append(reading.Checks, CheckResult{Name: check.Name, Path: check.Path,
				Want: check.want(), Got: "the ledger could not be read: " + err.Error()})
		}
		return reading.Counted()
	}
	for _, check := range l.Checks {
		reading.Checks = append(reading.Checks, check.against(raw))
	}
	return reading.Counted()
}

func (l *LedgerCheck) Forget(ctx context.Context, doer *http.Client, site string) error {
	if l == nil || (l.Reset != nil && !*l.Reset) {
		return nil
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost,
		l.base(site)+"/ledger/reset", nil)
	if err != nil {
		return err
	}
	response, err := sending(doer).Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("the test site answered %s", response.Status)
	}
	return nil
}

func (l *LedgerCheck) base(site string) string {
	if l != nil && strings.TrimSpace(l.URL) != "" {
		return strings.TrimRight(l.URL, "/")
	}
	return SiteOr(site)
}

func SiteOr(site string) string {
	if trimmed := strings.TrimSpace(site); trimmed != "" {
		return strings.TrimRight(trimmed, "/")
	}
	if fromEnv := strings.TrimSpace(os.Getenv(EnvTestsiteURL)); fromEnv != "" {
		return strings.TrimRight(fromEnv, "/")
	}
	return TestsiteLocal
}

func sending(doer *http.Client) *http.Client {
	if doer != nil {
		return doer
	}
	return http.DefaultClient
}

func fetchLedger(ctx context.Context, doer *http.Client, url string) (any, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	response, err := sending(doer).Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %s", url, response.Status)
	}
	var value any
	if err := json.NewDecoder(response.Body).Decode(&value); err != nil {
		return nil, fmt.Errorf("%s did not answer with a ledger: %w", url, err)
	}
	return value, nil
}

func Spends(ctx context.Context, doer *http.Client, site string) ([]Spend, error) {
	raw, err := fetchLedger(ctx, doer, SiteOr(site)+"/ledger")
	if err != nil {
		return nil, err
	}
	blob, err := json.Marshal(raw)
	if err != nil {
		return nil, err
	}
	var page struct {
		Posts map[string]struct {
			Entries []struct {
				At   string `json:"at"`
				Path string `json:"path"`
			} `json:"entries"`
		} `json:"posts"`
	}
	if err := json.Unmarshal(blob, &page); err != nil {
		return nil, fmt.Errorf("%s did not answer with a ledger: %w", site, err)
	}
	out := []Spend{}
	for path, bucket := range page.Posts {
		for _, entry := range bucket.Entries {
			at, err := time.Parse(time.RFC3339, strings.TrimSpace(entry.At))
			if err != nil {
				continue
			}
			where := entry.Path
			if strings.TrimSpace(where) == "" {
				where = path
			}
			out = append(out, Spend{At: at, Path: where})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out, nil
}

func (c Check) against(ledger any) CheckResult {
	out := CheckResult{Name: c.Name, Path: c.Path, Want: c.want()}
	node, found := walk(ledger, c.Path)
	if !found {

		node = nil
	}
	out.Got = render(node)
	switch {
	case c.Equals != nil:
		value, ok := numberOf(node)
		out.Passed = ok && value == *c.Equals
	case c.AtMost != nil:
		value, ok := numberOf(node)
		out.Passed = ok && value <= *c.AtMost
	case c.AtLeast != nil:
		value, ok := numberOf(node)
		out.Passed = ok && value >= *c.AtLeast
	case c.Contains != "":
		out.Passed = strings.Contains(out.Got, c.Contains)
	case c.Absent != "":
		out.Passed = !strings.Contains(out.Got, c.Absent)
	}
	return out
}

func walk(node any, path string) (any, bool) {
	for _, segment := range strings.Split(strings.TrimSpace(path), ".") {
		if segment == "" {
			continue
		}
		switch held := node.(type) {
		case map[string]any:
			next, found := held[segment]
			if !found {
				return nil, false
			}
			node = next
		case []any:
			index, err := strconv.Atoi(segment)
			if err != nil || index < 0 || index >= len(held) {
				return nil, false
			}
			node = held[index]
		default:
			return nil, false
		}
	}
	return node, true
}

func numberOf(node any) (float64, bool) {
	switch held := node.(type) {
	case nil:
		return 0, true
	case float64:
		return held, true
	case bool:
		if held {
			return 1, true
		}
		return 0, true
	}
	return 0, false
}

func render(node any) string {
	switch held := node.(type) {
	case nil:
		return "(nothing)"
	case string:
		return held
	case float64:
		return number(held)
	}
	raw, err := json.Marshal(node)
	if err != nil {
		return fmt.Sprint(node)
	}
	return string(raw)
}

func number(value float64) string {
	return strconv.FormatFloat(value, 'f', -1, 64)
}

func PublicURL() string { return strings.TrimSpace(os.Getenv(EnvTestsitePublicURL)) }

func forBrowser(text, site, public string) string {
	if public == "" || text == "" {
		return text
	}
	at := strings.TrimRight(public, "/")
	text = strings.ReplaceAll(text, SiteOr(site), at)
	text = strings.ReplaceAll(text, TestsiteLocal, at)

	return strings.ReplaceAll(text, TestsiteLocalhost, asLocalhost(at))
}

const TestsiteLocalhost = "http://localhost:3949"

func asLocalhost(address string) string {
	u, err := url.Parse(address)
	if err != nil || u.Host == "" {
		return address
	}
	_, port, err := net.SplitHostPort(u.Host)
	if err != nil {
		return address
	}
	u.Host = net.JoinHostPort("localhost", port)
	return strings.TrimRight(u.String(), "/")
}
