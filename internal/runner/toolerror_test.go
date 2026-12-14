package runner

import (
	"strings"
	"testing"
)

const timeoutError = "### Error\nTimeoutError: browserBackend.callTool: Timeout 5000ms exceeded.\n" +
	"Call log:\n\x1b[2m  - waiting for locator('aria-ref=f72e43')\x1b[22m\n" +
	"\x1b[2m    - locator resolved to <button data-qa=\"CheckoutTickets_AddButton\">ADD </button>\x1b[22m\n" +
	"\x1b[2m  - attempting click action\x1b[22m\n" +
	"\x1b[2m    2 × waiting for element to be visible, enabled and stable\x1b[22m\n" +
	"\x1b[2m      - element is visible, enabled and stable\x1b[22m\n"

func TestATimeoutSaysWhatItMeasuredAndQuotesTheDriver(t *testing.T) {
	plain := PlainToolError("browser_click", timeoutError)
	want := `the click timed out after 5s; the driver's log says ` +
		`"locator resolved to <button data-qa=\"CheckoutTickets_AddButton\">ADD </button>"`
	if plain != want {
		t.Errorf("plain = %q\nwant  = %q", plain, want)
	}
	if strings.Contains(plain, "\x1b") || strings.Contains(plain, "Call log") ||
		strings.Contains(plain, "\n") {
		t.Errorf("the plain line still carries the driver's own noise: %q", plain)
	}
	for _, said := range []string{"found, visible and", "did not respond", "said nothing about why"} {
		if strings.Contains(plain, said) {
			t.Errorf("the line still reads the log for the worker (%q): %q", said, plain)
		}
	}
}

func TestATimeoutWithNoCallLogClaimsNothingAboutTheElement(t *testing.T) {
	plain := PlainToolError("browser_navigate",
		"### Error\nTimeoutError: Timeout 30000ms exceeded.\n")
	want := "the navigate timed out after 30s"
	if plain != want {
		t.Errorf("plain = %q\nwant  = %q", plain, want)
	}
}

func TestAStaleRefSaysTheRefIsGone(t *testing.T) {
	plain := PlainToolError("browser_click",
		"### Error\nError: Ref f72e43 not found in the current page snapshot. "+
			"Try capturing new snapshot.")
	want := "the ref f72e43 is not on this page: " + staleRefLine
	if plain != want {
		t.Errorf("plain = %q\nwant  = %q", plain, want)
	}
}

func TestAnythingElseIsItsFirstLineWithoutTheEscapeCodes(t *testing.T) {
	plain := PlainToolError("browser_type",
		"### Error\n\x1b[31mError: net::ERR_CONNECTION_REFUSED at https://supplier.example/\x1b[0m\n"+
			"    at Object.type (/app/node_modules/playwright/index.js:1:1)")
	want := "Error: net::ERR_CONNECTION_REFUSED at https://supplier.example/"
	if plain != want {
		t.Errorf("plain = %q\nwant  = %q", plain, want)
	}
}

func TestAnErrorThatSaidNothingStillSaysSomething(t *testing.T) {
	if plain := PlainToolError("browser_click", "   \n\n"); plain == "" {
		t.Error("an empty error became an empty line")
	} else if !strings.Contains(plain, "click") {
		t.Errorf("plain = %q", plain)
	}
}
