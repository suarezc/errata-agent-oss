package tools

import (
	"strings"
	"testing"
)

const savedPage = `<!doctype html>
<html><head><title>The Larkspur library &mdash; hours</title>
<style>.a{color:red}</style>
<script>var hidden = "this is not on the page";</script>
</head>
<body>
<h1>The Larkspur library</h1>
<p>The reading room is open to anyone with a card. &amp; the card is free.</p>
<h2>Hours</h2>
<ul><li>Weekdays, 9 to 6</li><li>Saturday, 10 to 4</li><li>Closed Sunday</li></ul>
<table>
<tr><th>Room</th><th>Seats</th></tr>
<tr><td>Reading room</td><td>40</td></tr>
<tr><td>Map room</td><td>12</td></tr>
</table>
<p>Membership is explained on <a href="/join?from=hours">the joining page</a>,
and the catalogue is <a href="https://catalogue.example/">elsewhere</a>.</p>
<p>Skip <a href="#top">this</a> and <a href="javascript:void(0)">that</a>.</p>
</body></html>`

func TestAPageIsReadAsAPersonReadsIt(t *testing.T) {
	title, text := HTMLText(savedPage, "https://larkspur.example/hours")
	if title != "The Larkspur library — hours" {
		t.Errorf("title = %q", title)
	}
	for _, want := range []string{
		"# The Larkspur library",
		"The reading room is open to anyone with a card. & the card is free.",
		"## Hours",
		"- Weekdays, 9 to 6\n- Saturday, 10 to 4\n- Closed Sunday",
		"Room | Seats\nReading room | 40\nMap room | 12",
		"the joining page (https://larkspur.example/join?from=hours)",
		"elsewhere (https://catalogue.example/)",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("the page as text does not carry %q:\n%s", want, text)
		}
	}

	for _, gone := range []string{"this is not on the page", "color:red", "<p>", "&amp;"} {
		if strings.Contains(text, gone) {
			t.Errorf("the page as text carries %q, which nobody reads:\n%s", gone, text)
		}
	}

	if strings.Index(text, "## Hours") > strings.Index(text, "Weekdays") {
		t.Error("the heading came after the list it heads")
	}

	if strings.Contains(text, "#top") || strings.Contains(text, "javascript:") {
		t.Errorf("a link to nowhere kept its address:\n%s", text)
	}
}

func TestWhatKindOfPageThisIsIsReadOffItsStructure(t *testing.T) {
	shell := `<html><body><div id="root"></div>` +
		`<noscript>JavaScript is required to use this site.</noscript>` +
		`<script src="/app.js"></script></body></html>`
	_, text := HTMLText(shell, "")
	if !drawsItself(shell, text) {
		t.Errorf("a script shell is not read as one: %q", text)
	}

	login := `<html><body><h1>Sign in</h1><form>` +
		`<input name="email" type="email"><input name="pw" type="password">` +
		`<button>Continue</button></form></body></html>`
	_, loginText := HTMLText(login, "")
	if !asksForAPassword(login, loginText) {
		t.Errorf("a login form is not read as one: %q", loginText)
	}

	article := login + "<p>" + strings.Repeat("the whole of the news. ", 200) + "</p>"
	_, articleText := HTMLText(article, "")
	if asksForAPassword(article, articleText) {
		t.Error("an article with a login box in it is read as a sign-in")
	}
	if drawsItself(article, articleText) {
		t.Error("an article is read as a shell")
	}

	if marker := refusesTheReader("", "Please complete the CAPTCHA to continue."); marker != "captcha" {
		t.Errorf("a captcha page came back as %q", marker)
	}
	if marker := refusesTheReader("", strings.Repeat("a history of the captcha. ", 200)); marker != "" {
		t.Errorf("a long page that mentions captchas came back as %q", marker)
	}

	if marker := refusesTheReader(`<div class="cf-chl-widget"></div>`, "Just a moment…"); marker != "cf-chl" {
		t.Errorf("a Cloudflare challenge came back as %q", marker)
	}
	if marker := refusesTheReader("<html><body>the whole of the news</body></html>",
		"the whole of the news"); marker != "" {
		t.Errorf("an ordinary page came back as %q", marker)
	}
}

func TestAGoogleDocumentIsOpenedAsText(t *testing.T) {
	for address, want := range map[string]string{
		"https://docs.google.com/document/d/1AbC_de-F/edit?usp=sharing&tab=t.0": "https://docs.google.com/document/d/1AbC_de-F/export?format=txt",
		"https://docs.google.com/document/d/1AbC_de-F":                          "https://docs.google.com/document/d/1AbC_de-F/export?format=txt",

		"https://docs.google.com/document/d/e/2PACX-1vQ/pub": "https://docs.google.com/document/d/e/2PACX-1vQ/pub",

		"https://docs.google.com/spreadsheets/d/1AbC/edit": "https://docs.google.com/spreadsheets/d/1AbC/edit",
		"https://example.com/document/d/1AbC/edit":         "https://example.com/document/d/1AbC/edit",
	} {
		if got := DocumentAsText(address); got != want {
			t.Errorf("%s opens at %s, not %s", address, got, want)
		}
	}
}
