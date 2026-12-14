package files

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"

	_ "image/gif"
	_ "image/png"
)

const (
	ModelEdge    = 1568
	ModelQuality = 80

	// PictureBytes is the most a picture shown to the model may weigh.
	PictureBytes = 5 << 20
)

// ModelCopy returns the picture unchanged when it is within ModelEdge or cannot be
// read, and otherwise a JPEG scaled to ModelEdge on the long edge.
func ModelCopy(raw []byte, contentType string) ([]byte, string) {
	config, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return raw, contentType
	}
	if config.Width <= ModelEdge && config.Height <= ModelEdge {
		return raw, contentType
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return raw, contentType
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, Downscale(src, ModelEdge),
		&jpeg.Options{Quality: ModelQuality}); err != nil {
		return raw, contentType
	}
	if out.Len() >= len(raw) {
		return raw, contentType
	}
	return out.Bytes(), "image/jpeg"
}

// ErrNotAPicture means the bytes are not a PNG, JPEG or GIF that decodes whole.
var ErrNotAPicture = errors.New("not a picture that decodes")

type Picture struct {
	Data   []byte
	Type   string
	Width  int
	Height int
}

// Viewable decodes the whole picture, so a truncated file fails here, and returns a
// PNG or JPEG within ModelEdge and PictureBytes.
func Viewable(raw []byte) (Picture, error) {
	kind := Detect(raw)
	switch kind.Type {
	case "image/png", "image/jpeg", "image/gif":
	default:
		return Picture{}, fmt.Errorf("%w: the bytes are %s", ErrNotAPicture, describe(kind))
	}
	src, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return Picture{}, fmt.Errorf("%w: the bytes start as %s and do not decode: %v",
			ErrNotAPicture, kind.Type, err)
	}
	bounds := src.Bounds()
	out := Picture{Data: raw, Type: kind.Type, Width: bounds.Dx(), Height: bounds.Dy()}
	if kind.Type != "image/gif" && out.Width <= ModelEdge && out.Height <= ModelEdge &&
		len(raw) <= PictureBytes {
		return out, nil
	}
	scaled := src
	if out.Width > ModelEdge || out.Height > ModelEdge {
		scaled = Downscale(src, ModelEdge)
	}
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, flatten(scaled), &jpeg.Options{Quality: ModelQuality}); err != nil {
		return Picture{}, err
	}
	b := scaled.Bounds()
	return Picture{Data: buf.Bytes(), Type: "image/jpeg", Width: b.Dx(), Height: b.Dy()}, nil
}

func describe(kind Kind) string {
	if kind.Type == "" {
		return kind.Class
	}
	return kind.Type
}

// flatten puts a picture with transparency on white, as Downscale does.
func flatten(src image.Image) image.Image {
	switch src.(type) {
	case *image.RGBA, *image.YCbCr, *image.Gray:
		return src
	}
	bounds := src.Bounds()
	dst := image.NewRGBA(bounds)
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			r, g, b, a := src.At(x, y).RGBA()
			dst.SetRGBA(x, y, color.RGBA{
				R: uint8(min(uint64(r)+uint64(0xffff-a), 0xffff) >> 8),
				G: uint8(min(uint64(g)+uint64(0xffff-a), 0xffff) >> 8),
				B: uint8(min(uint64(b)+uint64(0xffff-a), 0xffff) >> 8),
				A: 0xff,
			})
		}
	}
	return dst
}

// Downscale averages each block of source pixels onto white, so transparency does
// not turn black in a JPEG.
func Downscale(src image.Image, edge int) image.Image {
	bounds := src.Bounds()
	w, h := bounds.Dx(), bounds.Dy()
	dw, dh := edge, edge
	if w >= h {
		dh = (h*edge + w/2) / w
	} else {
		dw = (w*edge + h/2) / h
	}
	if dw < 1 {
		dw = 1
	}
	if dh < 1 {
		dh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		y0, y1 := bounds.Min.Y+y*h/dh, bounds.Min.Y+(y+1)*h/dh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < dw; x++ {
			x0, x1 := bounds.Min.X+x*w/dw, bounds.Min.X+(x+1)*w/dw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, b, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					sr, sg, sb, sa := src.At(sx, sy).RGBA()
					r += uint64(sr) + uint64(0xffff-sa)
					g += uint64(sg) + uint64(0xffff-sa)
					b += uint64(sb) + uint64(0xffff-sa)
					n++
				}
			}
			dst.SetRGBA(x, y, color.RGBA{
				R: uint8(min(r/n, 0xffff) >> 8),
				G: uint8(min(g/n, 0xffff) >> 8),
				B: uint8(min(b/n, 0xffff) >> 8),
				A: 0xff,
			})
		}
	}
	return dst
}
