package visualassets

import (
	"bytes"
	"context"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"

	xdraw "golang.org/x/image/draw"
)

// A publisher draws a logo for one page, usually a white one. Here it stands on a dark surface as often as on a light one,
// so a logo that would be lost on either gets a plate of the other colour under it.

const (
	plateMargin = 8
	plateRadius = 12
	// What has less contrast than this with a surface is not seen on it.
	seenContrast = 1.35
	// A logo is lost on a surface when less than this share of it is seen there.
	seenShare = 0.45
	// A pixel that is more transparent than this is no part of the drawing.
	drawnAlpha = 0x40
	// A picture with less than this drawn is what is left of an SVG whose parts the rasterizer does not know.
	drawnShare = 0.03
	// A picture this many times as wide as it is high (or the other way round) is a written name. In a row it would be a
	// line of 4 pixels, so it gives way to the icon of the product or of the kind.
	wordShare = 4
)

//nolint:gochecknoglobals,mnd // Two constant colours.
var darkSurface, lightSurface = color.NRGBA{R: 0x1b, G: 0x1d, B: 0x21, A: 0xff}, color.NRGBA{R: 0xff, G: 0xff, B: 0xff, A: 0xff}

// logoOf is the stored PNG of a logo that somebody else published.
func logoOf(ctx context.Context, data []byte) ([]byte, error) {
	normal, err := Untrusted(ctx, "", data, Side)
	if err != nil {
		return nil, err
	}
	decoded, err := png.Decode(bytes.NewReader(normal))
	if err != nil {
		return nil, err
	}
	drawn, onDark, onLight := seen(decoded)
	drawing := trimmed(decoded)
	switch {
	case drawn < drawnShare:
		return nil, fmt.Errorf("%w: next to nothing is drawn", ErrInvalidImage)
	case max(drawing.Bounds().Dx(), drawing.Bounds().Dy()) >= wordShare*min(drawing.Bounds().Dx(), drawing.Bounds().Dy()):
		return nil, fmt.Errorf("%w: a word, not a mark", ErrUnsupported)
	case hasBackground(decoded):
		return normal, nil
	case onDark < seenShare:
		return encode(plated(drawing, lightSurface))
	case onLight < seenShare:
		return encode(plated(drawing, darkSurface))
	case drawing.Bounds() == decoded.Bounds():
		return normal, nil
	}
	out := image.NewNRGBA(image.Rect(0, 0, drawing.Bounds().Dx(), drawing.Bounds().Dy()))
	xdraw.Draw(out, out.Bounds(), drawing, drawing.Bounds().Min, xdraw.Src)
	return encode(out)
}

// trimmed is the part of the picture that has something on it: an empty margin only makes a small logo smaller.
func trimmed(picture image.Image) image.Image {
	var drawn image.Rectangle
	bounds := picture.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			if _, _, _, alpha := picture.At(x, y).RGBA(); alpha != 0 {
				drawn = drawn.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	part, ok := picture.(interface {
		SubImage(r image.Rectangle) image.Image
	})
	if !ok || drawn.Empty() {
		return picture
	}
	return part.SubImage(drawn)
}

// hasBackground reports whether the picture brings a surface of its own: it is opaque in its corners.
func hasBackground(picture image.Image) bool {
	b := picture.Bounds()
	for _, corner := range [...]image.Point{b.Min, {X: b.Max.X - 1, Y: b.Min.Y}, {X: b.Min.X, Y: b.Max.Y - 1}, {X: b.Max.X - 1, Y: b.Max.Y - 1}} {
		if _, _, _, alpha := picture.At(corner.X, corner.Y).RGBA(); alpha < math.MaxUint16/2 {
			return false
		}
	}
	return true
}

// seen is the share of the picture that is drawn, and the shares of that which can be told from the dark and from the
// light surface.
func seen(picture image.Image) (float64, float64, float64) {
	dark, light := luminance(darkSurface), luminance(lightSurface)
	var drawn, onDark, onLight float64
	bounds := picture.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y++ {
		for x := bounds.Min.X; x < bounds.Max.X; x++ {
			at, ok := color.NRGBAModel.Convert(picture.At(x, y)).(color.NRGBA)
			if !ok || at.A < drawnAlpha {
				continue
			}
			drawn++
			own := luminance(at)
			if contrast(own, dark) >= seenContrast {
				onDark++
			}
			if contrast(own, light) >= seenContrast {
				onLight++
			}
		}
	}
	if drawn == 0 {
		return 0, 0, 0
	}
	return drawn / float64(bounds.Dx()*bounds.Dy()), onDark / drawn, onLight / drawn
}

// luminance and contrast are those of WCAG 2.
func luminance(c color.NRGBA) float64 {
	linear := func(channel uint8) float64 {
		v := float64(channel) / math.MaxUint8
		if v <= 0.04045 { //nolint:mnd // The sRGB transfer function.
			return v / 12.92 //nolint:mnd // The sRGB transfer function.
		}
		return math.Pow((v+0.055)/1.055, 2.4) //nolint:mnd // The sRGB transfer function.
	}
	return 0.2126*linear(c.R) + 0.7152*linear(c.G) + 0.0722*linear(c.B)
}

func contrast(a, b float64) float64 {
	const flare = 0.05
	return (max(a, b) + flare) / (min(a, b) + flare)
}

// plated is the picture in the middle of a rounded square of one colour.
func plated(picture image.Image, plate color.NRGBA) *image.NRGBA {
	out := image.NewNRGBA(image.Rect(0, 0, Side, Side))
	for y := range Side {
		for x := range Side {
			if alpha := roundedCover(float64(x), float64(y)); alpha > 0 {
				at := plate
				at.A = uint8(math.Round(alpha * math.MaxUint8))
				out.SetNRGBA(x, y, at)
			}
		}
	}
	const room = Side - 2*plateMargin
	bounds := picture.Bounds()
	scale := room / math.Max(float64(bounds.Dx()), float64(bounds.Dy()))
	width, height := max(1, int(math.Round(float64(bounds.Dx())*scale))), max(1, int(math.Round(float64(bounds.Dy())*scale)))
	left, top := (Side-width)/2, (Side-height)/2 //nolint:mnd // Half of what is left on each side.
	xdraw.CatmullRom.Scale(out, image.Rect(left, top, left+width, top+height), picture, bounds, xdraw.Over, nil)
	return out
}

// roundedCover is how much of the pixel at x, y the rounded square of the whole side covers.
func roundedCover(x, y float64) float64 {
	const half = 0.5
	inward := func(v float64) float64 {
		return math.Max(0, math.Max(plateRadius-(v+half), (v+half)-(Side-plateRadius)))
	}
	return math.Min(1, math.Max(0, plateRadius-math.Hypot(inward(x), inward(y))+half))
}
