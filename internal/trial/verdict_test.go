package trial

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/model"
	"errata-agent/internal/prompts"
	"errata-agent/internal/store"
	"errata-agent/internal/testsite"
)

func TestTheVerdictCasesLoadAndTheirPagesAreServed(t *testing.T) {
	cases, err := LoadVerdictCases(filepath.Join("..", "..", VerdictFile))
	if err != nil {
		t.Fatal(err)
	}
	if len(cases) < 20 {
		t.Fatalf("the verdict set holds %d cases, want at least 20", len(cases))
	}
	site := httptest.NewServer(testsite.New(filepath.Join("..", "..", "testsite", "fixtures"),
		nil))
	defer site.Close()
	wants := map[string]int{}
	for _, one := range cases {
		wants[one.Want]++
		response, err := http.Get(site.URL + one.Page)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		served := response.StatusCode == http.StatusOK
		if served != (one.Want != store.VerdictUnreadable) &&
			!strings.Contains(one.Page, "airport-bus") {
			t.Errorf("%s: %s answered %d, and the case wants %s", one.Name, one.Page,
				response.StatusCode, one.Want)
		}
	}
	for _, verdict := range []string{store.VerdictTrue, store.VerdictFalse,
		store.VerdictUnreadable} {
		if wants[verdict] == 0 {
			t.Errorf("no case wants %s", verdict)
		}
	}
}

func TestAVerdictCaseIsJudgedByCode(t *testing.T) {
	for _, name := range []string{"ERRATA_AGENT_MODEL_PROVIDER", model.EnvVerdictModel,
		model.EnvVerdictEffort, "BRAVE_API_KEY"} {
		t.Setenv(name, "")
	}
	site := httptest.NewServer(testsite.New(filepath.Join("..", "..", "testsite", "fixtures"),
		nil))
	defer site.Close()
	dir := t.TempDir()
	if db, err := store.Open(dir); err != nil {
		t.Fatal(err)
	} else {
		db.Close()
	}
	models := model.NewRegistry(nil)
	models.MockRules = []model.MockRule{{When: "Then call `verdict` once.",
		Call: model.Calls(prompts.VerdictTool,
			`{"trigger":"false","stop":false,"why":"the room is $240","read":[]}`)}}
	cases := []VerdictCase{
		{Name: "above", Page: "/fixtures/verdict-watch/p01.html", Watched: "the room at {page}",
			Trigger: "the room is under $200", Want: store.VerdictFalse},
		{Name: "below", Page: "/fixtures/verdict-watch/p02.html", Watched: "the room at {page}",
			Trigger: "the room is under $200", Want: store.VerdictTrue,
			Last: "The room was $240."},
	}
	run, err := RunVerdicts(context.Background(), dir, site.URL, models, cases, 2, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(run.Results) != 4 || !run.Results[0].Right || run.Results[1].Right {
		t.Fatalf("the results are %+v", run.Results)
	}
	if run.Summary.Right != 2 || strings.Join(run.Summary.Wrong, ",") != "below,below" {
		t.Errorf("the summary is %+v", run.Summary)
	}
	if run.Results[0].Calls != 1 || len(run.Results[0].Models) != 1 {
		t.Errorf("the first result is %+v", run.Results[0])
	}
	path, err := WriteVerdictRun(filepath.Join(dir, "out"), run)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Error(err)
	}
}

func TestAVerdictCaseWithoutAPageIsRefused(t *testing.T) {
	path := filepath.Join(t.TempDir(), "cases.json")
	if err := os.WriteFile(path, []byte(`[{"name":"x","page":"/p","watched":"the room",`+
		`"trigger":"cheap","want":"true"}]`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadVerdictCases(path); err == nil {
		t.Error("a case whose watched text names no page was loaded")
	}
}
