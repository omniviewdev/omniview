package report

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/stretchr/testify/require"
	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
)

func long(n int, unit string) string { return strings.Repeat(unit, n) }

func maxInput(cat string) IssueInput {
	var plugins []PluginLine
	for i := 0; i < 80; i++ {
		plugins = append(plugins, PluginLine{ID: "plugin-" + long(40, "x"), Version: "1.2.3"})
	}
	return IssueInput{
		Tracker: CoreRepo, Prefill: true, Template: "bug.yml", Category: cat,
		Title: long(1000, "é"), Description: long(20000, "日本語 text "), Steps: long(20000, "step ü\n"),
		App: "1.2.3", Commit: "abcdef0123456789", Channel: "stable", OS: "linux/amd64 6.1", WebView: "WebKitGTK", Level: "all",
		Plugin: "kubernetes", Plugins: plugins,
		CrashFingerprint: long(500, "f"), CrashService: "omniview", CrashKind: "panic",
		CrashFrames: []string{long(400, "日"), long(400, "x"), "a", "b", "c", "d", "e", "f", "g", "h"},
		Perf:        []string{long(500, "p"), "b", "c", "d", "e", "f", "g", "h", "i", "j"},
		ReportID:    "ovb_1",
	}
}

func TestIssueURLStaysUnderLimitForEveryCategory(t *testing.T) {
	for _, cat := range []string{"bug", "slow", "crash", "plugin"} {
		link := BuildIssue(maxInput(cat))
		require.LessOrEqual(t, len(link.URL), MaxURL, cat)
		require.Less(t, len(link.URL), 8<<10, cat)
		u, err := url.Parse(link.URL)
		require.NoError(t, err, cat)
		require.Equal(t, "/omniviewdev/omniview/issues/new", u.Path)
		require.Equal(t, "bug.yml", u.Query().Get("template"))
		require.False(t, u.Query().Has("body"), "an issue form ignores the body parameter")
		fields := u.Query().Get("description") + u.Query().Get("steps") + u.Query().Get("diagnostics")
		require.NotEmpty(t, u.Query().Get("description"), cat)
		require.LessOrEqual(t, len(fields), MaxBody, cat)
		require.True(t, utf8.ValidString(fields) && utf8.ValidString(u.Query().Get("title")), cat)
		require.True(t, link.Truncated, cat)
	}
}

// The address and the issue form meet only here: every field id the address sets is a field id of bug.yml.
func TestIssueURLFieldsAreFormFieldIDs(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "..", ".github", "ISSUE_TEMPLATE", issueTemplate))
	require.NoError(t, err)
	var form struct {
		Body []struct {
			Type string `yaml:"type"`
			ID   string `yaml:"id"`
		} `yaml:"body"`
	}
	require.NoError(t, yaml.Unmarshal(raw, &form))
	ids := map[string]bool{}
	for _, f := range form.Body {
		ids[f.ID] = true
	}
	require.True(t, ids[fieldDescription] && ids[fieldSteps] && ids[fieldDiagnostics], "%v", ids)

	link := BuildIssue(IssueInput{Tracker: CoreRepo, Prefill: true, Template: issueTemplate, Category: "bug",
		Description: "it broke", Steps: "click", App: "1.0.0", ReportID: "ovb_1"})
	u, err := url.Parse(link.URL)
	require.NoError(t, err)
	for key := range u.Query() {
		if key == "template" || key == "title" {
			continue
		}
		require.True(t, ids[key], "the form has no field %q", key)
	}
	require.False(t, u.Query().Has("labels"), "a label needs triage permission; the form sets it")
	require.Equal(t, "it broke", u.Query().Get("description"))
	require.Equal(t, "click", u.Query().Get("steps"))
	require.Contains(t, u.Query().Get("diagnostics"), "Omniview: 1.0.0")
	require.Contains(t, link.Body, "### Description\n\nit broke")
}

