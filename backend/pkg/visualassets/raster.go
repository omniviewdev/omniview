package visualassets

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/png"
	"math"
	"path"
	"strings"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	xdraw "golang.org/x/image/draw"
)

const (
	// MaxInputBytes bounds an uploaded, packed or fetched image before any parsing.
	MaxInputBytes = 256 << 10
	// Side is the largest stored side; an SVG fills a Side×Side transparent square.
	Side = 64
	// A PNG is decoded only within these dimensions (decompression bombs inflate
	// a few kilobytes into gigabytes of pixels).
	maxPNGSide   = 1024
	maxPNGPixels = 1 << 20
)

var (
	// ErrUnsupported is returned for input that is neither PNG nor SVG.
	ErrUnsupported = errors.New("only PNG and SVG images are accepted")
	// ErrTooLarge is returned when the input bytes, pixels or SVG structure exceed the bounds.
	ErrTooLarge = errors.New("image is too large")
	// ErrInvalidImage is returned for undecodable, empty or malformed images.
	ErrInvalidImage = errors.New("image is invalid")
	// ErrUnsafe is returned for an SVG with active or external content.
	ErrUnsafe = errors.New("SVG contains active or external content")
)

const pngSignature = "\x89PNG\r\n\x1a\n"

// normalize turns PNG or SVG input into the stored PNG: decoded, bounded,
// scaled to at most Side and re-encoded, so no publisher bytes or ancillary
// chunks survive. The name's extension, when it has one, must agree with the content.
func normalize(name string, data []byte) ([]byte, error) {
	if len(data) > MaxInputBytes {
		return nil, ErrTooLarge
	}
	ext := strings.ToLower(path.Ext(name))
	switch {
	case bytes.HasPrefix(data, []byte(pngSignature)) && (ext == "" || ext == ".png"):
		return normalizePNG(data)
	case looksLikeSVG(data) && (ext == "" || ext == ".svg"):
		return rasterizeSVG(data)
	default:
		return nil, ErrUnsupported
	}
}

func looksLikeSVG(data []byte) bool {
	trimmed := bytes.TrimLeft(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), " \t\r\n")
	return bytes.HasPrefix(trimmed, []byte("<"))
}

func normalizePNG(data []byte) ([]byte, error) {
	config, err := png.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidImage, err)
	}
	if config.Width <= 0 || config.Height <= 0 {
		return nil, ErrInvalidImage
	}
	if config.Width > maxPNGSide || config.Height > maxPNGSide || config.Width*config.Height > maxPNGPixels {
		return nil, ErrTooLarge
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidImage, err)
	}
	bounds := decoded.Bounds()
	width, height := fit(float64(bounds.Dx()), float64(bounds.Dy()), bounds.Dx() > Side || bounds.Dy() > Side)
	pixels := image.NewNRGBA(image.Rect(0, 0, width, height))
	if width == bounds.Dx() && height == bounds.Dy() {
		xdraw.Draw(pixels, pixels.Bounds(), decoded, bounds.Min, xdraw.Src)
	} else {
		xdraw.CatmullRom.Scale(pixels, pixels.Bounds(), decoded, bounds, xdraw.Src, nil)
	}
	return encode(pixels)
}

// fit returns the integer size of w×h scaled to fit Side, or unscaled when !shrink.
func fit(w, h float64, shrink bool) (int, int) {
	if !shrink {
		return int(w), int(h)
	}
	scale := Side / math.Max(w, h)
	return max(1, int(math.Round(w*scale))), max(1, int(math.Round(h*scale)))
}

//nolint:nonamedreturns // The deferred recover replaces the result of a drawing that panicked.
func rasterizeSVG(data []byte) (out []byte, err error) {
	clean, err := sanitizeSVG(data)
	if err != nil {
		return nil, err
	}
	// The rasterizer has no error path for every malformed geometry it meets.
	defer func() {
		if recovered := recover(); recovered != nil {
			out, err = nil, fmt.Errorf("%w: SVG could not be drawn", ErrInvalidImage)
		}
	}()
	icon, err := oksvg.ReadIconStream(bytes.NewReader(clean), oksvg.IgnoreErrorMode)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidImage, err)
	}
	box := icon.ViewBox
	if !(box.W > 0 && box.H > 0) || math.IsInf(box.W, 0) || math.IsInf(box.H, 0) || math.IsNaN(box.X) || math.IsNaN(box.Y) ||
		math.IsInf(box.X, 0) || math.IsInf(box.Y, 0) {
		return nil, fmt.Errorf("%w: SVG has no usable viewBox or size", ErrInvalidImage)
	}
	// Preserve the aspect ratio and center the drawing in a transparent square.
	scale := Side / math.Max(box.W, box.H)
	offsetX, offsetY := (Side-box.W*scale)/2, (Side-box.H*scale)/2 //nolint:mnd // Half the free space on each side centers the drawing.
	icon.Transform = rasterx.Identity.Translate(offsetX, offsetY).Scale(scale, scale).Translate(-box.X, -box.Y)
	canvas := image.NewRGBA(image.Rect(0, 0, Side, Side))
	scanner := rasterx.NewScannerGV(Side, Side, canvas, canvas.Bounds())
	icon.Draw(rasterx.NewDasher(Side, Side, scanner), 1)
	pixels := image.NewNRGBA(canvas.Bounds())
	xdraw.Draw(pixels, pixels.Bounds(), canvas, canvas.Bounds().Min, xdraw.Src)
	return encode(pixels)
}

func encode(pixels *image.NRGBA) ([]byte, error) {
	visible := false
	for i := 3; i < len(pixels.Pix); i += 4 {
		if pixels.Pix[i] != 0 {
			visible = true
			break
		}
	}
	if !visible {
		return nil, fmt.Errorf("%w: image is fully transparent", ErrInvalidImage)
	}
	var out bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.BestCompression, BufferPool: nil}
	if err := encoder.Encode(&out, pixels); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
