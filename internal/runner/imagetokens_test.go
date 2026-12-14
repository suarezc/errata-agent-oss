package runner

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"testing"

	"errata-agent/internal/model"
)

func TestAnImageWeighsItsTilesAndNotItsBytes(t *testing.T) {
	shot := pngOf(t, 1280, 800)
	item := model.ImageItem("", shot, "image/png", "shot.png")

	want := visionBase + visionPerTile*6
	if got := itemChars(item) / 4; got != want {
		t.Errorf("a 1280x800 screenshot weighs %d tokens, want %d", got, want)
	}
	if bytes := len(shot) / 4; bytes <= want*4 {
		t.Fatalf("the fixture is too small to show the difference: %d base64 tokens", bytes)
	}
}

func TestCountingBase64WasOffByAnOrderOfMagnitude(t *testing.T) {
	shot := pngOf(t, 1280, 800)
	asBytes := len(shot) / 4
	asTiles := itemChars(model.ImageItem("", shot, "image/png", "")) / 4
	if asBytes < asTiles*10 {
		t.Errorf("base64 %d tokens against tiles %d: the fixture no longer shows the gap",
			asBytes, asTiles)
	}
}

func TestAnUnreadableImageIsChargedAsOneTile(t *testing.T) {
	junk := base64.StdEncoding.EncodeToString(bytes.Repeat([]byte("x"), 40_000))
	if got := itemChars(model.ImageItem("", junk, "image/png", "")) / 4; got != unreadableImageTokens {
		t.Errorf("an unreadable picture weighs %d tokens, want %d", got, unreadableImageTokens)
	}
}

func TestAnItemWithNoPictureIsItsText(t *testing.T) {
	if got := itemChars(model.Item{Role: model.RoleUser, Text: "twelve chars"}); got != 12 {
		t.Errorf("a twelve-character item weighs %d", got)
	}
}

func TestTheTiling(t *testing.T) {
	for _, c := range []struct {
		name          string
		width, height int
		want          int
	}{
		{"one tile", 512, 512, visionBase + visionPerTile},
		{"a square that comes down to 768", 1024, 1024, visionBase + visionPerTile*4},
		{"bigger than the square it fits in", 4096, 8192, visionBase + visionPerTile*6},
		{"a thumbnail is not scaled up", 100, 100, visionBase + visionPerTile},
	} {
		if got := visionTokens(c.width, c.height); got != c.want {
			t.Errorf("%s (%dx%d) = %d tokens, want %d", c.name, c.width, c.height, got, c.want)
		}
	}
}

func pngOf(t *testing.T, width, height int) string {
	t.Helper()
	canvas := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := 0; y < height; y++ {
		for x := 0; x < width; x++ {
			canvas.Set(x, y, color.RGBA{uint8(x * y), uint8(x ^ y), uint8(x + y), 255})
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, canvas); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(out.Bytes())
}
