package runner

import (
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/mcp"
	"errata-agent/internal/prompts/schema"
)

const arenaIntercept = `Timeout 30000ms exceeded.
Call log:
  - waiting for locator('aria-ref=f1e456')
    - locator resolved to <a title="More Info" href="https://www.riversidearena.example/events/detail/riverside-rovers-vs-harbor-city-14">…</a>
  - attempting click action
    - waiting for element to be visible, enabled and stable
    - element is visible, enabled and stable
    - scrolling into view if needed
    - done scrolling
    - <img alt="" src="https://www.riversidearena.example/assets/img/RA00000_HalfSeasonPush_Interstitial_800x600_01-9de7ab106e.jpg"/> from <header class="header clearfix">…</header> subtree intercepts pointer events
  - retrying click action
    - waiting for element to be visible, enabled and stable
    - element is visible, enabled and stable
    - scrolling into view if needed
    - done scrolling
    - <div role="dialog" aria-live="polite" aria-label="cookieconsent" aria-describedby="cookieconsent:desc" class="cc-window cc-banner cc-type-info cc-theme-block cc-bottom cc-color-override--339719446 ">…</div> intercepts pointer events
  - retrying click action
    - waiting 20ms
    ...`

const myMapsIntercept = `Timeout 30000ms exceeded.
Call log:
  - waiting for locator('aria-ref=f13e721')
    - locator resolved to <div class="layer-name" aria-label="Untitled layer" data-tooltip="Untitled layer">Untitled layer</div>
  - attempting click action
    - waiting for element to be visible, enabled and stable
    - element is visible, enabled and stable
    - scrolling into view if needed
    - done scrolling
    - performing click action
    - <div class="layer-catcher"></div> intercepts pointer events
  - retrying click action
    ...`

const (
	fixtureIntercept = `<img alt="" src="promo.svg"/> from <div class="interstitial" ` +
		`data-unless="dismissed">…</div> subtree intercepts pointer events`
	catcherIntercept = `<label for="open-layer" class="layer-catcher"></label> from ` +
		`<form …>…</form> subtree intercepts pointer events`
)

func TestATimeoutIsNeverNothingMatched(t *testing.T) {
	for name, tc := range map[string]struct {
		raw string

		missing, walled bool

		line string
	}{
		"the arena's promo, thirty seconds of it": {
			raw: arenaIntercept, walled: true,
		},
		"My Maps' own click target": {
			raw: myMapsIntercept, walled: true,
		},
		"the fixture's interstitial": {
			raw: fixtureIntercept, walled: true,
		},
		"the fixture's catcher, seen from outside": {
			raw: catcherIntercept, walled: true,
		},
		"the count saying zero": {
			raw: "Error: " + browser.MissingMarker, missing: true,
		},
		"a driver that counts out loud": {
			raw: "locator resolved to 0 elements", missing: true,
		},
		"the MCP server on a ref it has lost": {
			raw: "Error: Ref e12 not found in the current page snapshot", missing: true,
		},
		"the control is drawn but not shown": {
			raw:  "Timeout 5000ms exceeded.\n  - element is not visible",
			line: `"More Info" link is on the page but not visible`,
		},
		"the control is disabled": {
			raw:  "Timeout 5000ms exceeded.\n  - element is not enabled",
			line: `"More Info" link is disabled`,
		},
		"the control is still moving": {
			raw:  "Timeout 5000ms exceeded.\n  - element is not stable",
			line: `"More Info" link is moving`,
		},
		"a plain error": {
			raw:  "Error: Protocol error (Runtime.callFunctionOn): Target closed",
			line: "Error: Protocol error (Runtime.callFunctionOn): Target closed",
		},
	} {
		t.Run(name, func(t *testing.T) {
			if got := locatorMissing(tc.raw); got != tc.missing {
				t.Errorf("locatorMissing = %v, want %v", got, tc.missing)
			}
			if got := intercepted(tc.raw); got != tc.walled {
				t.Errorf("intercepted = %v, want %v", got, tc.walled)
			}
			if tc.line == "" {
				return
			}
			line := actionabilityLine(`"More Info" link`, tc.raw)
			if line == "" {
				line = PlainToolError("browser_click", tc.raw)
			}
			if line != tc.line {
				t.Errorf("the line = %q\n         want %q", line, tc.line)
			}
		})
	}
}

