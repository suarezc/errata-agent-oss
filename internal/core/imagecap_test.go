package core

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"errata-agent/internal/files"
	"errata-agent/internal/store"
)

func aPhotograph(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, color.RGBA{
				R: uint8((x / 32) * 8), G: uint8((y / 32) * 8), B: 0x40, A: 0xff,
			})
		}
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, img, &jpeg.Options{Quality: 92}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestAPhoneSizedPictureIsCappedForTheModelAndKeptWholeOnTheRecord(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("read the bill", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}

	raw := aPhotograph(t, 5120, 3840)
	kept, err := c.keepArrival("whatsapp", task.ID, Arrival{Bytes: raw, MIME: "image/jpeg"})
	if err != nil {
		t.Fatal(err)
	}

	shown, err := base64.StdEncoding.DecodeString(kept.Base64)
	if err != nil {
		t.Fatal(err)
	}
	config, _, err := image.DecodeConfig(bytes.NewReader(shown))
	if err != nil {
		t.Fatalf("the model's copy will not decode: %v", err)
	}
	if config.Width > ModelImageEdge || config.Height > ModelImageEdge {
		t.Errorf("the model's copy is %dx%d, over the %d cap",
			config.Width, config.Height, ModelImageEdge)
	}

	if config.Width != ModelImageEdge {
		t.Errorf("the long edge is %d, want %d", config.Width, ModelImageEdge)
	}
	if want := 3840 * ModelImageEdge / 5120; config.Height < want-2 || config.Height > want+2 {
		t.Errorf("the short edge is %d, want about %d", config.Height, want)
	}
	if len(shown) >= len(raw) {
		t.Errorf("the model's copy is %d bytes against the original's %d", len(shown), len(raw))
	}

	stored, err := os.ReadFile(filepath.Join(c.Store.DataDir(), kept.Path))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(stored, raw) {
		t.Errorf("the stored artifact is %d bytes, the picture that arrived was %d",
			len(stored), len(raw))
	}
	artifact, err := c.Store.GetArtifact(kept.ArtifactID)
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := artifact.Meta["bytes"].(float64); int(got) != len(raw) {
		t.Errorf("the artifact says %v bytes, the picture was %d", artifact.Meta["bytes"], len(raw))
	}
}

func TestAPictureAlreadySmallEnoughIsPassedThroughUntouched(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("read the sign", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	raw := aPhotograph(t, 800, 600)
	kept, err := c.keepArrival("whatsapp", task.ID, Arrival{Bytes: raw, MIME: "image/jpeg"})
	if err != nil {
		t.Fatal(err)
	}
	if kept.Base64 != base64.StdEncoding.EncodeToString(raw) {
		t.Error("a picture inside the cap was re-encoded")
	}
	if kept.MIME != "image/jpeg" {
		t.Errorf("MIME = %q", kept.MIME)
	}
}

func TestATransparentPNGIsCappedWithoutTurningBlack(t *testing.T) {

	img := image.NewRGBA(image.Rect(0, 0, 3000, 2000))
	for y := 0; y < 2000; y++ {
		for x := 0; x < 3000; x++ {
			img.SetRGBA(x, y, color.RGBA{})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	shown, kind := modelCopy(out.Bytes(), "image/png")
	if kind != "image/jpeg" {
		t.Fatalf("a scaled copy is %q, want image/jpeg", kind)
	}
	decoded, err := jpeg.Decode(bytes.NewReader(shown))
	if err != nil {
		t.Fatal(err)
	}
	r, g, b, _ := decoded.At(10, 10).RGBA()
	if r < 0xf000 || g < 0xf000 || b < 0xf000 {
		t.Errorf("transparent became %v/%v/%v, want white", r>>8, g>>8, b>>8)
	}
}

func TestAPictureThatWillNotDecodeIsKeptAndNotShownToTheModel(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("make the diary", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	good := aPhotograph(t, 800, 600)
	for name, raw := range map[string][]byte{
		"not an image":    []byte("not an image at all"),
		"cut off jpeg":    good[:len(good)/2],
		"jpeg magic only": append([]byte{0xff, 0xd8, 0xff, 0xe0}, bytes.Repeat([]byte{0x41}, 64)...),
	} {
		kept, err := c.keepArrival("whatsapp", task.ID, Arrival{Bytes: raw, MIME: "image/jpeg"})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if kept.Shown || kept.Base64 != "" {
			t.Errorf("%s: bytes that do not decode were shown to the model", name)
		}
		if kept.Unreadable == "" {
			t.Errorf("%s: nothing says why the picture could not be read", name)
		}
		line := arrivedLine(kept)
		if !strings.Contains(line, "unreadable=") || !strings.Contains(line, kept.ArtifactID) {
			t.Errorf("%s: the arrival line is %s", name, line)
		}
		stored, err := os.ReadFile(filepath.Join(c.Store.DataDir(), kept.Path))
		if err != nil || !bytes.Equal(stored, raw) {
			t.Errorf("%s: the bytes that arrived were not kept whole: %v", name, err)
		}
		artifact, err := c.Store.GetArtifact(kept.ArtifactID)
		if err != nil {
			t.Fatal(err)
		}
		if artifact.Meta["unreadable"] == nil {
			t.Errorf("%s: the artifact does not record why", name)
		}
	}
}

func TestAPictureWithinTheEdgeButPastWhatTheProviderTakesIsReencoded(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("read the screenshot", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 1500, 1500))
	noise := rand.New(rand.NewSource(1))
	for i := range img.Pix {
		img.Pix[i] = byte(noise.Intn(256))
		if i%4 == 3 {
			img.Pix[i] = 0xff
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		t.Fatal(err)
	}
	if out.Len() <= files.PictureBytes {
		t.Fatalf("the test picture is %d bytes, not past the provider's limit", out.Len())
	}
	kept, err := c.keepArrival("imessage", task.ID, Arrival{Bytes: out.Bytes(), MIME: "image/png"})
	if err != nil {
		t.Fatal(err)
	}
	shown, err := base64.StdEncoding.DecodeString(kept.Base64)
	if err != nil || !kept.Shown {
		t.Fatalf("the picture was not shown: %v", err)
	}
	if len(shown) > files.PictureBytes || kept.MIME != "image/jpeg" {
		t.Errorf("the model's copy is %d bytes of %s", len(shown), kept.MIME)
	}
}

func TestAVideoIsKeptWholeAndNamedToTheModel(t *testing.T) {
	c := loop(t)
	task, err := c.Store.CreateTask("watch the clip", store.Constraints{})
	if err != nil {
		t.Fatal(err)
	}
	raw := bytes.Repeat([]byte{0, 0, 0, 0x20, 'f', 't', 'y', 'p'}, 6<<20/8)
	kept, err := c.keepArrival("imessage", task.ID, Arrival{Bytes: raw, MIME: "video/mp4"})
	if err != nil {
		t.Fatal(err)
	}
	if kept.Shown || kept.ArtifactID == "" {
		t.Fatalf("kept = %+v", kept)
	}
	stored, err := os.ReadFile(filepath.Join(c.Store.DataDir(), kept.Path))
	if err != nil || !bytes.Equal(stored, raw) {
		t.Errorf("the video was not kept whole: %v", err)
	}
	if line := arrivedLine(kept); !strings.Contains(line, `kind="video/mp4"`) ||
		!strings.Contains(line, kept.ArtifactID) {
		t.Errorf("the arrival line is %s", line)
	}
}
