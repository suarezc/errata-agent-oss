package files

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os/exec"
	"strings"
	"testing"
)

func pngOf(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 90, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func jpegOf(t *testing.T, w, h int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, w, h)), nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// pdfOf writes a one-page PDF with its cross-reference table at the right offsets.
func pdfOf(text string) []byte {
	stream := fmt.Sprintf("BT /F1 18 Tf 72 700 Td (%s) Tj ET", text)
	objects := []string{
		"<< /Type /Catalog /Pages 2 0 R >>",
		"<< /Type /Pages /Kids [3 0 R] /Count 1 >>",
		"<< /Type /Page /Parent 2 0 R /MediaBox [0 0 612 792] /Contents 4 0 R " +
			"/Resources << /Font << /F1 5 0 R >> >> >>",
		fmt.Sprintf("<< /Length %d >>\nstream\n%s\nendstream", len(stream), stream),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>",
	}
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
	fmt.Fprintf(&b, "trailer\n<< /Size %d /Root 1 0 R >>\nstartxref\n%d\n%%%%EOF\n",
		len(objects)+1, xref)
	return b.Bytes()
}

func TestTheTypeComesFromTheBytesNotTheName(t *testing.T) {
	for _, tc := range []struct {
		what  string
		data  []byte
		class string
		kind  string
	}{
		{"text", []byte("date,place,dollars\n2026-09-20,Sunrise Diner,24\n"), ClassText, "text/plain"},
		{"html", []byte("<!doctype html><html><body>hi</body></html>"), ClassText, "text/html"},
		{"png", pngOf(t, 4, 4), ClassPicture, "image/png"},
		{"jpeg", jpegOf(t, 4, 4), ClassPicture, "image/jpeg"},
		{"pdf", pdfOf("menu"), ClassPDF, "application/pdf"},
		{"corrupt pdf", []byte("%PDF-1.7\nthis is not a PDF body"), ClassPDF, "application/pdf"},
		{"zip", []byte("PK\x03\x04\x14\x00\x00\x00\x08\x00rest of an archive"), ClassUnknown, "application/zip"},
		{"binary", []byte{0x00, 0x01, 0x02, 0xfe, 0xff, 0x10}, ClassUnknown, "application/octet-stream"},
		{"empty", nil, ClassEmpty, ""},
	} {
		got := Detect(tc.data)
		if got.Class != tc.class || !strings.HasPrefix(got.Type, tc.kind) {
			t.Errorf("%s: Detect = %+v, want class %s type %s", tc.what, got, tc.class, tc.kind)
		}
	}
}

func TestReadGivesTextAsText(t *testing.T) {
	got := Read(context.Background(), []byte("Room one, $180.\n"), 1)
	if got.Status != StatusText || got.Text != "Room one, $180.\n" || len(got.Pictures) != 0 {
		t.Fatalf("Read = %+v", got)
	}
}

func TestReadCutsLongTextAndSaysHowLongItWas(t *testing.T) {
	long := strings.Repeat("é", TextLimit)
	got := Read(context.Background(), []byte(long), 1)
	if got.TextBytes != len(long) || len(got.Text) > TextLimit || !strings.HasPrefix(long, got.Text) {
		t.Fatalf("cut to %d of %d, whole %d", len(got.Text), got.TextBytes, len(long))
	}
}

func TestReadGivesAPictureAsThePicture(t *testing.T) {
	for _, raw := range [][]byte{pngOf(t, 40, 30), jpegOf(t, 40, 30)} {
		got := Read(context.Background(), raw, 1)
		if got.Status != StatusPicture || len(got.Pictures) != 1 {
			t.Fatalf("Read = %+v", got)
		}
		if got.Width != 40 || got.Height != 30 {
			t.Errorf("size %dx%d", got.Width, got.Height)
		}
	}
}

