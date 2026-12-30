package bundle

import (
	"archive/zip"
	"bytes"
	"testing"

	"github.com/stretchr/testify/require"
)

func zipOf(t *testing.T, entries map[string]string, order ...string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for _, n := range order {
		w, err := zw.Create(n)
		require.NoError(t, err)
		_, err = w.Write([]byte(entries[n]))
		require.NoError(t, err)
	}
	require.NoError(t, zw.Close())
	return buf.Bytes()
}

func TestReviewRefusesUnsafeArchives(t *testing.T) {
	manifest := `{"format":"omniview-bundle/v1","files":[{"name":"report.json","bytes":2}],"items":[]}`
	good := map[string]string{"manifest.json": manifest, "report.json": "{}"}
	_, goodErr := Review(zipOf(t, good, "manifest.json", "report.json"))
	require.NoError(t, goodErr)

	cases := map[string][]byte{
		"traversal":  zipOf(t, map[string]string{"manifest.json": manifest, "report.json": "{}", "../x": "y"}, "manifest.json", "report.json", "../x"),
		"unlisted":   zipOf(t, map[string]string{"manifest.json": manifest, "report.json": "{}", "extra.txt": "y"}, "manifest.json", "report.json", "extra.txt"),
		"duplicate":  zipOf(t, good, "manifest.json", "report.json", "report.json"),
		"no support": zipOf(t, map[string]string{"manifest.json": manifest, "report.json": "{}", "images/01.png": "x"}, "manifest.json", "report.json", "images/01.png"),
		"bad size":   zipOf(t, map[string]string{"manifest.json": manifest, "report.json": "{ }"}, "manifest.json", "report.json"),
	}
	for name, data := range cases {
		_, err := Review(data)
		require.Error(t, err, name)
	}
}
