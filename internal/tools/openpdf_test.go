package tools

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
	"testing"

	"errata-agent/internal/prompts/schema"
	"errata-agent/internal/store"
)

// pdfOfPages writes a PDF with one page per entry. An empty entry is a page
// that draws a filled square and holds no text, as a scanned page does.
func pdfOfPages(title string, pages ...string) []byte {
	objects := []string{"<< /Type /Catalog /Pages 2 0 R >>", ""}
	kids := []string{}
	for _, text := range pages {
		stream := "0.5 g 72 72 300 300 re f"
		if text != "" {
			stream = fmt.Sprintf("BT /F1 18 Tf 72 700 Td (%s) Tj ET", text)
		}
		page := len(objects) + 1
		kids = append(kids, fmt.Sprintf("%d 0 R", page))
		objects = append(objects,
			fmt.Sprintf("<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] "+
				"/Contents %d 0 R /Resources << /Font << /F1 %d 0 R >> >> >>", page+1, page+2),
			fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
			"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>")
	}
	objects[1] = fmt.Sprintf("<< /Type /Pages /Kids [%s] /Count %d >>",
		strings.Join(kids, " "), len(kids))
	info := len(objects) + 1
	objects = append(objects, fmt.Sprintf("<< /Title (%s) >>", title))

	var b bytes.Buffer
	b.WriteString("%PDF-1.4\n")
	offsets := []int{}
	for i, object := range objects {
		offsets = append(offsets, b.Len())
		fmt.Fprintf(&b, "%d 0 obj\n%s\nendobj\n", i+1, object)
	}
	xref := b.Len()
	fmt.Fprintf(&b, "xref\n0 %d\n0000000000 65535 f \n", len(objects)+1)
	for _, offset := range offsets {
		fmt.Fprintf(&b, "%010d 00000 n \n", offset)
	}
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R /Info %d 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(objects)+1, info, xref)
	return b.Bytes()
}

func needPoppler(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"pdfinfo", "pdftotext"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on this machine", tool)
		}
	}
}

func pdfSite(t *testing.T) *httptest.Server {
	t.Helper()
	menu := pdfOfPages("Harbor Grill lunch and dinner menu",
		"Lunch: cacio e pepe 18 dollars", "Dinner: steak frites 34 dollars")
	mux := http.NewServeMux()
	mux.HandleFunc("/menu.pdf", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(menu)
	})
	mux.HandleFunc("/download", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(menu)
	})
	mux.HandleFunc("/scan.pdf", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(pdfOfPages("Scanned receipt", "", ""))
	})
	mux.HandleFunc("/huge.pdf", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		_, _ = w.Write(menu[:len(menu)/2])
		_, _ = w.Write(bytes.Repeat([]byte("0"), OpenMaxBytes))
	})
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return server
}

func TestAPDFOpensAsItsTextWithItsPageCount(t *testing.T) {
	needPoppler(t)
	set, task := setup(t)
	server := pdfSite(t)
	out := openedResult(t, set, server.URL+"/menu.pdf")

	if out.Status != schema.StatusOK || out.Kind != PagePDF || out.Pages != 2 || out.Reason != "" {
		t.Fatalf("the PDF did not open as text:\n%+v", out)
	}
	for _, want := range []string{"cacio e pepe 18 dollars", "steak frites 34 dollars"} {
		if !strings.Contains(out.Text, want) {
			t.Errorf("the answer does not carry %q:\n%q", want, out.Text)
		}
	}
	if strings.Contains(out.Text, "\f") {
		t.Errorf("the answer carries form feeds: %q", out.Text)
	}
	if out.Title != "Harbor Grill lunch and dinner menu" || out.Artifact == "" {
		t.Errorf("the answer does not name the stored PDF:\n%+v", out)
	}

	page, err := set.Store.GetArtifact(out.Artifact)
	if err != nil {
		t.Fatal(err)
	}
	if page.Kind != store.KindSource || store.PageURL(page.Meta) != server.URL+"/menu.pdf" {
		t.Errorf("the PDF was not stored as a saved page with its address: %+v", page)
	}
	whole, err := set.Run(context.Background(), schema.Read, page.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(whole, "steak frites") {
		t.Errorf("read does not answer with the PDF's text:\n%s", whole)
	}
	found, err := set.Call(context.Background(), schema.SearchRecord,
		[]byte(`{"query":"harbor grill menu","task":"`+task.ID+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(found, page.ID) {
		t.Errorf("search_record does not reach the PDF by its title:\n%s", found)
	}
	pages, err := set.Call(context.Background(), schema.SearchTranscripts,
		[]byte(`{"query":"steak frites"}`))
	if err != nil {
		t.Fatal(err)
	}
	answer := transcripts(t, pages)
	if len(answer.Pages) != 1 || answer.Pages[0].ID != page.ID ||
		answer.Pages[0].URL != server.URL+"/menu.pdf" {
		t.Errorf("search_transcripts does not reach the PDF's text:\n%s", pages)
	}
}

func TestAPDFSentAsBytesIsReadAsAPDF(t *testing.T) {
	needPoppler(t)
	set, _ := setup(t)
	out := openedResult(t, set, pdfSite(t).URL+"/download")
	if out.Kind != PagePDF || out.Pages != 2 || !strings.Contains(out.Text, "cacio e pepe") {
		t.Errorf("a PDF sent as application/octet-stream did not open as one:\n%+v", out)
	}
}

func TestAPDFWithNoTextLayerSaysSo(t *testing.T) {
	needPoppler(t)
	set, _ := setup(t)
	out := openedResult(t, set, pdfSite(t).URL+"/scan.pdf")
	if out.Status != schema.StatusRefused || out.Reason != ReasonEmptyAnswer ||
		out.Kind != PagePDF || out.Pages != 2 || out.Artifact != "" {
		t.Errorf("a PDF with no text layer answered:\n%+v", out)
	}
	if !strings.Contains(out.Detail, "has 2 pages and no text layer") {
		t.Errorf("the answer does not say the PDF has no text layer: %q", out.Detail)
	}
}

func TestAPDFOverTheReadLimitIsNotRead(t *testing.T) {
	set, _ := setup(t)
	out := openedResult(t, set, pdfSite(t).URL+"/huge.pdf")
	if out.Status != schema.StatusRefused || out.Reason != ReasonTooLarge ||
		out.Kind != PagePDF || out.Artifact != "" || out.Text != "" || out.Capped {
		t.Errorf("a PDF over the read limit answered:\n%+v", out)
	}
	if !strings.Contains(out.Detail, "larger than the 4-megabyte read limit") {
		t.Errorf("the answer does not say why it was not read: %q", out.Detail)
	}
}

func TestABrokenPDFSaysItCouldNotBeRead(t *testing.T) {
	needPoppler(t)
	page := Page{FinalURL: "https://example.com/menu.pdf", Status: http.StatusOK}
	readPage(context.Background(), &page, "application/pdf", "%PDF-1.7\nnot a PDF body\n")
	if page.Kind != PagePDF || page.Reason != ReasonNotText || page.Text != "" ||
		!strings.Contains(page.Line, "could not be read") {
		t.Errorf("a broken PDF read as %+v", page)
	}
}
