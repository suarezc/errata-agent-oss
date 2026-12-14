package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

const EnvBraveKey = "BRAVE_API_KEY"

func ConfiguredIndex() WebSearcher {
	if key := strings.TrimSpace(os.Getenv(EnvBraveKey)); key != "" {
		return BraveWeb{Key: key}
	}
	return nil
}

const BraveEndpoint = "https://api.search.brave.com/res/v1/web/search"

const braveCount = 8

const braveTimeout = 20 * time.Second

const braveBodyChars = 200

type BraveWeb struct {
	Key string

	HTTP *http.Client

	Endpoint string
}

type braveAnswer struct {
	Web         braveSection `json:"web"`
	News        braveSection `json:"news"`
	Videos      braveSection `json:"videos"`
	FAQ         braveSection `json:"faq"`
	Discussions braveSection `json:"discussions"`
	Locations   braveSection `json:"locations"`
	Infobox     braveSection `json:"infobox"`
}

type braveSection struct {
	Results []braveHit `json:"results"`
}

type braveHit struct {
	Title       string `json:"title"`
	URL         string `json:"url"`
	Description string `json:"description"`
	LongDesc    string `json:"long_desc"`
	Question    string `json:"question"`
	Answer      string `json:"answer"`
	PageAge     string `json:"page_age"`
	Age         string `json:"age"`
}

type braveNamed struct {
	Name    string
	Results []braveHit
}

func (a braveAnswer) sections() []braveNamed {
	return []braveNamed{
		{"web", a.Web.Results},
		{"news", a.News.Results},
		{"videos", a.Videos.Results},
		{"faq", a.FAQ.Results},
		{"discussions", a.Discussions.Results},
		{"locations", a.Locations.Results},
		{"infobox", a.Infobox.Results},
	}
}

func (h braveHit) hit(section string) (WebResult, bool) {
	address := Untracked(braveText(h.URL))
	if address == "" {

		return WebResult{}, false
	}
	title, excerpt := braveText(h.Title), braveText(h.Description)
	if title == "" {
		title = braveText(h.Question)
	}
	if excerpt == "" {
		excerpt = braveText(h.Answer)
	}
	if excerpt == "" {
		excerpt = braveText(h.LongDesc)
	}
	if section != "web" {
		excerpt = strings.TrimSpace("[" + section + "] " + excerpt)
	}
	published := braveDate(h.PageAge)
	if published == "" {
		published = braveDate(h.Age)
	}
	return WebResult{
		URL: address, Site: webSite(address), Title: title,
		Published: published, Excerpt: excerpt,
	}, true
}

func (BraveWeb) Name() string { return "brave" }

func (b BraveWeb) Search(ctx context.Context, query string) (string, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return "", errEmptyQuery
	}
	endpoint := b.Endpoint
	if endpoint == "" {
		endpoint = BraveEndpoint
	}
	target, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	params := target.Query()
	params.Set("q", q)
	params.Set("count", strconv.Itoa(braveCount))
	target.RawQuery = params.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Subscription-Token", b.Key)

	client := b.HTTP
	if client == nil {
		client = &http.Client{Timeout: braveTimeout}
	}
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", braveRefused(resp.StatusCode, body)
	}
	var raw braveAnswer
	if err := json.Unmarshal(body, &raw); err != nil {
		return "", fmt.Errorf("the web search could not read Brave's answer: %w", err)
	}
	answer := WebAnswer{Query: q, Results: make([]WebResult, 0, braveCount)}
	dropped := 0
	for _, section := range raw.sections() {

		for i, result := range section.Results {
			if section.Name == "web" && i >= braveCount {
				break
			}
			hit, ok := result.hit(section.Name)
			if !ok {
				dropped++
				continue
			}
			answer.Results = append(answer.Results, hit)
		}
	}
	if dropped > 0 {
		answer.Note = fmt.Sprintf(
			"[%d result%s the search sent had no address and could not be listed]",
			dropped, plural(dropped))
	}
	if len(answer.Results) == 0 {
		return "", errNothingBack
	}
	rows, err := json.Marshal(answer)
	if err != nil {
		return "", err
	}
	return string(rows), nil
}

func braveDate(age string) string {
	age = strings.TrimSpace(age)
	if len(age) < len("2006-01-02") {
		return ""
	}
	day := age[:len("2006-01-02")]
	if _, err := time.Parse("2006-01-02", day); err != nil {
		return ""
	}
	return day
}

func braveText(s string) string {
	s = strings.ReplaceAll(s, "<strong>", "")
	s = strings.ReplaceAll(s, "</strong>", "")
	s = strings.Join(strings.Fields(s), " ")
	return strings.TrimSpace(s)
}

func braveRefused(status int, body []byte) error {
	extra := ""
	if status == http.StatusTooManyRequests {
		extra = " — Brave's rate limit, one request a second on the free plan"
	}
	return refusedBy("brave", "Brave", status, body, braveBodyChars, extra)
}
