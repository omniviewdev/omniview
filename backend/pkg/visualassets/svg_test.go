package visualassets

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSVGRasterizesToTransparentSquarePreservingAspect(t *testing.T) {
	d, err := Open(t.TempDir())
	require.NoError(t, err)
	defer d.Close()
	// A full-bleed 2:1 drawing occupies the middle half of the square.
	asset, err := d.Put(t.Context(), "wide.svg", []byte(`<?xml version="1.0" encoding="UTF-8"?>
<svg xmlns="http://www.w3.org/2000/svg" xmlns:sodipodi="http://sodipodi.sourceforge.net/DTD/sodipodi-0.dtd" viewBox="10 10 200 100">
  <metadata><sodipodi:namedview/></metadata>
  <rect x="10" y="10" width="200" height="100" fill="#ff0000"/>
  <path d="M10 10 a 5 5 0 1 0 10 0" stroke="#000" stroke-width="2" stroke-linecap="round" fill="none"/>
</svg>`), Side)
	require.NoError(t, err)
	picture, err := png.Decode(bytes.NewReader(stored(t, d, asset.ID)))
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, Side, Side), picture.Bounds())
	alpha := func(x, y int) uint32 { _, _, _, a := picture.At(x, y).RGBA(); return a }
	require.Zero(t, alpha(Side/2, 2), "above the drawing is transparent")
	require.Zero(t, alpha(Side/2, Side-3), "below the drawing is transparent")
	require.NotZero(t, alpha(Side/2, Side/2))
	r, g, _, _ := picture.At(Side-2, Side/2).RGBA()
	require.Greater(t, r, g, "the viewBox origin maps to the square, not off canvas")

	again, err := d.Put(t.Context(), "", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="10 10 200 100"><rect x="10" y="10" width="200" height="100" fill="#ff0000"/><path d="M10 10 a 5 5 0 1 0 10 0" stroke="#000" stroke-width="2" stroke-linecap="round" fill="none"/></svg>`), Side)
	require.NoError(t, err)
	require.Equal(t, asset.ID, again.ID, "dropped metadata does not change the stored image")
}

func TestSVGWithoutViewBoxUsesItsSize(t *testing.T) {
	d, err := Open(t.TempDir())
	require.NoError(t, err)
	defer d.Close()
	_, err = d.Put(t.Context(), "a.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" width="24" height="24"><circle cx="12" cy="12" r="10"/></svg>`), Side)
	require.NoError(t, err)
	_, err = d.Put(t.Context(), "b.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><circle cx="12" cy="12" r="10"/></svg>`), Side)
	require.ErrorIs(t, err, ErrInvalidImage)
	_, err = d.Put(t.Context(), "c.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><text>only text</text></svg>`), Side)
	require.ErrorIs(t, err, ErrInvalidImage, "nothing visible is drawn")
}

func TestSVGRefusesActiveAndExternalContent(t *testing.T) {
	const open = `<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" viewBox="0 0 24 24">`
	const shape = `<rect width="24" height="24"/>`
	for name, body := range map[string]string{
		"script":            open + `<script>alert(1)</script>` + shape + `</svg>`,
		"script in dropped": open + `<metadata><script>alert(1)</script></metadata>` + shape + `</svg>`,
		"event handler":     `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" onload="alert(1)">` + shape + `</svg>`,
		"event on shape":    open + `<rect width="24" height="24" onclick="alert(1)"/></svg>`,
		"foreignObject":     open + `<foreignObject><div xmlns="http://www.w3.org/1999/xhtml">x</div></foreignObject>` + shape + `</svg>`,
		"xhtml":             open + `<div xmlns="http://www.w3.org/1999/xhtml"/>` + shape + `</svg>`,
		"external image":    open + `<image href="https://tracker.example/pixel.png"/>` + shape + `</svg>`,
		"external use":      open + `<use href="https://evil.example/sprite.svg#a"/>` + shape + `</svg>`,
		"xlink external":    open + `<use xlink:href="file:///etc/passwd#a"/>` + shape + `</svg>`,
		"javascript href":   open + `<a href="javascript:alert(1)">` + shape + `</a></svg>`,
		"external fill":     open + `<rect width="24" height="24" fill="url(https://evil.example/g.svg#x)"/></svg>`,
		"style url":         open + `<rect width="24" height="24" style="fill: URL( 'http://evil.example/x' )"/></svg>`,
		"style import":      open + `<style>@import url(https://evil.example/a.css);</style>` + shape + `</svg>`,
		"data url":          open + `<rect width="24" height="24" fill="url(data:image/svg+xml;base64,AAAA)"/></svg>`,
		"animation":         open + `<rect width="24" height="24"><set attributeName="fill" to="red"/></rect></svg>`,
		"entity expansion":  `<?xml version="1.0"?><!DOCTYPE svg [<!ENTITY a "aaaaaaaaaa"><!ENTITY b "&a;&a;&a;&a;&a;">]>` + open + shape + `</svg>`,
		"external DTD":      `<!DOCTYPE svg SYSTEM "http://evil.example/x.dtd">` + open + shape + `</svg>`,
		"stylesheet PI":     `<?xml-stylesheet href="http://evil.example/a.css"?>` + open + shape + `</svg>`,
		"foreign charset":   `<?xml version="1.0" encoding="UTF-7"?>` + open + shape + `</svg>`,
	} {
		_, err := sanitizeSVG([]byte(body))
		require.ErrorIs(t, err, ErrUnsafe, name)
	}
}

func TestSVGGradientIsKnownWhereverItStands(t *testing.T) {
	const gradient = `<defs><linearGradient id="g" x1="0" y1="0" x2="24" y2="0" gradientUnits="userSpaceOnUse"><stop stop-color="#f00"/><stop offset="1" stop-color="#00f"/></linearGradient></defs>`
	const shape = `<g><path d="M0 0h24v24H0z" fill="url(#g)"/></g>`
	const open, end = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">`, `</svg>`
	before, err := rasterizeSVG([]byte(open+gradient+shape+end), Side)
	require.NoError(t, err)
	after, err := rasterizeSVG([]byte(open+shape+gradient+end), Side)
	require.NoError(t, err)
	require.Equal(t, before, after)
}

func TestSVGKeepsNothingOfAPlainDoctype(t *testing.T) {
	const shape = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24"><rect width="24" height="24"/></svg>`
	want, err := sanitizeSVG([]byte(shape))
	require.NoError(t, err)
	for _, doctype := range []string{`<!DOCTYPE svg>`, `<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd">`} {
		clean, refused := sanitizeSVG([]byte(`<?xml version="1.0" encoding="utf-8"?>` + "\n" + doctype + shape))
		require.NoError(t, refused, doctype)
		require.Equal(t, string(want), string(clean))
	}
	for _, doctype := range []string{
		`<!DOCTYPE html>`, `<!DOCTYPE svg SYSTEM "file:///etc/passwd">`,
		`<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "https://evil.dev/svg11.dtd">`,
		`<!DOCTYPE svg PUBLIC "-//W3C//DTD SVG 1.1//EN" "http://www.w3.org/Graphics/SVG/1.1/DTD/svg11.dtd" [<!ENTITY a "b">]>`,
	} {
		_, refused := sanitizeSVG([]byte(doctype + shape))
		require.ErrorIs(t, refused, ErrUnsafe, doctype)
	}
}

func TestSVGRefusesStructuralBombsAndNonSVG(t *testing.T) {
	const open = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24">`
	for name, test := range map[string]struct {
		body string
		err  error
	}{
		"too many elements": {open + strings.Repeat(`<rect width="1" height="1"/>`, maxSVGElements) + `</svg>`, ErrTooLarge},
		"too deep":          {open + strings.Repeat(`<g>`, maxSVGDepth) + strings.Repeat(`</g>`, maxSVGDepth) + `</svg>`, ErrTooLarge},
		"use fan-out":       {open + `<defs><rect id="r" width="1" height="1"/></defs>` + strings.Repeat(`<use href="#r"/>`, maxSVGUses+1) + `</svg>`, ErrTooLarge},
		"html root":         {`<html><body/></html>`, ErrInvalidImage},
		"two roots":         {open + `</svg><svg/>`, ErrInvalidImage},
		"unclosed":          {open + `<rect>`, ErrInvalidImage},
		"undefined entity":  {open + `&nbsp;</svg>`, ErrInvalidImage},
	} {
		_, err := sanitizeSVG([]byte(test.body))
		require.ErrorIs(t, err, test.err, name)
	}
}

func TestSVGSanitizerKeepsOnlyDrawnContent(t *testing.T) {
	clean, err := sanitizeSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" xmlns:inkscape="http://www.inkscape.org/namespaces/inkscape" viewBox="0 0 24 24" inkscape:version="1.0" data-x="1">
<defs><linearGradient id="g"><stop offset="0" stop-color="#fff"/></linearGradient></defs>
<g inkscape:label="Layer"><path d="M0 0h24v24z" fill="url(#g)" stroke-dasharray="0.001" style="stroke-dashoffset:1;fill-rule:evenodd;behavior:x"/></g>
<use href="#g"/><clipPath id="c"><rect width="1" height="1"/></clipPath></svg>`))
	require.NoError(t, err)
	text := string(clean)
	for _, gone := range []string{"inkscape", "data-x", "dash", "behavior", "clipPath"} {
		require.NotContains(t, text, gone)
	}
	for _, kept := range []string{`fill="url(#g)"`, `style="fill-rule:evenodd"`, `<use href="#g">`, `stop-color="#fff"`} {
		require.Contains(t, text, kept)
	}
}