func TestWhatIsOnTopIsReadOffTheThrow(t *testing.T) {
	for name, tc := range map[string]struct{ raw, want string }{
		"the cookie dialog": {
			raw:  "Error: " + browser.CoveredMarker + `dialog "cookieconsent"`,
			want: `dialog "cookieconsent"`,
		},
		"the promo image": {
			raw: "Error: " + browser.CoveredMarker +
				"an image (RA00000_HalfSeasonPush_Interstitial_800x600_01.jpg)",
			want: "an image (RA00000_HalfSeasonPush_Interstitial_800x600_01.jpg)",
		},
		"a panel with words on it": {
			raw:  "Error: " + browser.CoveredMarker + `a div "26-27 HALF-SEASON PLANS LEARN MORE"`,
			want: `a div "26-27 HALF-SEASON PLANS LEARN MORE"`,
		},
		"a timeout, which is not one of these": {raw: arenaIntercept, want: ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := coveredBy(tc.raw); got != tc.want {
				t.Errorf("coveredBy = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestACoveredControlIsReportedAsCoveredAndNothingIsPressed(t *testing.T) {
	h := onTheFakesOwnPage(t)
	h.fake.Refs = map[string]string{"f1e456": `link "More Info"`}
	h.fake.Covered = map[string]browser.FakeCover{
		"f1e456": {What: "an image (promo.svg)"},
	}
	output := h.call(t, schema.LocatorClick,
		`{"role":"link","name":"More Info","nth":null,"at":"ref=f1e456"}`)

	if len(h.ran) != 1 {
		t.Fatalf("it went looking for another way: %v", h.ran)
	}
	want := `"More Info" link is on the page but covered by an image (promo.svg).`
	if !strings.Contains(output, want) {
		t.Errorf("the worker was told:\n%s\n     want it to say %s", output, want)
	}

	if strings.Contains(output, "Dismiss it") || strings.Contains(output, "go another way") {
		t.Errorf("the refusal still tells the worker what to do next:\n%s", output)
	}

	if strings.Contains(output, staleRefLine) {
		t.Errorf("the covered control was called a stale ref:\n%s", output)
	}
	if strings.Contains(output, refusalMissing) {
		t.Errorf("the covered control was called missing:\n%s", output)
	}
	result := lastPayload(t, h, EventBrowserResult)
	if result["covered"] != "an image (promo.svg)" {
		t.Errorf("the record does not keep what covers it: %v", result)
	}
	if result["through"] != nil {
		t.Errorf("the record says something was clicked: %v", result)
	}
}

func TestNothingIsPressedThroughWhateverIsOnTop(t *testing.T) {
	h := onTheFakesOwnPage(t)
	h.fake.Refs = map[string]string{"f13e721": `Untitled layer`}
	h.fake.Covered = map[string]browser.FakeCover{"f13e721": {What: "a div with nothing in it"}}
	output := h.call(t, schema.LocatorClick,
		`{"name":"Untitled layer","nth":null,"at":"ref=f13e721"}`)

	want := `"Untitled layer" is on the page but covered by a div with nothing in it.`
	if !strings.Contains(output, want) {
		t.Errorf("the worker was told:\n%s\n     want it to say %s", output, want)
	}
	if strings.Contains(output, "through a transparent layer") {
		t.Errorf("something was pressed through the cover:\n%s", output)
	}
	result := lastPayload(t, h, EventBrowserResult)
	if result["covered"] != "a div with nothing in it" {
		t.Errorf("the record does not keep what covers it: %v", result)
	}
	if result["through"] != nil {
		t.Errorf("the record still says a click went through: %v", result)
	}
}

func TestARefThatCountsZeroIsStillTheOneSentence(t *testing.T) {
	h := onTheFakesOwnPage(t)
	h.fake.Refs = map[string]string{"f1e456": `link "More Info"`}
	output := h.call(t, schema.LocatorClick,
		`{"role":"link","name":"More Info","nth":null,"at":"ref=e999"}`)
	if len(h.ran) != 1 {
		t.Fatalf("a dead ref sent it looking under other names: %v", h.ran)
	}
	if !strings.Contains(output, staleRefLine) {
		t.Errorf("the worker was told:\n%s", output)
	}
}

func TestACoveredControlCanStillBeRead(t *testing.T) {
	h := onTheFakesOwnPage(t)
	h.fake.Refs = map[string]string{"f1e456": `link "More Info"`}
	h.fake.Covered = map[string]browser.FakeCover{
		"f1e456": {What: "an image (promo.svg)"},
	}
	output := h.call(t, schema.LookTool,
		`{"role":"link","name":"More Info","at":"ref=f1e456"}`)
	if len(h.ran) != 1 || browser.IsActing(h.ran[0]) {
		t.Fatalf("the read was written as an action: %v", h.ran)
	}
	if strings.Contains(output, refusalCovered) {
		t.Errorf("reading a covered control was refused:\n%s", output)
	}
	if !strings.Contains(output, `read "More Info" link`) {
		t.Errorf("the read answered with:\n%s", output)
	}
}

func onTheFakesOwnPage(t *testing.T) *hands {
	t.Helper()
	h := handsOn(t)
	session := h.fake.Last()
	h.answer = func(code string) (mcp.CallResult, error) {
		if browser.AriaRef(code) != "" {
			return session.AriaRefAnswer(code)
		}
		return mcp.CallResult{Text: "done"}, nil
	}
	return h
}
