package visualassets

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func pngOf(t *testing.T, picture image.Image) []byte {
	t.Helper()
	var out bytes.Buffer
	require.NoError(t, png.Encode(&out, picture))
	return out.Bytes()
}

func solidPNG(t *testing.T, width, height int) []byte {
	t.Helper()
	picture := image.NewNRGBA(image.Rect(0, 0, width, height))
	for i := range picture.Pix {
		picture.Pix[i] = 0xC0
	}
	return pngOf(t, picture)
}

type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	c.mu.Unlock()
}

func stored(t *testing.T, d *Disk, id string) []byte {
	t.Helper()
	data, err := os.ReadFile(d.path(id))
	require.NoError(t, err)
	return data
}

func TestPutIsContentAddressedAndStripsPublisherBytes(t *testing.T) {
	d, err := Open(t.TempDir())
	require.NoError(t, err)
	defer d.Close()
	input := append(solidPNG(t, 4, 2), []byte("publisher trailer")...)

	first, err := d.Put(t.Context(), "logo.png", input, Side)
	require.NoError(t, err)
	second, err := d.Put(t.Context(), "", input, Side)
	require.NoError(t, err)
	require.Equal(t, first, second)
	require.Equal(t, URLPrefix+first.ID+".png", first.URL)

	data := stored(t, d, first.ID)
	digest := sha256.Sum256(data)
	require.Equal(t, hex.EncodeToString(digest[:]), first.ID)
	require.NotContains(t, string(data), "publisher trailer")
	picture, err := png.Decode(bytes.NewReader(data))
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, 4, 2), picture.Bounds())

	found, ok := d.Lookup(first.ID)
	require.True(t, ok)
	require.Equal(t, first, found)
	_, ok = d.Lookup("../" + first.ID)
	require.False(t, ok)
}

func TestPutScalesLargePNGsPreservingAspect(t *testing.T) {
	d, err := Open(t.TempDir())
	require.NoError(t, err)
	defer d.Close()
	asset, err := d.Put(t.Context(), "wide.png", solidPNG(t, 512, 128), Side)
	require.NoError(t, err)
	picture, err := png.Decode(bytes.NewReader(stored(t, d, asset.ID)))
	require.NoError(t, err)
	require.Equal(t, image.Rect(0, 0, Side, Side/4), picture.Bounds())
}

func TestPutRefusesBombsOversizeAndOtherFormats(t *testing.T) {
	d, err := Open(t.TempDir())
	require.NoError(t, err)
	defer d.Close()

	// A few kilobytes that would inflate to 256 MB of pixels: refused from the header alone.
	bomb := pngOf(t, image.NewGray(image.Rect(0, 0, 16384, 1024)))
	require.Less(t, len(bomb), MaxInputBytes)
	_, err = d.Put(t.Context(), "bomb.png", bomb, Side)
	require.ErrorIs(t, err, ErrTooLarge)
	_, err = d.Put(t.Context(), "tall.png", pngOf(t, image.NewGray(image.Rect(0, 0, 1, maxBitmapSide+1))), Side)
	require.ErrorIs(t, err, ErrTooLarge)

	_, err = d.Put(t.Context(), "big.png", append(solidPNG(t, 2, 2), make([]byte, maxBitmapBytes)...), Side)
	require.ErrorIs(t, err, ErrTooLarge)

	_, err = d.Put(t.Context(), "clear.png", pngOf(t, image.NewNRGBA(image.Rect(0, 0, 2, 2))), Side)
	require.ErrorIs(t, err, ErrInvalidImage)

	for name, data := range map[string][]byte{
		"photo.bmp":  []byte("BM\x00\x00"),
		"page":       []byte("no picture"),
		"masked.gif": solidPNG(t, 2, 2),
		"masked.svg": solidPNG(t, 2, 2), // the extension must agree with the content
		"masked.png": []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 1 1"><rect width="1" height="1"/></svg>`),
	} {
		_, err = d.Put(t.Context(), name, data, Side)
		require.ErrorIs(t, err, ErrUnsupported, name)
	}
	truncated := solidPNG(t, 8, 8)
	_, err = d.Put(t.Context(), "cut.png", truncated[:len(truncated)-20], Side)
	require.ErrorIs(t, err, ErrInvalidImage)

	entries, err := os.ReadDir(d.dir)
	require.NoError(t, err)
	require.Empty(t, entries, "a refused image leaves nothing on disk")
}

func TestRetainCollectsUnreferencedAssetsAfterGrace(t *testing.T) {
	dir := t.TempDir()
	c := &clock{now: time.Unix(1_700_000_000, 0)}
	d, err := open(dir, time.Minute, c.Now)
	require.NoError(t, err)
	defer d.Close()
	kept, err := d.Put(t.Context(), "a.png", solidPNG(t, 1, 1), Side)
	require.NoError(t, err)
	orphan, err := d.Put(t.Context(), "b.png", solidPNG(t, 2, 1), Side)
	require.NoError(t, err)

	d.Retain("user", []string{kept.ID, "not-an-id"})
	_, ok := d.Lookup(orphan.ID)
	require.True(t, ok, "a fresh upload survives until it can be committed")

	c.Advance(2 * time.Minute)
	d.Retain("pack:example/icons", nil)
	_, ok = d.Lookup(orphan.ID)
	require.False(t, ok)
	_, err = os.Stat(d.path(orphan.ID))
	require.ErrorIs(t, err, os.ErrNotExist)
	_, ok = d.Lookup(kept.ID)
	require.True(t, ok)

	d.Retain("user", nil)
	_, ok = d.Lookup(kept.ID)
	require.True(t, ok, "a released asset gets its own grace period")
	c.Advance(2 * time.Minute)
	d.Retain("user", nil)
	_, ok = d.Lookup(kept.ID)
	require.False(t, ok)

	// Another root keeps a shared asset alive.
	shared, err := d.Put(t.Context(), "c.png", solidPNG(t, 3, 1), Side)
	require.NoError(t, err)
	d.Retain("user", []string{shared.ID})
	d.Retain("remote", []string{shared.ID})
	d.Retain("user", nil)
	c.Advance(2 * time.Minute)
	d.Retain("user", nil)
	_, ok = d.Lookup(shared.ID)
	require.True(t, ok)
}

