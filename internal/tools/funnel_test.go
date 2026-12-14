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
	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

type funnel struct {
	*record
	fake *embed.Fake
	real bool
}

func openFunnel(t *testing.T) *funnel {
	t.Helper()
	r := loadRecord(t)
	if _, _, err := r.db.WritePreferenceFile(store.PreferenceFile{
		ID: "readers-in-the-car", Text: "Keep a second pair of readers in the glovebox.",
	}); err != nil {
		t.Fatal(err)
	}
	r.where["p-readers"] = "readers-in-the-car"
	f := &funnel{record: r}
	file, binary := os.Getenv(EnvEmbedTestFile), os.Getenv(EnvEmbedTestServer)
	if file != "" && binary != "" {
		id := os.Getenv(EnvEmbedTestModel)
		if id == "" {
			id = embed.DefaultModel
		}
		threads, _ := strconv.Atoi(os.Getenv(embed.EnvThreads))
		sidecar := &embed.Sidecar{Binary: binary, File: file, Spec: embed.Specs[id], Threads: threads}
		sidecar.Start()
		t.Cleanup(sidecar.Stop)
		r.db.AttachEmbedder(&embed.Client{Spec: embed.Specs[id], Base: sidecar.URL,
			Tokenize: true, Version: embed.FileVersion(file), Ready: sidecar.Wait})
		f.real = true
	} else {
		f.fake = &embed.Fake{Name: "fake", Same: map[string]string{
			"eye": "optometry", "doctor": "optometry", "dr": "optometry",
			"wifi": "comcast", "contract": "comcast", "agreement": "comcast",
			"sushi": "uchiko", "restaurant": "uchiko",
			"spare": "readers", "glasses": "readers", "spectacles": "readers",
			"bank": "money", "balance": "money", "carried": "money", "statements": "money",
			"overdue": "money", "account": "money", "house": "money",
		}}
		r.db.AttachEmbedder(f.fake)
	}
	f.settle(t)
	return f
}

func (f *funnel) settle(t *testing.T) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	if err := f.db.WaitVectors(ctx); err != nil {
		t.Fatal(err)
	}
}

func (f *funnel) search(t *testing.T, query string) schema.SearchRecordResult {
	t.Helper()
	var out schema.SearchRecordResult
	raw := SearchTheRecord(context.Background(), f.db, schema.SearchRecordArgs{Query: query})
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return out
}

func (f *funnel) hitRef(hit schema.RecordHit) string {
	if strings.HasPrefix(hit.ID, "msg") {
		return f.ref(store.RecordMessage + ":" + hit.At)
	}
	return f.ref(hit.ID)
}

func rankOf(refs []string, want string) int {
	for i, ref := range refs {
		if ref == want {
			return i + 1
		}
	}
	return 0
}

func (f *funnel) refs(answer schema.SearchRecordResult) ([]string, []string) {
	subjects, hits := []string{}, []string{}
	for _, one := range answer.Subjects {
		subjects = append(subjects, f.ref(one.ID))
	}
	for _, hit := range answer.Hits {
		hits = append(hits, f.hitRef(hit))
	}
	return subjects, hits
}

type fusedCase struct {
	Name   string
	Family string
	Query  string
	Want   string
	Line   string
	Within int
}

// A concept in the owner's words finds its subject by meaning, and a literal
// finds its hit by words. Line is in the whole subject, or in the hit's passage.
// Two cases need only reach the three subjects: another subject holds "contract",
// and the owner's own document is close to "bank balance". A saved page's body is
// not word-indexed, so a word found only there, such as Kaltenbach, is neither
// a subject nor a hit.
var fusedCases = []fusedCase{
	{"the eye doctor's last check", "subject by meaning", "eye doctor", "d-ferris", "March", 1},
	{"when the internet contract renews", "subject by meaning", "the wifi contract",
		"d-comcast", "April", store.SubjectsShown},
	{"which seat at the sushi place", "subject by meaning", "sushi place", "d-uchiko",
		"counter", 1},
	{"where the spare glasses are", "subject by meaning", "spare glasses", "p-readers",
		"glovebox", 1},
	{"what the account behind the bank balance pays", "subject by meaning", "bank balance",
		"d-frost", "rent", store.SubjectsShown},
	{"a return order number", "hit by words", "VXQ-88213", "a-order", "VXQ", 1},
	{"a surname", "not by body", "Kaltenbach", "a-lease-source", "", 0},
	{"an order number beside other words", "hit by words", "order VXQ-88213", "a-order",
		"VXQ", 5},
}

type fusedRow struct {
	c              fusedCase
	subject, hit   int
	line           string
	subjectsInHits bool
}

func (f *funnel) run(t *testing.T, c fusedCase) fusedRow {
	t.Helper()
	answer := f.search(t, c.Query)
	subjects, hits := f.refs(answer)
	row := fusedRow{c: c, subject: rankOf(subjects, c.Want), hit: rankOf(hits, c.Want)}
	switch {
	case row.subject > 0:
		row.line = answer.Subjects[row.subject-1].Passage
	case row.hit > 0:
		row.line = answer.Hits[row.hit-1].Passage
	}
	for _, hit := range answer.Hits {
		row.subjectsInHits = row.subjectsInHits || store.IsSubject(hit.Kind)
	}
	return row
}

