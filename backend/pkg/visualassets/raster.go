package visualassets

import (
	"bytes"
	"context"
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
	// PictureSide is Side of a picture, which is drawn at up to 40 pixels, twice that on a dense screen.
	PictureSide = 128
	// A bitmap is decoded only within these dimensions (decompression bombs inflate
	// a few kilobytes into gigabytes of pixels).
	maxBitmapSide = 2048
	// One of a stranger may have these, and is then decoded in a process of its own. The logo of cert-manager has 3063.
	maxApartSide = 4096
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
	errForApart     = fmt.Errorf("%w for this process", ErrTooLarge)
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

// Untrusted turns an image of a stranger, which a person chose or a server sent,
// into a PNG as normalize does. An SVG is drawn in a process of its own, and so is a large bitmap.
// side is the largest side of the PNG: Side or PictureSide.
func Untrusted(ctx context.Context, name string, data []byte, side int) ([]byte, error) {
	out, err := normalizeWith(name, data, side, func(svg []byte) ([]byte, error) {
		// What is refused by its form needs no process.
		if _, err := sanitizeSVG(svg); err != nil {
			return nil, err
		}
		return drawApart(ctx, svg, side)
	})
	if errors.Is(err, errForApart) {
		return drawApart(ctx, data, side)
	}
	return out, err
}

// normalize turns an image into the stored PNG: decoded, bounded, scaled to at
// most side and re-encoded, so no publisher bytes or ancillary chunks survive.
// The bytes say the type; the name's extension, when it has one, must agree.
func normalize(name string, data []byte, side int) ([]byte, error) {
	return normalizeWith(name, data, side, func(svg []byte) ([]byte, error) { return rasterizeSVG(svg, side) })
}

func normalizeWith(name string, data []byte, side int, draw func([]byte) ([]byte, error)) ([]byte, error) {
	ext := strings.ToLower(path.Ext(name))
	for _, kind := range bitmaps {
		if kind.begins(data) {
			if ext != "" && !slices.Contains(kind.extensions, ext) {
				return nil, ErrUnsupported
			}
			return normalizeBitmap(kind, data, maxBitmapSide, side)
		}
	}
	if !looksLikeSVG(data) || (ext != "" && ext != ".svg") {
		return nil, ErrUnsupported
	}
	if len(data) > MaxInputBytes {
		return nil, ErrTooLarge
	}
	return draw(data)
}

// webpFrameConfig answers the largest size that is decoded: that of the canvas or that of the frame, which a file can say
// differently.
func webpFrameConfig(from io.Reader) (image.Config, error) {
	_, chunks, err := riff.NewReader(from)
	if err != nil {
		return image.Config{}, err
	}
	var canvas image.Point
	for {
		id, size, chunk, end := chunks.Next()
		if end != nil {
			return image.Config{}, end
		}
		switch string(id[:]) {
		case "VP8X":
			// The decoder unpacks the transparency at the size of the canvas, whatever size the frame has.
			var extended [10]byte
			if _, wrong := io.ReadFull(chunk, extended[:]); wrong != nil {
				return image.Config{}, wrong
			}
			side := func(low []byte) int { return 1 + int(low[0]) + int(low[1])<<8 + int(low[2])<<16 }
			canvas = image.Pt(side(extended[4:]), side(extended[7:]))
		case "VP8 ":
			decoder := vp8.NewDecoder()
			decoder.Init(chunk, int(size))
			header, wrong := decoder.DecodeFrameHeader()
			return image.Config{ColorModel: color.YCbCrModel, Width: max(header.Width, canvas.X), Height: max(header.Height, canvas.Y)}, wrong
		case "VP8L":
			config, wrong := vp8l.DecodeConfig(chunk)
			config.Width, config.Height = max(config.Width, canvas.X), max(config.Height, canvas.Y)
			return config, wrong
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

//nolint:nonamedreturns // The deferred recover replaces the result of a decoder that panicked.
func normalizeBitmap(kind bitmap, data []byte, limit, side int) (out []byte, err error) {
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
	if longest := max(config.Width, config.Height); longest > maxApartSide {
		return nil, ErrTooLarge
	} else if longest > limit {
		return nil, errForApart
	}
	// The largest ones take tens of megabytes while they are decoded, so there is one at a time.
	decoding.Lock()
	defer decoding.Unlock()
	defer func() {
		if recovered := recover(); recovered != nil {
			out, err = nil, fmt.Errorf("%w: image could not be decoded", ErrInvalidImage)
		}
	}()
	decoded, err := kind.decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidImage, err)
	}
	return encode(shrunk(decoded, side))
}

// shrunk is decoded with sides of at most side.
func shrunk(decoded image.Image, side int) *image.NRGBA {
	bounds := decoded.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if longest := max(width, height); longest > side {
		scale := float64(side) / float64(longest)
		width, height = max(1, int(math.Round(float64(width)*scale))), max(1, int(math.Round(float64(height)*scale)))
	}
	pixels := image.NewNRGBA(image.Rect(0, 0, width, height))
	if width == bounds.Dx() && height == bounds.Dy() {
		xdraw.Draw(pixels, pixels.Bounds(), decoded, bounds.Min, xdraw.Src)
	} else {
		xdraw.CatmullRom.Scale(pixels, pixels.Bounds(), decoded, bounds, xdraw.Src, nil)
	}
	return pixels
}

//nolint:nonamedreturns // The deferred recover replaces the result of a drawing that panicked.
func rasterizeSVG(data []byte, side int) (out []byte, err error) {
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
	length := float64(side)
	scale := length / math.Max(box.W, box.H)
	offsetX, offsetY := (length-box.W*scale)/2, (length-box.H*scale)/2 //nolint:mnd // Half the free space on each side centers the drawing.
	icon.Transform = rasterx.Identity.Translate(offsetX, offsetY).Scale(scale, scale).Translate(-box.X, -box.Y)
	canvas := image.NewRGBA(image.Rect(0, 0, side, side))
	scanner := &boundedScanner{Scanner: rasterx.NewScannerGV(side, side, canvas, canvas.Bounds()), until: time.Now().Add(maxDrawing), at: fixed.P(0, 0), work: 0, far: farOutside * side}
	icon.Draw(rasterx.NewDasher(side, side, scanner), 1)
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
	// far is as far outside of the picture as a point stays.
	far int
}

// farOutside is how many sides of the picture that is.
const farOutside = 16

func (s *boundedScanner) Start(at fixed.Point26_6) {
	s.at = s.near(at)
	s.Scanner.Start(s.at)
}

func (s *boundedScanner) Line(to fixed.Point26_6) {
	const line = 16 // what a line costs beside its rows
	to = s.near(to)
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
func (s *boundedScanner) near(p fixed.Point26_6) fixed.Point26_6 {
	inside := func(v fixed.Int26_6) fixed.Int26_6 { return min(max(v, fixed.I(-s.far)), fixed.I(s.far)) }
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
