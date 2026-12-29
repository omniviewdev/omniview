package visualassets

import (
	"bytes"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func servedSide(t *testing.T, d *Disk, name string) int {
	t.Helper()
	answer := httptest.NewRecorder()
	d.ServeHTTP(answer, httptest.NewRequest(http.MethodGet, URLPrefix+name, nil))
	require.Equal(t, http.StatusOK, answer.Code, name)
	config, err := png.DecodeConfig(bytes.NewReader(answer.Body.Bytes()))
	require.NoError(t, err)
	return config.Width
}

func TestAPictureIsKeptAtThreeSizesAndGoesWithThemAll(t *testing.T) {
	c := &clock{now: time.Unix(1_700_000_000, 0)}
	dir := t.TempDir()
	d, err := open(dir, time.Minute, c.Now)
	require.NoError(t, err)
	picture, err := d.Put(t.Context(), "", solidPNG(t, 256, 256), PictureSide)
	require.NoError(t, err)
	for side, name := range map[int]string{128: ".png", 64: "-64.png", 32: "-32.png"} {
		require.Equal(t, side, servedSide(t, d, picture.ID+name))
	}

	require.NoError(t, os.WriteFile(d.sizedPath(picture.ID, 32), []byte("damaged"), 0o600))
	require.Equal(t, 32, servedSide(t, d, picture.ID+"-32.png"), "a damaged copy is made again")

	d.Retain("looks:p", nil)
	c.Advance(2 * time.Minute)
	d.Retain("looks:p", nil)
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	require.Empty(t, entries)
}

func TestAnyImageAnswersForItsSmallerSizes(t *testing.T) {
	d, err := Open(t.TempDir())
	require.NoError(t, err)
	defer d.Close()
	small, err := d.Put(t.Context(), "", solidPNG(t, 20, 20), Side)
	require.NoError(t, err)
	require.Equal(t, 20, servedSide(t, d, small.ID+"-32.png"), "one that is smaller is answered itself")
	large, err := d.Put(t.Context(), "", solidPNG(t, 64, 64), Side)
	require.NoError(t, err)
	require.Equal(t, 32, servedSide(t, d, large.ID+"-32.png"))

	answer := httptest.NewRecorder()
	d.ServeHTTP(answer, httptest.NewRequest(http.MethodGet, URLPrefix+large.ID+"-48.png", nil))
	require.Equal(t, http.StatusNotFound, answer.Code, "no other size is made")
}

func TestACopyWithoutItsImageGoesWhenTheStoreOpens(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(dir)
	require.NoError(t, err)
	picture, err := d.Put(t.Context(), "", solidPNG(t, 256, 256), PictureSide)
	require.NoError(t, err)
	d.Close()
	require.NoError(t, os.Remove(d.picturePath(picture.ID)))
	d, err = Open(dir)
	require.NoError(t, err)
	defer d.Close()
	require.NoFileExists(t, d.sizedPath(picture.ID, 32))
}

// A stranger's SVG is drawn at the size of a picture in a process of its own too.
func TestASVGIsDrawnApartAtTheSizeOfAPicture(t *testing.T) {
	drawn, err := Untrusted(t.Context(), "", svgOf(`<rect width="9" height="9"/>`), PictureSide)
	require.NoError(t, err)
	config, err := png.DecodeConfig(bytes.NewReader(drawn))
	require.NoError(t, err)
	require.Equal(t, PictureSide, config.Width)
}

// What a release that knows no pictures does with the folder: it takes each "<id>.png" for an image of its own, and collects those that
// none of its rules use.
func TestAPictureSurvivesAVisitOfAReleaseThatKnowsNone(t *testing.T) {
	dir := t.TempDir()
	d, err := Open(dir)
	require.NoError(t, err)
	picture, err := d.Put(t.Context(), "", solidPNG(t, 256, 256), PictureSide)
	require.NoError(t, err)
	d.Close()

	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	for _, entry := range entries {
		if id, ok := strings.CutSuffix(entry.Name(), ".png"); ok && ValidID(id) {
			require.NoError(t, os.Remove(filepath.Join(dir, entry.Name())))
		}
	}

	d, err = Open(dir)
	require.NoError(t, err)
	defer d.Close()
	require.Equal(t, PictureSide, servedSide(t, d, picture.ID+".png"))
}

func TestAnImageThatIsAPictureTooIsKeptForBoth(t *testing.T) {
	d, err := Open(t.TempDir())
	require.NoError(t, err)
	defer d.Close()
	small := solidPNG(t, 20, 20)
	picture, err := d.Put(t.Context(), "", small, PictureSide)
	require.NoError(t, err)
	image, err := d.Put(t.Context(), "", small, Side)
	require.NoError(t, err)
	require.Equal(t, picture.ID, image.ID)
	require.FileExists(t, d.path(image.ID))
	require.FileExists(t, d.picturePath(image.ID))
}