func TestReopenKeepsAssetsAndDropsInterruptedWrites(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(dir)
	require.NoError(t, err)
	asset, err := d.Put(t.Context(), "a.png", solidPNG(t, 1, 1), Side)
	require.NoError(t, err)
	d.Close()
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".put-0011"), []byte("partial"), 0o600))

	d, err = Open(dir)
	require.NoError(t, err)
	defer d.Close()
	_, ok := d.Lookup(asset.ID)
	require.True(t, ok)
	_, err = os.Stat(filepath.Join(dir, ".put-0011"))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestMiddlewareServesImmutablePNGsOnly(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(dir)
	require.NoError(t, err)
	defer d.Close()
	asset, err := d.Put(t.Context(), "a.png", solidPNG(t, 1, 1), Side)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(dir, "secret.png"), []byte("x"), 0o600))
	handler := d.Middleware(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTeapot) }))
	serve := func(method, target string) *httptest.ResponseRecorder {
		recorder := httptest.NewRecorder()
		handler.ServeHTTP(recorder, httptest.NewRequest(method, target, nil))
		return recorder
	}

	response := serve(http.MethodGet, asset.URL)
	require.Equal(t, http.StatusOK, response.Code)
	require.Equal(t, "image/png", response.Header().Get("Content-Type"))
	require.Equal(t, "nosniff", response.Header().Get("X-Content-Type-Options"))
	require.Contains(t, response.Header().Get("Cache-Control"), "immutable")
	require.Equal(t, stored(t, d, asset.ID), response.Body.Bytes())

	request := httptest.NewRequest(http.MethodGet, asset.URL, nil)
	request.Header.Set("If-None-Match", `"`+asset.ID+`"`)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	require.Equal(t, http.StatusNotModified, recorder.Code)

	for _, target := range []string{URLPrefix + "secret.png", URLPrefix + "../settings.db", URLPrefix + asset.ID, URLPrefix + hex.EncodeToString(make([]byte, 32)) + ".png"} {
		require.Equal(t, http.StatusNotFound, serve(http.MethodGet, target).Code, target)
	}
	require.Equal(t, http.StatusMethodNotAllowed, serve(http.MethodPost, asset.URL).Code)
	require.Equal(t, http.StatusTeapot, serve(http.MethodGet, "/index.html").Code)
}

func TestSolidPixelsSurviveReencoding(t *testing.T) {
	d, err := Open(t.TempDir())
	require.NoError(t, err)
	defer d.Close()
	picture := image.NewNRGBA(image.Rect(0, 0, 2, 1))
	picture.SetNRGBA(0, 0, color.NRGBA{R: 70, G: 120, B: 80, A: 255})
	asset, err := d.Put(t.Context(), "a.png", pngOf(t, picture), Side)
	require.NoError(t, err)
	decoded, err := png.Decode(bytes.NewReader(stored(t, d, asset.ID)))
	require.NoError(t, err)
	require.Equal(t, color.NRGBA{R: 70, G: 120, B: 80, A: 255}, color.NRGBAModel.Convert(decoded.At(0, 0)))
}

func TestNothingIsCollectedUntilTheUserRootIsRetained(t *testing.T) {
	c := &clock{now: time.Unix(1_700_000_000, 0)}
	d, err := open(t.TempDir(), time.Minute, c.Now, UserRoot)
	require.NoError(t, err)
	defer d.Close()
	upload, err := d.Put(t.Context(), "a.png", solidPNG(t, 1, 1), Side)
	require.NoError(t, err)

	// Packs load before the rules apply: their roots must not sweep the person's images.
	c.Advance(2 * time.Minute)
	d.Retain("pack:example/icons", nil)
	d.Retain("remote", nil)
	_, ok := d.Lookup(upload.ID)
	require.True(t, ok)

	d.Retain(UserRoot, []string{upload.ID})
	_, ok = d.Lookup(upload.ID)
	require.True(t, ok)
	d.Retain(UserRoot, nil)
	c.Advance(2 * time.Minute)
	d.Retain(UserRoot, nil)
	_, ok = d.Lookup(upload.ID)
	require.False(t, ok, "collection runs once the rules in effect are known")
}

// A document that could not be read for long, and is then replaced: what it named has its grace from there.
func TestWhatNothingUsesHasItsGraceFromTheFirstCollection(t *testing.T) {
	c := &clock{now: time.Unix(1_700_000_000, 0)}
	d, err := open(t.TempDir(), time.Minute, c.Now, UserRoot)
	require.NoError(t, err)
	defer d.Close()
	old, err := d.Put(t.Context(), "a.png", solidPNG(t, 1, 1), Side)
	require.NoError(t, err)
	c.Advance(time.Hour)
	d.Retain(UserRoot, nil)
	_, ok := d.Lookup(old.ID)
	require.True(t, ok)
	c.Advance(2 * time.Minute)
	d.Retain("remote", nil)
	_, ok = d.Lookup(old.ID)
	require.False(t, ok)
}
