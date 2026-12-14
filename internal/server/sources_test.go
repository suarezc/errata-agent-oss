package server

import (
	"strings"
	"testing"

	"errata-agent/internal/browser"
	"errata-agent/internal/core"
	"errata-agent/internal/model"
	"errata-agent/internal/runner"
	"errata-agent/internal/store"
)

func sourcesOn(t *testing.T, thread core.Thread, title string) []store.Source {
	t.Helper()
	for _, a := range thread.Artifacts {
		if strings.Contains(a.Title, title) {
			return store.SourcesFromMeta(a.Meta)
		}
	}
	t.Fatalf("no artifact called %q: %+v", title, thread.Artifacts)
	return nil
}

func TestAReadersEvidenceCarriesThePagesItWasShown(t *testing.T) {
	const first = "https://www.northlight.example"
	const second = "https://www.altamira.example"
	c := newClient(t,
		model.MockRule{
			When: "find who buys wildfire measurement data", Unless: "<call_output",
			Call: model.Calls("web", `{"query":"who buys wildfire measurement data"}`),
		},
		model.MockRule{When: "find who buys wildfire measurement data", Reply: "Two buyers, both named on their own pages."},
	)
	c.core.Runner.Web = fixedIndex(first + " — Northlight Labs — imagery.\n" + second + " — Altamira — analytics.\n")
	task := c.ingest("find who buys wildfire measurement data")
	thread := c.waitFor(task.ID, "the reader to land", func(th core.Thread) bool {
		return len(th.Steps) == 1 && th.Steps[0].Status == store.StepDone
	})

	sources := sourcesOn(t, thread, "Two buyers")
	if len(sources) != 2 {
		t.Fatalf("sources = %+v, want the two pages the search put in front of it", sources)
	}

	if sources[0].URL != second || sources[1].URL != first {
		t.Errorf("sources = %+v", sources)
	}
	for _, source := range sources {
		if source.Retrieved == "" {
			t.Errorf("%s carries no time", source.URL)
		}
	}

	for _, a := range thread.Artifacts {
		if strings.Contains(a.Title, "Two buyers") && store.RetrievedFromMeta(a.Meta) == "" {
			t.Error("the artifact does not say when it was last read off a page")
		}
	}
}

func TestABrowserStepsEvidenceCarriesThePagesItWentTo(t *testing.T) {
	pages := []string{
		"- Page URL: https://supplier.example/one\n- Page Snapshot:\n- heading \"One\" [ref=a1]",
		"- Page URL: https://supplier.example/two\n- Page Snapshot:\n- heading \"Two\" [ref=b1]",
		"- Page URL: https://supplier.example/three\n- Page Snapshot:\n- heading \"Three\" [ref=c1]",
	}
	const threePages = "read the three supplier pages"
	c := newClient(t, append(append(spawns("The three pages", threePages),
		model.MockRule{When: threePages, Unless: "supplier.example/one", Times: 1,
			Call: model.Calls("browser_open", `{"url": "https://supplier.example/one", "why": "the page"}`)},
		model.MockRule{When: "supplier.example/one", Unless: "supplier.example/two",
			Call: model.Calls("browser_open", `{"url": "https://supplier.example/two", "why": "the page"}`)},
		model.MockRule{When: "supplier.example/two", Unless: "supplier.example/three",
			Call: model.Calls("browser_open", `{"url": "https://supplier.example/three", "why": "the page"}`)},
		model.MockRule{When: "supplier.example/three", Reply: "Read all three."},
	), dismisses("parked acts=")...)...)
	fake := browser.NewFake()
	fake.Snapshots = pages
	c.core.Runner.Browser = fake

	task := c.ingest(threePages)
	thread := c.waitFor(task.ID, "the worker to land", func(th core.Thread) bool {
		return hiredOne(th, store.StepDone)
	})

	shots := 0
	for _, a := range thread.Artifacts {
		if view, _ := a.Meta["view"].(string); view == runner.ViewWindow {
			shots++
			if got := store.SourcesFromMeta(a.Meta); len(got) != 1 {
				t.Errorf("%s stands on %+v, want the page it was taken on", a.Title, got)
			}
		}
	}
	if shots != 3 {
		t.Fatalf("screenshots = %d, want one per navigation", shots)
	}

	seen := map[string]bool{}
	for _, a := range thread.Artifacts {
		for _, source := range store.SourcesFromMeta(a.Meta) {
			seen[source.URL] = true
			if source.Retrieved == "" {
				t.Errorf("%s carries no time", source.URL)
			}
		}
	}
	for _, want := range []string{
		"https://supplier.example/one", "https://supplier.example/two",
		"https://supplier.example/three",
	} {
		if !seen[want] {
			t.Errorf("nothing this step wrote stands on %s: %v", want, seen)
		}
	}
}
