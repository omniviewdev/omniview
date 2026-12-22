package report

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
)

func long(n int, unit string) string { return strings.Repeat(unit, n) }
func state(t *testing.T, secret string, now time.Time) string {
	t.Helper()
	dir := t.TempDir()
	write := func(rel, content string) {
		p := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
		require.NoError(t, os.WriteFile(p, []byte(content), 0o600))
	}
	line, err := json.Marshal(map[string]any{"ts": float64(now.Add(-time.Minute).UnixNano()) / 1e9, "level": "error", "msg": "failed for " + secret, "conn": secret})
	require.NoError(t, err)
	write("logs/omniview.log", string(line)+"\n")
	write("plugins/demo/plugin.yaml", "id: demo\nname: "+secret+" plugin\nversion: 1.0.0\nsupport:\n  issues: https://github.com/acme/demo/issues\n")
	return dir
}

func newService(t *testing.T, dir string, now time.Time) *Service {
	t.Helper()
	return New(Config{StateDir: dir, App: bundle.AppInfo{Version: "1.0.0", Commit: "abcdef0123456789"}, Now: func() time.Time { return now },
		SaveDialog: func(string) (string, error) { return filepath.Join(t.TempDir(), "out.zip"), nil }})
}

func previewText(t *testing.T, s *Service, id string) string {
	t.Helper()
	p, err := s.Preview(id)
	require.NoError(t, err)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	require.NoError(t, enc.Encode(p))
	return buf.String()
}

func TestHideMoreTextRemovesTheLiteralFromEveryItemPreview(t *testing.T) {
	const secret = "orange-giraffe-77"
	now := time.Now()
	s := newService(t, state(t, secret, now), now)
	ctx := context.Background()
	d, err := s.Begin(ctx, Launch{Category: "bug"})
	require.NoError(t, err)

	var withData []string
	for _, it := range d.Items {
		if strings.Contains(previewText(t, s, it.ID), secret) {
			withData = append(withData, it.ID)
		}
	}
	require.ElementsMatch(t, []string{"logs", "plugins"}, withData, "the literal is in the logs and the plugin list before it is hidden")

	d, err = s.Rebuild(ctx, RebuildRequest{Category: "bug", HideMore: []string{secret}})
	require.NoError(t, err)
	require.Equal(t, []string{secret}, d.HideMore)
	for _, it := range d.Items {
		require.NotContains(t, previewText(t, s, it.ID), secret, it.ID)
	}
	require.Contains(t, previewText(t, s, "logs"), "<redacted>")

	// The saved zip has it nowhere either.
	_, err = s.SetItem("logs", true)
	require.NoError(t, err)
	res, err := s.SaveBundle(Form{Description: "text about " + secret}, Support{})
	require.NoError(t, err)
	require.True(t, res.Saved)
	zr, err := zip.OpenReader(res.Path)
	require.NoError(t, err)
	defer zr.Close()
	for _, f := range zr.File {
		rc, openErr := f.Open()
		require.NoError(t, openErr)
		var buf bytes.Buffer
		_, readErr := buf.ReadFrom(rc)
		require.NoError(t, readErr)
		require.NoError(t, rc.Close())
		require.NotContains(t, buf.String(), secret, f.Name)
	}
}

func TestTogglesTotalsAndCategoryDefaults(t *testing.T) {
	now := time.Now()
	s := newService(t, state(t, "zz-secret", now), now)
	ctx := context.Background()
	d, err := s.Begin(ctx, Launch{Category: "bug"})
	require.NoError(t, err)
	on := func(d Draft, id string) bool {
		for _, it := range d.Items {
			if it.ID == id {
				return it.On
			}
		}
		t.Fatalf("no item %s", id)
		return false
	}
	for _, item := range d.Items {
		require.False(t, item.On, item.ID)
	}
	before := d.TotalBytes
	d, err = s.SetItem("logs", true)
	require.NoError(t, err)
	require.True(t, on(d, "logs"))
	require.Greater(t, d.TotalBytes, before)

	// A rebuild keeps the switch; a new category starts from its defaults.
	d, err = s.Rebuild(ctx, RebuildRequest{Category: "bug"})
	require.NoError(t, err)
	require.True(t, on(d, "logs"))
	d, err = s.Rebuild(ctx, RebuildRequest{Category: "slow"})
	require.NoError(t, err)
	require.False(t, on(d, "logs"), "logs start off for slowness")
	d, err = s.Rebuild(ctx, RebuildRequest{Category: "plugin", Plugin: "demo"})
	require.NoError(t, err)
	require.False(t, on(d, "logs"))
}

func TestDescriptionIsRequired(t *testing.T) {
	now := time.Now()
	s := newService(t, state(t, "zz", now), now)
	s.cfg.Send = func(context.Context, Upload) (string, error) { return "", nil }
	_, err := s.Begin(context.Background(), Launch{})
	require.NoError(t, err)
	_, err = s.Prepare(Form{Description: "  "}, Support{})
	require.ErrorIs(t, err, errNoDescription)
	_, err = s.SaveBundle(Form{}, Support{})
	require.ErrorIs(t, err, errNoDescription)
}

func TestTracePreviewIsATree(t *testing.T) {
	data := `{"resourceSpans":[{"scopeSpans":[{"spans":[` +
		`{"traceId":"aaaaaaaaaaaaaaaa","spanId":"2","parentSpanId":"1","name":"child","startTimeUnixNano":"2000000","endTimeUnixNano":"3000000"},` +
		`{"traceId":"aaaaaaaaaaaaaaaa","spanId":"1","name":"root","startTimeUnixNano":"1000000","endTimeUnixNano":"5000000","status":{"code":2}}]}]}]}` + "\n"
	pf := previewFile(bundle.ItemTraces, bundle.File{Name: "traces.jsonl", Data: []byte(data)})
	require.Equal(t, KindTree, pf.Kind)
	require.Equal(t, []TreeRow{{0, "trace aaaaaaaa", "2 spans"}, {1, "root", "4ms error"}, {2, "child", "1ms"}}, pf.Tree)
}
