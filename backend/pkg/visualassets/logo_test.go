package visualassets

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// A lossless WebP of 1x1, and a header that says the canvas is one pixel while its frame has 16383 on each side.
const onePixelWebP = "UklGRhoAAABXRUJQVlA4TA0AAAAvAAAAEAcQERGIiP4HAA=="

func webpWhoseFrameIsLarger() []byte {
	var out bytes.Buffer
	extended := []byte{0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
	frame := []byte{0x10, 0x00, 0x00, 0x9d, 0x01, 0x2a, 0xff, 0x3f, 0xff, 0x3f, 0, 0, 0, 0}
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
		out, refused := normalize("", data)
		if name == "webp" && refused != nil { // a clear pixel is refused as empty, after it was decoded
			require.ErrorContains(t, refused, "transparent")
			continue
		}
		require.NoError(t, refused, name)
		_, refused = png.Decode(bytes.NewReader(out))
		require.NoError(t, refused, name)
	}
	_, err = normalize("photo.png", asJPEG.Bytes())
	require.ErrorIs(t, err, ErrUnsupported)
}

func TestNormalizeRefusesBombsOfEveryType(t *testing.T) {
	_, err := normalize("", webpWhoseFrameIsLarger())
	require.ErrorIs(t, err, ErrTooLarge, "the frame counts, not the canvas")

	var small bytes.Buffer
	require.NoError(t, jpeg.Encode(&small, image.NewGray(image.Rect(0, 0, 8, 8)), nil))
	many := append(small.Bytes(), bytes.Repeat([]byte("\xff\xda"), 1000)...)
	_, err = normalize("", many)
	require.ErrorIs(t, err, ErrTooLarge, "scans")

	wide := []byte("GIF89a\xff\xff\xff\xff\x00\x00\x00;")
	_, err = normalize("", wide)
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
		_, _ = logoOf([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">` + body + `</svg>`))
		require.Less(t, time.Since(began), 5*time.Second, name)
	}
}

func TestALogoIsSeenOnBothSurfaces(t *testing.T) {
	const drawing = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 8 8"><circle cx="4" cy="4" r="3" fill="%s"/></svg>`
	for fill, plate := range map[string]bool{"#000": true, "#1c1e22": true, "#fff": true, "#f8f8f0": true, "#f60": false, "#06c": false, "#888": false} {
		data := []byte(fmt.Sprintf(drawing, fill))
		plain, err := normalize("", data)
		require.NoError(t, err)
		logo, err := logoOf(data)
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
	plain, err := normalize("", boxed)
	require.NoError(t, err)
	logo, err := logoOf(boxed)
	require.NoError(t, err)
	require.Equal(t, plain, logo)

	_, err = logoOf([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 100 100"><text>Logo</text><circle cx="4" cy="4" r="1"/></svg>`))
	require.ErrorIs(t, err, ErrInvalidImage, "a dot is left of it")
}
