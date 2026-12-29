package visualassets

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"os"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestMain(m *testing.M) {
	if handled, exit := DrawChild(os.Args[1:], os.Stdin, os.Stdout); handled {
		os.Exit(exit)
	}
	// With the race detector a process sleeps for a second before it ends.
	drawingEnvironment = append(drawingEnvironment, "GORACE=atexit_sleep_ms=0")
	os.Exit(m.Run())
}

// A lossless WebP of 1x1.
const onePixelWebP = "UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA=="

func webpOf(canvasWidth, canvasHeight, width, height int) []byte {
	var out bytes.Buffer
	extended := []byte{0x10, 0, 0, 0, byte(canvasWidth - 1), byte((canvasWidth - 1) >> 8), 0, byte(canvasHeight - 1), byte((canvasHeight - 1) >> 8), 0}
	frame := []byte{0x10, 0x00, 0x00, 0x9d, 0x01, 0x2a, byte(width), byte(width >> 8), byte(height), byte(height >> 8), 0, 0, 0, 0}
	chunk := func(id string, data []byte) {
		out.WriteString(id)
		_ = binary.Write(&out, binary.LittleEndian, uint32(len(data)))
		out.Write(data)
	}
	out.WriteString("WEBP")
	chunk("VP8X", extended)
	chunk("VP8 ", frame)
	body := out.Bytes()
	file := binary.LittleEndian.AppendUint32([]byte("RIFF"), uint32(len(body)))
	return append(file, body...)
}

func TestNormalizeReadsTheTypeFromTheBytes(t *testing.T) {
	picture := image.NewPaletted(image.Rect(0, 0, 8, 8), color.Palette{color.NRGBA{R: 200, A: 255}})
	var asJPEG, asGIF bytes.Buffer
	require.NoError(t, jpeg.Encode(&asJPEG, picture, nil))
	require.NoError(t, gif.Encode(&asGIF, picture, nil))
	asWebP, err := base64.StdEncoding.DecodeString(onePixelWebP)
	require.NoError(t, err)
	for name, data := range map[string][]byte{"jpeg": asJPEG.Bytes(), "gif": asGIF.Bytes(), "webp": asWebP} {
		out, refused := normalize("", data, Side)
		if name == "webp" && refused != nil { // a clear pixel is refused as empty, after it was decoded
			require.ErrorContains(t, refused, "transparent")
			continue
		}
		require.NoError(t, refused, name)
		_, refused = png.Decode(bytes.NewReader(out))
		require.NoError(t, refused, name)
	}
	_, err = normalize("photo.png", asJPEG.Bytes(), Side)
	require.ErrorIs(t, err, ErrUnsupported)
}

func TestNormalizeRefusesBombsOfEveryType(t *testing.T) {
	// 104 bytes that take more than a gigabyte: a frame of one pixel on a canvas of 16384 on each side.
	_, err := normalize("", webpOf(16384, 16384, 1, 1), Side)
	require.ErrorIs(t, err, ErrTooLarge, "the transparency has the size of the canvas")
	_, err = normalize("", webpOf(1, 1, 16383, 16383), Side)
	require.ErrorIs(t, err, ErrTooLarge, "the frame counts, not the canvas")

	var small bytes.Buffer
	require.NoError(t, jpeg.Encode(&small, image.NewGray(image.Rect(0, 0, 8, 8)), nil))
	many := append(small.Bytes(), bytes.Repeat([]byte("\xff\xda"), 1000)...)
	_, err = normalize("", many, Side)
	require.ErrorIs(t, err, ErrTooLarge, "scans")

	wide := []byte("GIF89a\xff\xff\xff\xff\x00\x00\x00;")
	_, err = normalize("", wide, Side)
	require.ErrorIs(t, err, ErrTooLarge)
}