func TestOtherTrackersGetTheBodyParameter(t *testing.T) {
	link := BuildIssue(IssueInput{Tracker: "https://github.com/corp/demo", Prefill: true, Category: "bug", Description: "it broke", App: "1.0.0"})
	u, err := url.Parse(link.URL)
	require.NoError(t, err)
	require.Equal(t, link.Body, u.Query().Get("body"))
	require.False(t, u.Query().Has("description"))
}

func TestIssueBodyCapTruncatesCleanly(t *testing.T) {
	in := maxInput("bug")
	body, truncated := issueBody(in)
	require.True(t, truncated)
	require.LessOrEqual(t, len(body), MaxBody)
	require.True(t, utf8.ValidString(body))
	require.NotContains(t, body, "\xef\xbf\xbd", "no cut character")
	require.Contains(t, body, "…", "a cut description is marked")

	// A hard cut ends at a line, on a character boundary, with the notice, within the limit.
	text := long(3000, "日本語 line\n")
	for _, n := range []int{MaxBody, 1000, 101, 7} {
		cutText := cutBody(text, n)
		require.LessOrEqual(t, len(cutText), max(n, len(cutNotice)), n)
		require.True(t, utf8.ValidString(cutText), n)
		if n > len(cutNotice)+10 {
			require.True(t, strings.HasSuffix(cutText, cutNotice), n)
			require.True(t, strings.HasSuffix(strings.TrimSuffix(cutText, cutNotice), "line"), "cut at a line end")
		}
	}

	// Short input is kept as it is.
	short, truncated := issueBody(IssueInput{Category: "bug", Description: "it broke", App: "1.0.0"})
	require.False(t, truncated)
	require.Contains(t, short, "it broke")
	require.NotContains(t, short, "Installed plugins")
}

func TestIssueHoldsNoLogsAndCrashFrames(t *testing.T) {
	in := IssueInput{Tracker: CoreRepo, Prefill: true, Category: "crash", Description: "d", App: "1", CrashFingerprint: "fp1", CrashService: "omniview", CrashKind: "panic", CrashFrames: []string{"main.boom x.go:3"}}
	body, _ := issueBody(in)
	require.Contains(t, body, "`fp1`")
	require.Contains(t, body, "main.boom x.go:3")
}

func TestOtherTrackerIsOpenedWithoutText(t *testing.T) {
	link := BuildIssue(IssueInput{Tracker: "https://git.example.com/acme/plugin", Prefill: false, Description: "x"})
	require.False(t, link.Prefilled)
	require.Equal(t, "https://git.example.com/acme/plugin", link.URL)
}

// state builds a state directory with a log that holds the secret and a plugin whose name does too.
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
	res, err := s.SaveBundle(Form{Description: "text about " + secret})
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
	require.True(t, on(d, "logs"))
	before := d.TotalBytes
	d, err = s.SetItem("logs", false)
	require.NoError(t, err)
	require.False(t, on(d, "logs"))
	require.Less(t, d.TotalBytes, before)

	// A rebuild keeps the switch; a new category starts from its defaults.
	d, err = s.Rebuild(ctx, RebuildRequest{Category: "bug"})
	require.NoError(t, err)
	require.False(t, on(d, "logs"))
	d, err = s.Rebuild(ctx, RebuildRequest{Category: "slow"})
	require.NoError(t, err)
	require.False(t, on(d, "logs"), "logs start off for slowness")
	d, err = s.Rebuild(ctx, RebuildRequest{Category: "plugin", Plugin: "demo"})
	require.NoError(t, err)
	require.True(t, on(d, "logs"))
	require.Equal(t, "github.com/acme/demo", d.Destination)
}

func TestPluginReportRoutesToManifestTrackerOrCore(t *testing.T) {
	now := time.Now()
	s := newService(t, state(t, "zz", now), now)
	_, err := s.Begin(context.Background(), Launch{Category: "plugin", Plugin: "demo"})
	require.NoError(t, err)
	link, err := s.IssueURL(Form{Description: "broken", Title: "t"})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(link.URL, "https://github.com/acme/demo/issues/new?"), link.URL)
	require.NotContains(t, link.URL, "template=")

	_, err = s.Begin(context.Background(), Launch{Category: "plugin", Plugin: "other"})
	require.NoError(t, err)
	link, err = s.IssueURL(Form{Description: "broken"})
	require.NoError(t, err)
	require.True(t, strings.HasPrefix(link.URL, CoreRepo+"/issues/new?template=bug.yml&title="), link.URL)
	require.Contains(t, link.Body, "Plugin: other")
}

