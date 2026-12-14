package tools

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"regexp"
	"strings"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts/schema"
)

// A seat has exactly one web search: the index behind the `web` tool, the provider's
// hosted search in the seat's own request, or none.
const (
	SearchIndex    = "index"
	SearchProvider = "provider"
	SearchNone     = "none"
)

const WebHosted = "hosted"

type Search struct {
	Kind  string
	Index WebSearcher
}

// No tool calls a model to search.
func SeatSearch(index WebSearcher, models *model.Registry, seat model.Seat) Search {
	if index != nil {
		if _, off := index.(Offline); !off {
			return Search{Kind: SearchIndex, Index: index}
		}
	}
	if models.HasWebSearch(seat) {
		return Search{Kind: SearchProvider}
	}
	return Search{Kind: SearchNone}
}

func (s Search) Offers() bool { return s.Kind == SearchIndex }

func (s Search) Hosted() bool { return s.Kind == SearchProvider }

func (s Search) Searcher() WebSearcher {
	if s.Kind == SearchIndex && s.Index != nil {
		return s.Index
	}
	return Offline{}
}

func WebName(s Search) string {
	if s.Kind == SearchIndex && s.Index != nil {
		return s.Index.Name()
	}
	if s.Kind == "" {
		return SearchNone
	}
	return s.Kind
}

type WebResult = schema.WebHit

type WebAnswer struct {
	Query   string      `json:"query"`
	Results []WebResult `json:"results"`
	Note    string      `json:"note,omitempty"`
}

func webSite(address string) string {
	parsed, err := url.Parse(strings.TrimSpace(address))
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(parsed.Hostname(), "www.")
}

var (
	address  = regexp.MustCompile(`https?://[^\s)\]>]+`)
	tracking = regexp.MustCompile(`[?&]utm_[a-z]+=[^&\s)]*`)
)

func Untracked(text string) string {
	return address.ReplaceAllStringFunc(text, func(url string) string {
		url = tracking.ReplaceAllStringFunc(url, func(m string) string {
			if strings.HasPrefix(m, "?") {
				return "?"
			}
			return ""
		})
		url = strings.ReplaceAll(url, "?&", "?")
		return strings.TrimRight(url, "?&")
	})
}

func (s *Set) websearch(ctx context.Context, query string) string {
	if strings.TrimSpace(query) == "" {
		return schema.Answer(schema.WebSearchResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven})
	}
	web := s.Web
	if web == nil {
		web = Offline{}
	}
	found, err := web.Search(ctx, query)
	if refused, down := outage(err); down {
		s.markDown(refused)
	} else if _, off := web.(Offline); !off && (err == nil || errors.Is(err, errNothingBack)) {
		s.markUp(web.Name())
	}
	switch {
	case errors.Is(err, ErrNoWeb):
		return schema.Answer(schema.WebSearchResult{Status: schema.StatusRefused,
			Reason: schema.ReasonWebOffline})
	case errors.Is(err, errEmptyQuery):
		return schema.Answer(schema.WebSearchResult{Status: schema.StatusRefused,
			Reason: schema.ReasonNothingGiven})
	case err != nil:
		return schema.Answer(schema.WebSearchResult{Status: schema.StatusError,
			Reason: schema.ReasonProviderError, Query: query, Detail: err.Error()})
	}
	out := schema.WebSearchResult{Status: schema.StatusOK, Query: strings.TrimSpace(query)}
	var answer WebAnswer
	if json.Unmarshal([]byte(found), &answer) != nil {
		out.Text = found
		return schema.Answer(out)
	}
	out.Results = answer.Results

	out.Text = answer.Note
	return schema.Answer(out)
}
