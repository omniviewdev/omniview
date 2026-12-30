package derived

import (
	"io/fs"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// openCounts is a bundle that counts the opens of each file.
type openCounts struct {
	fstest.MapFS
	opens map[string]int
}

func (c openCounts) Open(name string) (fs.File, error) {
	c.opens[name]++
	return c.MapFS.Open(name)
}

func (c openCounts) Stat(name string) (fs.FileInfo, error) { return c.MapFS.Stat(name) }

func sharedImagePacks(images ...string) openCounts {
	bundle := openCounts{MapFS: fstest.MapFS{}, opens: map[string]int{}}
	for i, image := range images {
		id := string(rune('a' + i))
		bundle.MapFS["visuals/"+id+".json"] = &fstest.MapFile{Data: []byte(`{"schema":"` + visuals.PackSchema + `","id":"fixture/` + id + `",` +
			`"assets":[{"id":"one","file":"` + image + `","mode":"image"},{"id":"two","file":"` + image + `","mode":"image"}]}`)}
		bundle.MapFS["visuals/"+image] = &fstest.MapFile{Data: []byte(svg)}
	}
	return bundle
}

func TestPacksReadEachNamedFileOnce(t *testing.T) {
	bundle := sharedImagePacks("logo.svg", "logo.svg", "logo.svg")
	packs := ParsePacks("fixture", bundle, []string{"visuals/a.json", "visuals/b.json", "visuals/c.json"}, 4096,
		func(file string, err error) { t.Errorf("%s: %v", file, err) })
	require.Len(t, packs, 3)
	require.Equal(t, map[string]int{"visuals/a.json": 1, "visuals/b.json": 1, "visuals/c.json": 1, "visuals/logo.svg": 1}, bundle.opens)
	first := packs[0].Assets[0].Data
	require.Equal(t, svg, string(first))
	for _, pack := range packs {
		for _, asset := range pack.Assets {
			require.Same(t, &first[0], &asset.Data[0], "assets that name one file share its bytes")
		}
	}
}

// The limit is over the files a load reads, so a file read for an earlier pack costs a later one nothing.
func TestPacksShareOneByteLimit(t *testing.T) {
	bundle := sharedImagePacks("logo.svg", "other.svg", "logo.svg")
	// Larger than the last pack's document, so that it cannot fit in the room left for that.
	bundle.MapFS["visuals/other.svg"].Data = []byte(svg + strings.Repeat(" ", 1024))
	limit := len(bundle.MapFS["visuals/a.json"].Data) + len(svg) + len(bundle.MapFS["visuals/b.json"].Data) +
		len(bundle.MapFS["visuals/c.json"].Data)
	failed := map[string]string{}
	packs := ParsePacks("fixture", bundle, []string{"visuals/a.json", "visuals/b.json", "visuals/c.json"}, limit,
		func(file string, err error) { failed[file] = err.Error() })
	require.Len(t, packs, 2)
	require.Equal(t, "fixture/c", packs[1].ID)
	require.Len(t, failed, 1)
	require.Contains(t, failed["visuals/b.json"], "visuals/other.svg")
	require.Contains(t, failed["visuals/b.json"], "the plugin's packs name more than")
}