func TestDescriptionIsRequired(t *testing.T) {
	now := time.Now()
	s := newService(t, state(t, "zz", now), now)
	_, err := s.Begin(context.Background(), Launch{})
	require.NoError(t, err)
	_, err = s.IssueURL(Form{Description: "  "})
	require.ErrorIs(t, err, errNoDescription)
	_, err = s.SaveBundle(Form{})
	require.ErrorIs(t, err, errNoDescription)
}

func TestPluginIssuesAddressIsChecked(t *testing.T) {
	dir := t.TempDir()
	put := func(id, yaml string) {
		require.NoError(t, os.MkdirAll(filepath.Join(dir, "plugins", id), 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(dir, "plugins", id, "plugin.yaml"), []byte(yaml), 0o600))
	}
	put("a", "support:\n  issues: https://github.com/x/y/issues/new\n")
	put("b", "support:\n  issues: javascript:alert(1)\n")
	put("c", "support:\n  issues: https://user:pw@github.com/x/y\n")
	got, ok := pluginIssues(dir, "a")
	require.True(t, ok)
	require.Equal(t, "https://github.com/x/y", got)
	_, ok = pluginIssues(dir, "b")
	require.False(t, ok)
	_, ok = pluginIssues(dir, "c")
	require.False(t, ok)
	_, ok = pluginIssues(dir, "../a")
	require.False(t, ok)
}

func TestTracePreviewIsATree(t *testing.T) {
	data := `{"resourceSpans":[{"scopeSpans":[{"spans":[` +
		`{"traceId":"aaaaaaaaaaaaaaaa","spanId":"2","parentSpanId":"1","name":"child","startTimeUnixNano":"2000000","endTimeUnixNano":"3000000"},` +
		`{"traceId":"aaaaaaaaaaaaaaaa","spanId":"1","name":"root","startTimeUnixNano":"1000000","endTimeUnixNano":"5000000","status":{"code":2}}]}]}]}` + "\n"
	pf := previewFile(bundle.ItemTraces, bundle.File{Name: "traces.jsonl", Data: []byte(data)})
	require.Equal(t, KindTree, pf.Kind)
	require.Equal(t, []TreeRow{{0, "trace aaaaaaaa", "2 spans"}, {1, "root", "4ms error"}, {2, "child", "1ms"}}, pf.Tree)
}

func TestPolicyIssueURLReplacesEveryTracker(t *testing.T) {
	now := time.Now()
	dir := state(t, "zz", now)
	for _, tc := range []struct {
		name, policy, prefix string
		prefilled            bool
	}{
		{"github tracker is prefilled from its base", "https://github.com/corp/omniview/issues/new", "https://github.com/corp/omniview/issues/new?title=", true},
		{"another tracker is opened as given, with no text", "https://git.corp.example/omniview/issues/new", "https://git.corp.example/omniview/issues/new", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New(Config{StateDir: dir, IssueURL: tc.policy, App: bundle.AppInfo{Version: "1.0.0"}, Now: func() time.Time { return now },
				SaveDialog: func(string) (string, error) { return "", nil }})
			for _, launch := range []Launch{{Category: "bug"}, {Category: "plugin", Plugin: "demo"}} {
				_, err := s.Begin(context.Background(), launch)
				require.NoError(t, err)
				link, err := s.IssueURL(Form{Description: "broken", Title: "t"})
				require.NoError(t, err)
				require.True(t, strings.HasPrefix(link.URL, tc.prefix), link.URL)
				require.Equal(t, tc.prefilled, link.Prefilled)
				require.NotContains(t, link.URL, "omniviewdev")
				require.NotContains(t, link.URL, "acme/demo", "the plugin's own tracker does not win over the policy")
			}
		})
	}
}
