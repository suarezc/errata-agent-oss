package cli

import (
	"bytes"
	"image"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/browser"
)

// chromiumForTest finds a Chromium the way print does, then Playwright's, and skips
// the test when the machine has none.
func chromiumForTest(t *testing.T) {
	t.Helper()
	if found, err := findChromium(); err == nil {
		t.Setenv(ChromiumVar, found)
		return
	}
	found, err := browser.ChromiumPath()
	if err != nil {
		t.Skip("no Chromium on this machine: " + err.Error())
	}
	t.Setenv(ChromiumVar, found)
}

// page copies a fixture page next to its photos: eggs.png and burger.jpg load,
// corrupt.jpg is JPEG bytes cut short, and missing.jpg is not there.
func page(t *testing.T, fixture string) string {
	t.Helper()
	dir := t.TempDir()
	photos := filepath.Join(dir, "photos")
	if err := os.MkdirAll(photos, 0o755); err != nil {
		t.Fatal(err)
	}
	var burger bytes.Buffer
	if err := jpeg.Encode(&burger, image.NewRGBA(image.Rect(0, 0, 64, 48)), nil); err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string][]byte{
		"eggs.png":    pngBytes(t),
		"burger.jpg":  burger.Bytes(),
		"corrupt.jpg": burger.Bytes()[:40],
	} {
		if err := os.WriteFile(filepath.Join(photos, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	html, err := os.ReadFile(filepath.Join("testdata", "print", fixture))
	if err != nil {
		t.Fatal(err)
	}
	html = bytes.ReplaceAll(html, []byte("/WORK/"), []byte(dir+"/"))
	path := filepath.Join(dir, fixture)
	if err := os.WriteFile(path, html, 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestPrintStoresThePDFWhenEveryImageLoaded(t *testing.T) {
	chromiumForTest(t)
	fake := newFake(t)
	path := page(t, "whole.html")

	code, out, errOut := invoke(t, "files", "print", path, "--name", "nyc-food-diary.pdf")
	if code != exitOK {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	if len(fake.puts) != 1 {
		t.Fatalf("%d puts", len(fake.puts))
	}
	put := fake.puts[0]
	if !bytes.HasPrefix(put.body, []byte("%PDF-")) {
		t.Fatalf("the server got %d bytes that are not a PDF", len(put.body))
	}
	if put.query["print"] != "1" || put.query["images"] != "3" || put.query["loaded"] != "3" ||
		put.query["from"] != "whole.html" || put.query["name"] != "nyc-food-diary.pdf" {
		t.Errorf("the server was told %v", put.query)
	}
	for _, want := range []string{"artifact-01PUT", "pages", "3 of 3 loaded"} {
		if !strings.Contains(out, want) {
			t.Errorf("print does not say %q:\n%s", want, out)
		}
	}
	if images := pdfImages(t, put.body); images >= 0 && images < 2 {
		t.Errorf("the PDF holds %d raster images; the PNG and the lazy JPEG make 2", images)
	}
}

// pdfImages counts the raster images in a PDF with poppler's pdfimages, or returns
// -1 when the machine has no pdfimages.
func pdfImages(t *testing.T, pdf []byte) int {
	t.Helper()
	tool, err := exec.LookPath("pdfimages")
	if err != nil {
		return -1
	}
	path := filepath.Join(t.TempDir(), "out.pdf")
	if err := os.WriteFile(path, pdf, 0o600); err != nil {
		t.Fatal(err)
	}
	listed, err := exec.Command(tool, "-list", path).Output()
	if err != nil {
		t.Fatalf("pdfimages: %v", err)
	}
	lines := strings.Split(strings.TrimSpace(string(listed)), "\n")
	return max(len(lines)-2, 0)
}

func TestPrintOfAPageWithBrokenImagesStoresNothingAndNamesEach(t *testing.T) {
	chromiumForTest(t)
	fake := newFake(t)
	path := page(t, "broken.html")

	code, _, errOut := invoke(t, "files", "print", path)
	if code != exitRefused {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	if len(fake.puts) != 0 {
		t.Fatalf("a page with broken images was stored: %d puts", len(fake.puts))
	}
	if !strings.Contains(errOut, "3 of 4 images did not load") {
		t.Errorf("stderr does not count the broken images:\n%s", errOut)
	}
	for _, broken := range []string{"photos/missing.jpg",
		"artifact:artifact-01ARZ3NDEKTSV4RRFFQ69G5FAV", "photos/corrupt.jpg"} {
		if !strings.Contains(errOut, broken) {
			t.Errorf("stderr does not name %s:\n%s", broken, errOut)
		}
	}
	if strings.Contains(errOut, "photos/eggs.png") {
		t.Errorf("stderr names an image that loaded:\n%s", errOut)
	}
}

func TestPrintOfAPageWithNoImagesNamesThePDFAfterThePage(t *testing.T) {
	chromiumForTest(t)
	fake := newFake(t)
	path := page(t, "plain.html")

	code, out, errOut := invoke(t, "files", "print", path)
	if code != exitOK {
		t.Fatalf("exited %d: %s", code, errOut)
	}
	if fake.puts[0].query["name"] != "plain.pdf" || !strings.Contains(out, "0 of 0 loaded") {
		t.Errorf("stored as %q, printed:\n%s", fake.puts[0].query["name"], out)
	}
}

func TestPrintOfNoPageIsACommandLineMistake(t *testing.T) {
	newFake(t)
	code, _, errOut := invoke(t, "files", "print", "/nowhere/page.html")
	if code != exitUsage || !strings.Contains(errOut, "no page at") {
		t.Fatalf("exited %d: %s", code, errOut)
	}
}
