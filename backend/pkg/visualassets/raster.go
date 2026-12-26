package visualassets

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"math"
	"path"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"
	xdraw "golang.org/x/image/draw"
	"golang.org/x/image/math/fixed"
	"golang.org/x/image/riff"
	"golang.org/x/image/vp8"
	"golang.org/x/image/vp8l"
	"golang.org/x/image/webp"
)

const (
	// MaxInputBytes bounds an uploaded or packed image, and every SVG, before any parsing.
	MaxInputBytes = 256 << 10
	// maxBitmapBytes bounds a bitmap: the logos that publishers serve are often far larger than an icon.
	maxBitmapBytes = 2 << 20
	// Side is the largest stored side; an SVG fills a Side×Side transparent square.
	Side = 64
	// A bitmap is decoded only within these dimensions (decompression bombs inflate
	// a few kilobytes into gigabytes of pixels).
	maxBitmapSide   = 4096
	maxBitmapPixels = 12 << 20
	// One SVG may cost this many lines and rows, and this much time from the first shape to the start of the last.
	maxDrawingWork = 1 << 24
	maxDrawing     = 500 * time.Millisecond
)

var (
	// ErrUnsupported is returned for input of any other type, or of another type than its name says.
	ErrUnsupported = errors.New("only PNG, JPEG, WebP, GIF and SVG images are accepted")
	// ErrTooLarge is returned when the input bytes, pixels or SVG structure exceed the bounds.
	ErrTooLarge = errors.New("image is too large")
	// ErrInvalidImage is returned for undecodable, empty or malformed images.
	ErrInvalidImage = errors.New("image is invalid")
	// ErrUnsafe is returned for an SVG with active or external content.
	ErrUnsafe = errors.New("SVG contains active or external content")
)

// bitmap is a type of image that is decoded: how its bytes begin, and the extensions its files have.
type bitmap struct {
	begins     func(data []byte) bool
	extensions []string
	config     func(io.Reader) (image.Config, error)
	decode     func(io.Reader) (image.Image, error)
}

//nolint:gochecknoglobals // It guards the memory of the process.
var decoding sync.Mutex

func startsWith(signatures ...string) func([]byte) bool {
	return func(data []byte) bool {
		return slices.ContainsFunc(signatures, func(signature string) bool { return bytes.HasPrefix(data, []byte(signature)) })
	}
}

//nolint:gochecknoglobals // A constant table. The decoders are named here, so that none that another package registers is ever used.
var bitmaps = [...]bitmap{
	{startsWith("\x89PNG\r\n\x1a\n"), []string{".png"}, png.DecodeConfig, png.Decode},
	{startsWith("\xff\xd8\xff"), []string{".jpg", ".jpeg"}, jpeg.DecodeConfig, decodeJPEG},
	{startsWith("GIF87a", "GIF89a"), []string{".gif"}, gif.DecodeConfig, gif.Decode}, // the first picture alone
	{func(data []byte) bool {
		const kind = 8 // after "RIFF" and the size
		return bytes.HasPrefix(data, []byte("RIFF")) && len(data) > kind && bytes.HasPrefix(data[kind:], []byte("WEBP"))
	}, []string{".webp"}, webpFrameConfig, webp.Decode},
}

// normalize turns an image into the stored PNG: decoded, bounded, scaled to at
// most Side and re-encoded, so no publisher bytes or ancillary chunks survive.
// The bytes say the type; the name's extension, when it has one, must agree.
func normalize(name string, data []byte) ([]byte, error) {
	ext := strings.ToLower(path.Ext(name))
	for _, kind := range bitmaps {
		if kind.begins(data) {
			if ext != "" && !slices.Contains(kind.extensions, ext) {
				return nil, ErrUnsupported
			}
			return normalizeBitmap(kind, data)
		}
	}
	if !looksLikeSVG(data) || (ext != "" && ext != ".svg") {
		return nil, ErrUnsupported
	}
	if len(data) > MaxInputBytes {
		return nil, ErrTooLarge
	}
	return rasterizeSVG(data)
}