// Geometry that a drawing program never writes must not hold a worker.
func TestSVGOfExtremeGeometryEndsSoon(t *testing.T) {
	for name, body := range map[string]string{
		"huge coordinates": `<path d="M0 0L1e30 1e30L-1e30 1e30z"/>`,
		"far away":         `<path d="M0 0` + strings.Repeat("L1e7 1e7L-1e7 -1e7", 5000) + `"/>`,
		"wide stroke":      `<path stroke="#000" stroke-width="1e9" d="M0 0` + strings.Repeat("C1 2 3 4 5 6", 5000) + `"/>`,
		"round joins":      `<path stroke="#000" stroke-width="1e6" stroke-linejoin="round" stroke-linecap="round" d="M0 0` + strings.Repeat("L9 9L1 2", 5000) + `"/>`,
		"large arcs":       `<path d="M0 0` + strings.Repeat("A1e9 1e9 0 1 1 5 5A1e9 1 7 0 1 9 9", 2000) + `"/>`,
		"large circle":     `<circle cx="0" cy="0" r="1e12"/>`,
		"scale":            `<g transform="scale(1e20)"><circle cx="1" cy="1" r="1"/></g>`,
		"gradients":        `<linearGradient id="g">` + strings.Repeat(`<stop offset="0.5" stop-color="#f00"/>`, 2000) + `<stop offset="1"/></linearGradient>` + strings.Repeat(`<rect width="24" height="24" fill="url(#g)"/>`, 2000),
		"not a number":     `<rect width="NaN" height="Inf"/>`,
	} {
		began := time.Now()
		_, _ = logoOf(t.Context(), []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">`+body+`</svg>`))
		require.Less(t, time.Since(began), 5*time.Second, name)
	}
}

func TestALogoIsSeenOnBothSurfaces(t *testing.T) {
	const drawing = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><circle cx="4" cy="4" r="3" fill="%s"/></svg>`
	for fill, plate := range map[string]bool{"#000": true, "#1c1e22": true, "#fff": true, "#f8f8f0": true, "#f60": false, "#06c": false, "#888": false} {
		data := []byte(fmt.Sprintf(drawing, fill))
		plain, err := normalize("", data, Side)
		require.NoError(t, err)
		logo, err := logoOf(t.Context(), data)
		require.NoError(t, err)
		require.NotEqual(t, plain, logo, "trimmed or plated")
		picture, err := png.Decode(bytes.NewReader(logo))
		require.NoError(t, err)
		_, _, _, corner := picture.At(0, 0).RGBA()
		require.Zero(t, corner, "rounded")
		require.Equal(t, plate, picture.Bounds().Dx() == Side, fill)
		if plate { // the plate makes the difference that the drawing does not
			_, dark, light := seen(picture)
			require.Greater(t, max(dark, light), 0.5, fill)
			require.Greater(t, min(dark, light), 0.05, fill)
		}
	}

	// A picture with a surface of its own needs no other.
	boxed := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><rect width="8" height="8" fill="#fff"/><circle cx="4" cy="4" r="1"/></svg>`)
	plain, err := normalize("", boxed, Side)
	require.NoError(t, err)
	logo, err := logoOf(t.Context(), boxed)
	require.NoError(t, err)
	require.Equal(t, plain, logo)

	_, err = logoOf(t.Context(), []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><text>Logo</text><circle cx="4" cy="4" r="1"/></svg>`))
	require.ErrorIs(t, err, ErrInvalidImage, "a dot is left of it")
}

func svgOf(body string) []byte {
	return []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">` + body + `</svg>`)
}