func TestABigPictureIsShownWithinTheModelEdge(t *testing.T) {
	got := Read(context.Background(), pngOf(t, 3000, 1000), 1)
	if got.Status != StatusPicture || len(got.Pictures) != 1 {
		t.Fatalf("Read = %+v", got)
	}
	shown := got.Pictures[0]
	config, _, err := image.DecodeConfig(bytes.NewReader(shown.Data))
	if err != nil || config.Width != ModelEdge || shown.Type != "image/jpeg" {
		t.Fatalf("shown %s %dx%d: %v", shown.Type, config.Width, config.Height, err)
	}
}

func TestACorruptPictureAndAnUnknownTypeAreTwoAnswers(t *testing.T) {
	whole := pngOf(t, 40, 40)
	corrupt := Read(context.Background(), whole[:len(whole)/2], 1)
	if corrupt.Status != StatusCorrupt || corrupt.Type != "image/png" || corrupt.Detail == "" {
		t.Errorf("a cut PNG read as %+v", corrupt)
	}
	unknown := Read(context.Background(), []byte("PK\x03\x04\x14\x00\x00\x00\x08\x00an archive"), 1)
	if unknown.Status != StatusUnknown || unknown.Type != "application/zip" {
		t.Errorf("a zip read as %+v", unknown)
	}
	empty := Read(context.Background(), nil, 1)
	if empty.Status != StatusEmpty {
		t.Errorf("no bytes read as %+v", empty)
	}
}

func needPoppler(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"pdfinfo", "pdftotext", "pdftoppm"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on this machine", tool)
		}
	}
}

func TestAPDFReadsAsItsTextAndItsPages(t *testing.T) {
	needPoppler(t)
	got := Read(context.Background(), pdfOf("Cacio e pepe 18 dollars"), 1)
	if got.Status != StatusPDF || got.Pages != 1 {
		t.Fatalf("Read = %+v", got)
	}
	if !strings.Contains(got.Text, "Cacio e pepe 18 dollars") {
		t.Errorf("the text is %q", got.Text)
	}
	if len(got.Pictures) != 1 || got.First != 1 || got.Last != 1 {
		t.Fatalf("pictures %d, pages %d to %d", len(got.Pictures), got.First, got.Last)
	}
	if got.Pictures[0].Type != "image/jpeg" || got.Pictures[0].Width < 600 {
		t.Errorf("the page picture is %s %dx%d", got.Pictures[0].Type,
			got.Pictures[0].Width, got.Pictures[0].Height)
	}
}

func TestACorruptPDFIsCorruptNotUnknown(t *testing.T) {
	needPoppler(t)
	got := Read(context.Background(), []byte("%PDF-1.7\nthis is not a PDF body\n"), 1)
	if got.Status != StatusCorrupt || got.Type != "application/pdf" || got.Detail == "" {
		t.Fatalf("Read = %+v", got)
	}
}

func TestAPageNumberPastTheEndShowsNothingAndSaysSo(t *testing.T) {
	needPoppler(t)
	got := Read(context.Background(), pdfOf("one page"), 3)
	if got.Status != StatusPDF || len(got.Pictures) != 0 || !strings.Contains(got.Detail, "no page 3") {
		t.Fatalf("Read = %+v", got)
	}
}

func TestNamesAreSafeAsOnePathElement(t *testing.T) {
	for in, want := range map[string]string{
		"diary.pdf":           "diary.pdf",
		"../../etc/passwd":    "etc-passwd",
		" .hidden ":           "hidden",
		"Alex — NYC.pdf":      "Alex — NYC.pdf",
		"a/b\\c\x00d":         "a-b-c-d",
		"  spaced   out.txt ": "spaced out.txt",
	} {
		if got := CleanName(in); got != want {
			t.Errorf("CleanName(%q) = %q, want %q", in, got, want)
		}
	}
	if got := Slug("Alex Eats New York — September 2026"); got != "alex-eats-new-york-september-2026" {
		t.Errorf("Slug = %q", got)
	}
}