// webpFrameConfig answers the size of the frame that is decoded. The size of an extended file's canvas, which is what
// webp.DecodeConfig answers, may be another one than its frame has.
func webpFrameConfig(from io.Reader) (image.Config, error) {
	_, chunks, err := riff.NewReader(from)
	if err != nil {
		return image.Config{}, err
	}
	for {
		id, size, chunk, end := chunks.Next()
		if end != nil {
			return image.Config{}, end
		}
		switch string(id[:]) {
		case "VP8 ":
			decoder := vp8.NewDecoder()
			decoder.Init(chunk, int(size))
			header, wrong := decoder.DecodeFrameHeader()
			return image.Config{ColorModel: color.YCbCrModel, Width: header.Width, Height: header.Height}, wrong
		case "VP8L":
			return vp8l.DecodeConfig(chunk)
		}
	}
}

// decodeJPEG refuses a file of very many scans: each one is a pass over the whole picture, however few bytes it has.
func decodeJPEG(from io.Reader) (image.Image, error) {
	data, err := io.ReadAll(from)
	if err != nil {
		return nil, err
	}
	const maxScans = 64
	if bytes.Count(data, []byte("\xff\xda")) > maxScans {
		return nil, ErrTooLarge
	}
	return jpeg.Decode(bytes.NewReader(data))
}

func looksLikeSVG(data []byte) bool {
	trimmed := bytes.TrimLeft(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf")), " \t\r\n")
	return bytes.HasPrefix(trimmed, []byte("<"))
}

func normalizeBitmap(kind bitmap, data []byte) ([]byte, error) {
	if len(data) > maxBitmapBytes {
		return nil, ErrTooLarge
	}
	config, err := kind.config(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidImage, err)
	}
	if config.Width <= 0 || config.Height <= 0 {
		return nil, ErrInvalidImage
	}
	if config.Width > maxBitmapSide || config.Height > maxBitmapSide || config.Width*config.Height > maxBitmapPixels {
		return nil, ErrTooLarge
	}
	// The largest ones take tens of megabytes while they are decoded, so there is one at a time.
	decoding.Lock()
	defer decoding.Unlock()
	decoded, err := kind.decode(bytes.NewReader(data))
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
	scanner := &boundedScanner{Scanner: rasterx.NewScannerGV(Side, Side, canvas, canvas.Bounds()), until: time.Now().Add(maxDrawing), at: fixed.P(0, 0), work: 0}
	icon.Draw(rasterx.NewDasher(Side, Side, scanner), 1)
	pixels := image.NewNRGBA(canvas.Bounds())
	xdraw.Draw(pixels, pixels.Bounds(), canvas, canvas.Bounds().Min, xdraw.Src)
	return encode(pixels)
}

// boundedScanner bounds the work of one drawing. A few bytes can describe a curve or a line of any length, and the
// rasterizer walks every row that a line crosses, also far outside of the picture.
type boundedScanner struct {
	rasterx.Scanner
	until time.Time
	at    fixed.Point26_6
	work  int
}

func (s *boundedScanner) Start(at fixed.Point26_6) {
	s.at = near(at)
	s.Scanner.Start(s.at)
}

func (s *boundedScanner) Line(to fixed.Point26_6) {
	const line = 16 // what a line costs beside its rows
	to = near(to)
	s.work += line + max(to.Y-s.at.Y, s.at.Y-to.Y).Ceil()
	if s.work > maxDrawingWork {
		panic("the drawing is too complex") // rasterizeSVG recovers it
	}
	s.at = to
	s.Scanner.Line(to)
}

func (s *boundedScanner) Draw() {
	if time.Now().After(s.until) {
		panic("the drawing takes too long") // rasterizeSVG recovers it
	}
	s.Scanner.Draw()
}

// near moves a point that is far outside of the picture nearer to it.
func near(p fixed.Point26_6) fixed.Point26_6 {
	const far = 16 * Side
	inside := func(v fixed.Int26_6) fixed.Int26_6 { return min(max(v, fixed.I(-far)), fixed.I(far)) }
	return fixed.Point26_6{X: inside(p.X), Y: inside(p.Y)}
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