// Files that keep the library busy or make it take a gigabyte while it only reads them.
func TestAnSVGThatTakesTooMuchIsEndedSoon(t *testing.T) {
	uses := func(inner string, levels int) string {
		var out strings.Builder
		out.WriteString(`<defs><g id="u0">` + inner + `</g>`)
		for i := range levels {
			fmt.Fprintf(&out, `<g id="u%d"><use href="#u%d"/></g>`, i+1, i)
		}
		fmt.Fprintf(&out, `</defs><use href="#u%d"/>`, levels)
		return out.String()
	}
	stops := `<linearGradient id="g">` + strings.Repeat(`<stop/>`, maxSVGStops) + `</linearGradient>`
	for name, body := range map[string]string{
		"stops and shapes": stops + uses(strings.Repeat(`<rect width="1" height="1" fill="url(#g)"/>`, 3700), 6),
		"many stops":       `<linearGradient id="g">` + strings.Repeat(`<stop/>`, 1900) + `</linearGradient>` + strings.Repeat(`<rect width="1" height="1" fill="url(#g)"/>`, 1900),
		"long styles":      `<style>.a{transform:` + strings.Repeat(`scale(1)`, 24000) + `}</style>` + strings.Repeat(`<g class="a"/>`, 4000),
		"styles":           `<style>.a{transform:` + strings.Repeat(`scale(1)`, 2000) + `}</style>` + uses(strings.Repeat(`<g class="a"/>`, 4000), 6),
		"transforms":       `<g transform="` + strings.Repeat(`scale(1)`, 25000) + `">` + strings.Repeat(`<rect width="1" height="1"/>`, 1000) + `</g>`,
	} {
		began := time.Now()
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, _ = Untrusted(t.Context(), "", svgOf(body), Side)
		runtime.ReadMemStats(&after)
		require.Less(t, time.Since(began), drawingTime+4*time.Second, name)
		require.Less(t, after.TotalAlloc-before.TotalAlloc, uint64(64<<20), "%s: none of it is taken here", name)
	}
}

// Twenty at once: no more than the places there are, and none of it in this process.
func TestManyHeavySVGsShareTheirPlaces(t *testing.T) {
	heavy := svgOf(`<linearGradient id="g">` + strings.Repeat(`<stop/>`, maxSVGStops) + `</linearGradient>` + strings.Repeat(`<rect width="1" height="1" fill="url(#g)" stroke="url(#g)"/>`, 2040))
	most := 0
	var group sync.WaitGroup
	for range 20 {
		group.Go(func() { _, _ = Untrusted(t.Context(), "", heavy, Side) })
	}
	ended := make(chan struct{})
	go func() { group.Wait(); close(ended) }()
	for {
		most = max(most, len(drawings))
		select {
		case <-ended:
			require.LessOrEqual(t, most, drawingPlaces)
			require.Equal(t, 2, cap(drawings))
			return
		case <-time.After(time.Millisecond):
		}
	}
}

func TestDrawingApartEndsWithTheOneThatAsked(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	stop()
	_, err := Untrusted(ctx, "", svgOf(`<rect width="9" height="9"/>`), Side)
	require.Error(t, err)
	drawn, err := Untrusted(t.Context(), "a.svg", svgOf(`<rect width="9" height="9"/>`), Side)
	require.NoError(t, err)
	here, err := normalize("a.svg", svgOf(`<rect width="9" height="9"/>`), Side)
	require.NoError(t, err)
	require.Equal(t, here, drawn, "drawn as it is drawn here")
	require.Empty(t, drawings)

	handled, _ := DrawChild([]string{"workspace"}, nil, nil)
	require.False(t, handled)
}

func TestAWrittenNameIsNoIcon(t *testing.T) {
	_, err := logoOf(t.Context(), svgOf(`<rect y="10" width="24" height="5" fill="#f60"/>`))
	require.ErrorIs(t, err, ErrUnsupported)
	_, err = logoOf(t.Context(), svgOf(`<rect y="8" width="24" height="8" fill="#f60"/>`))
	require.NoError(t, err)
}

func TestALargeBitmapIsDecodedApart(t *testing.T) {
	large := solidPNG(t, maxBitmapSide+1, 1000)
	_, err := normalize("", large, Side)
	require.ErrorIs(t, err, ErrTooLarge)
	drawn, err := Untrusted(t.Context(), "", large, Side)
	require.NoError(t, err)
	config, err := png.DecodeConfig(bytes.NewReader(drawn))
	require.NoError(t, err)
	require.Equal(t, Side, config.Width)
	require.Equal(t, drawingTimeOfBitmap, drawingTimeOf(large))
	require.Equal(t, drawingTime, drawingTimeOf(svgOf("")))
	_, err = Untrusted(t.Context(), "", pngOf(t, image.NewGray(image.Rect(0, 0, maxApartSide+1, 1))), Side)
	require.ErrorIs(t, err, ErrTooLarge)
}