func TestTheFusedSearchFindsSubjectsByMeaningAndHitsByWords(t *testing.T) {
	f := openFunnel(t)
	lines := []string{"| case | family | query | subject | hit |", "| --- | --- | --- | --- | --- |"}
	for _, c := range fusedCases {
		got := f.run(t, c)
		if got.subjectsInHits {
			t.Errorf("%s: a memory file is among the hits", c.Name)
		}
		switch c.Family {
		case "subject by meaning":
			if got.subject == 0 || got.subject > c.Within {
				t.Errorf("%s: %s is subject %d", c.Name, c.Want, got.subject)
			}
		case "hit by words":
			if got.hit == 0 || got.hit > c.Within || !strings.Contains(got.line, c.Line) {
				t.Errorf("%s: %s is hit %d with %q", c.Name, c.Want, got.hit, got.line)
			}
		case "not by body":
			if got.hit != 0 || got.subject != 0 {
				t.Errorf("%s: %s should not be found; hit %d subject %d",
					c.Name, c.Want, got.hit, got.subject)
			}
		}
		lines = append(lines, fmt.Sprintf("| %s | %s | `%s` | %s | %s |", c.Name, c.Family,
			c.Query, place(got.subject), place(got.hit)))
	}
	for _, line := range lines {
		t.Log(line)
	}
}

func place(rank int) string {
	if rank == 0 {
		return "—"
	}
	return strconv.Itoa(rank)
}

func TestASubjectResolvesToItsContent(t *testing.T) {
	f := openFunnel(t)
	for _, c := range []fusedCase{fusedCases[0], fusedCases[3]} {
		answer := f.search(t, c.Query)
		if len(answer.Subjects) == 0 {
			t.Fatalf("%s: no subject came back", c.Name)
		}
		var read schema.ReadResult
		if err := json.Unmarshal([]byte(ReadRecord(f.db, answer.Subjects[0].ID, nil)),
			&read); err != nil {
			t.Fatal(err)
		}
		if read.Status != schema.StatusOK || !strings.Contains(read.Text, c.Line) {
			t.Errorf("%s: reading %s answered %+v", c.Name, answer.Subjects[0].ID, read)
		}
	}
}

func TestOneSearchAnswersTheDocumentAsASubjectAndTheMessageAsAHit(t *testing.T) {
	f := openFunnel(t)
	answer := f.search(t, "Balcones")
	subjects, hits := f.refs(answer)
	if rankOf(subjects, "d-ferris") == 0 || rankOf(hits, "m-lenses") == 0 {
		t.Errorf("Balcones answered the subjects %v and the hits %v", subjects, hits)
	}
	if rankOf(hits, "d-ferris") != 0 {
		t.Errorf("the document is also a hit: %v", hits)
	}
}

func TestTheSearchWorksWhileTheIndexIsBehind(t *testing.T) {
	f := openFunnel(t)
	if f.real {
		t.Skip("holding the embedder needs the fake")
	}
	f.fake.Hold()
	defer f.fake.Release()
	lenses, err := f.db.CreateStandingDocument(store.StandingInput{
		Title: "Contact lenses", Notes: "The daily lenses reorder from Balcones every quarter."})
	if err != nil {
		t.Fatal(err)
	}
	answer := f.search(t, "quarter")
	if answer.Status == schema.StatusError {
		t.Fatalf("mid-drain the search failed: %+v", answer)
	}
	if subjects, _ := f.refs(answer); rankOf(subjects, lenses.ID) == 0 {
		t.Error("the new document is not found by its words while it waits for a vector")
	}
	if got := f.run(t, fusedCases[0]); got.subject != 1 {
		t.Errorf("mid-drain the eye doctor is subject %d", got.subject)
	}
	f.fake.Release()
	f.settle(t)
	if got := f.run(t, fusedCases[0]); got.subject != 1 {
		t.Errorf("after the drain the eye doctor is subject %d", got.subject)
	}
}

func TestACompletedDocumentStaysInBothRankings(t *testing.T) {
	f := openFunnel(t)
	ferris := f.where["d-ferris"]
	completed := store.StatusCompleted
	if _, _, err := f.db.UpdateStandingDocument(ferris,
		store.StandingUpdate{Status: &completed}); err != nil {
		t.Fatal(err)
	}
	f.settle(t)
	for _, query := range []string{"eye doctor", "Balcones"} {
		if subjects, _ := f.refs(f.search(t, query)); rankOf(subjects, "d-ferris") == 0 {
			t.Errorf("%s no longer finds the completed document: %v", query, subjects)
		}
	}
}

func TestAnExactLiteralRanksInTheTopFiveOverTheWholeRecord(t *testing.T) {
	f := openFunnel(t)
	for _, query := range []string{"order VXQ-88213", "the return under VXQ-88213"} {
		answer := f.search(t, query)
		if _, hits := f.refs(answer); rankOf(hits, "a-order") == 0 || rankOf(hits, "a-order") > 5 {
			t.Errorf("%q came back as %v", query, hits)
		}
	}
}
