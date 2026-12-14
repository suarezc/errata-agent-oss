package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"errata-agent/internal/embed"
	"errata-agent/internal/store"
)

const (
	EnvEmbedTestFile   = "ERRATA_AGENT_EMBED_TEST_FILE"
	EnvEmbedTestServer = "ERRATA_AGENT_EMBED_TEST_SERVER"
	EnvEmbedTestModel  = "ERRATA_AGENT_EMBED_TEST_MODEL"
)

func TestTheFusedSearchOnTheRealModel(t *testing.T) {
	file, binary := os.Getenv(EnvEmbedTestFile), os.Getenv(EnvEmbedTestServer)
	if file == "" || binary == "" {
		t.Skipf("the real-model suite needs %s and %s", EnvEmbedTestFile, EnvEmbedTestServer)
	}
	id := os.Getenv(EnvEmbedTestModel)
	if id == "" {
		id = embed.DefaultModel
	}
	spec, known := embed.Specs[id]
	if !known {
		t.Fatalf("%s is not a model this build knows", id)
	}
	threads, _ := strconv.Atoi(os.Getenv(embed.EnvThreads))
	sidecar := &embed.Sidecar{Binary: binary, File: file, Spec: spec, Threads: threads}
	sidecar.Start()
	defer sidecar.Stop()
	client := &embed.Client{Spec: spec, Base: sidecar.URL, Tokenize: true,
		Version: embed.FileVersion(file), Ready: sidecar.Wait}

	r := loadRecord(t)
	raw := map[string]bool{}
	for _, task := range fixtureTasks(t) {
		for _, a := range task.Artifacts {
			if a.Kind == string(store.KindSource) || a.Kind == string(store.KindEvidence) {
				raw[a.Ref] = true
			}
		}
	}
	began := time.Now()
	r.db.AttachEmbedder(client)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	if err := r.db.WaitVectors(ctx); err != nil {
		t.Fatal(err)
	}
	status, _ := r.db.Vectors()
	t.Logf("%s: %d passages embedded in %s", status.Model, status.Embedded,
		time.Since(began).Round(time.Millisecond))

	families := map[string][2]int{}
	lines := []string{"| case | family | query | k | rank | top 3 |", "| --- | --- | --- | --- | --- | --- |"}
	for _, c := range loadCases(t) {
		if len(c.Expect) == 0 {
			continue
		}
		answer, err := r.db.Search(ctx, store.SearchQuery{Text: c.Query, Words: terms(c.Query)})
		if err != nil {
			t.Fatal(err)
		}
		k := max(c.K, 1)
		where := "—"
		rank, found := r.rankOf(answer.Hits, c.Expect)
		switch subject, isSubject := r.rankOf(answer.Subjects, c.Expect); {
		case found && rank <= k:
			where = strconv.Itoa(rank)
		case isSubject && subject <= k:
			rank, found, where = subject, true, "subject "+strconv.Itoa(subject)
		default:
			rank, found = 0, false
		}
		scoped := true
		for _, ref := range c.Expect {
			scoped = scoped && !raw[ref]
		}
		if !scoped {
			where += " (a captured page, found by its words only)"
		}
		tally := families[c.Family]
		tally[1]++
		if found {
			tally[0]++
		}
		families[c.Family] = tally
		top := []string{}
		for _, address := range r.top(answer.Subjects, 3) {
			top = append(top, "subject "+r.ref(address))
		}
		for _, address := range r.top(answer.Hits, 3) {
			top = append(top, r.ref(address))
		}
		lines = append(lines, fmt.Sprintf("| %s | %s | `%s` | %d | %s | %s |", c.Name, c.Family,
			c.Query, k, where, strings.Join(top, ", ")))
		if c.Family == "vocabulary-gap" && scoped && !found {
			t.Errorf("%q did not reach %v inside %d: %v", c.Query, c.Expect, k, top)
		}
	}
	for _, line := range lines {
		t.Log(line)
	}
	for family, tally := range families {
		t.Logf("%s: hit@k %d/%d", family, tally[0], tally[1])
	}
}

func fixtureTasks(t *testing.T) []fixtureTask {
	t.Helper()
	var in fixture
	raw, err := os.ReadFile("testdata/searchrecord.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		t.Fatal(err)
	}
	return in.Tasks
}
