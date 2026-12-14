package model

import "strings"

type Rate struct {
	In     float64 `json:"in"`
	Cached float64 `json:"cached"`
	Out    float64 `json:"out"`
}

// rates are dollars per million tokens at the standard tier, from
// developers.openai.com/api/docs/pricing and its model pages.
var rates = map[string]Rate{
	"gpt-5.6-sol":        {In: 4, Cached: 0.40, Out: 20},
	"gpt-5.6-terra":      {In: 2, Cached: 0.20, Out: 12},
	"gpt-5.6-luna":       {In: 0.20, Cached: 0.02, Out: 1.20},
	"gpt-5.1-codex-mini": {In: 0.25, Cached: 0.025, Out: 2},

	// Haiku 5.5 is the tier for prompts up to 100k tokens; longer prompts bill higher.
	"claude-haiku-5-5":  {In: 0.10, Cached: 0.01, Out: 0.50},
	"claude-sonnet-5-5": {In: 2, Cached: 0.10, Out: 10},
	"claude-opus-5-5":   {In: 4, Cached: 0.20, Out: 20},
}

func RateFor(name string) Rate {
	rate, _ := RateNamed(name)
	return rate
}

func RateNamed(name string) (Rate, string) {
	if rate, found := rates[name]; found {
		return rate, name
	}
	if strings.HasPrefix(name, "claude-") {
		for _, line := range []string{"haiku", "sonnet"} {
			if strings.Contains(name, line) {
				return rates["claude-"+line+"-5-5"], "claude-" + line + "-5-5"
			}
		}
		return rates["claude-opus-5-5"], "claude-opus-5-5"
	}
	if strings.Contains(name, "sol") {
		return rates["gpt-5.6-sol"], "gpt-5.6-sol"
	}
	return rates["gpt-5.6-terra"], "gpt-5.6-terra"
}

func Cost(rate Rate, input, cached, output int) float64 {
	uncached := input - cached
	if uncached < 0 {
		uncached = 0
	}
	return (float64(uncached)*rate.In +
		float64(cached)*rate.Cached +
		float64(output)*rate.Out) / 1e6
}

func ModelForKind(string) string { return ModelFor(SeatAgent) }
