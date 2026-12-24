package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/memports"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const readerPackPath = "checks/widget.yaml"

const readerPackYAML = `schema: omniview.checks/v1
checks:
  - id: policy/widget.failed
    version: 1.0.0
    title: Widget failed
    category: reliability
    severity: warning
    maturity: stable
    target: {provider: demo, type: widget}
    params:
      state:
        schema: {type: string}
        default: failed
    when: self.facts.status == params.state
    evidence: {observed: self.facts.status}
    message: 'Status is {evidence.observed}'
`

func readerPackBundle(t *testing.T, text string) *os.Root {
	t.Helper()
	dir := t.TempDir()
	writeBundleFile(t, dir, readerPackPath, text)
	root, err := os.OpenRoot(dir)
	require.NoError(t, err)
	t.Cleanup(func() { _ = root.Close() })
	return root
}

func readerPackEngine(t *testing.T) (*checks.Engine, *memports.Inputs) {
	t.Helper()
	inputs := memports.NewInputs()
	engine := checks.New(t.Context(), checks.Ports{
		Inputs: inputs, Settings: memports.NewSettings(), Clock: memports.NewClock(time.Unix(1, 0)),
		Sink: nil, Redactor: memports.NewRedactor(),
	}, checks.Options{})
	t.Cleanup(func() { require.NoError(t, engine.Close()) })
	return engine, inputs
}

func TestCheckPackReaderFactsOnly(t *testing.T) {
	pack, err := parseCheckPack("policy", readerPackBundle(t, readerPackYAML), readerPackPath)
	require.NoError(t, err)
	engine, inputs := readerPackEngine(t)
	require.Empty(t, engine.LoadPacks("policy", []check.Pack{pack}))
	connection := checks.Connection{ID: "one", Provider: "demo"}
	require.NoError(t, engine.Observe(connection))
	inputs.Put(connection, "widget",
		memports.Object{Key: "a", Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("failed")}},
		memports.Object{Key: "b", Facts: map[string]resourcev2.FactValue{"status": resourcev2.StringFact("ready")}},
	)
	findings := engine.Findings(checks.Query{})
	require.Equal(t, 1, findings.Len())
	finding := findings.At(0)
	require.Equal(t, "policy/widget.failed", finding.Check)
	require.Equal(t, "a", finding.Key)
	require.Equal(t, "demo", finding.Reference.Address.Provider)
	require.Equal(t, "one", finding.Connection)
}

func TestCheckPackReaderTakesABodyNeedAndAClock(t *testing.T) {
	for _, declared := range []string{"    needs: [body]\n", "    clock: 1m\n"} {
		text := strings.Replace(readerPackYAML, "    when:", declared+"    when:", 1)
		pack, err := parseCheckPack("policy", readerPackBundle(t, text), readerPackPath)
		require.NoError(t, err)
		require.Len(t, pack.Checks, 1)
	}
}

func TestCheckPackReaderRejectsUnsafeDeclarations(t *testing.T) {
	for _, tc := range []struct{ name, from, to string }{
		{"another owner", "policy/", "other/"},
		{"user owner", "policy/", "user/"},
		{"missing name", "policy/widget.failed", "policy/"},
		{"extra namespace", "policy/", "policy/other/"},
		{"schema", "omniview.checks/v1", "omniview.checks/v2"},
		{"empty pack", readerPackYAML, "schema: omniview.checks/v1\nchecks: []\n"},
		{"detector", "    when:", "    detector: private-value\n    when:"},
		{"unknown target field", "type: widget", "type: widget, private-value: text"},
		{"unknown parameter field", "default: failed", "default: failed\n        private-value: text"},
		{"duplicate key", "type: widget", "type: widget, type: private-value"},
		{"merged keys", "type: widget", "type: widget, <<: {type: private-value}"},
		{"alias", "provider: demo, type: widget", "provider: &kind demo, type: *kind"},
		{"tag", "type: widget", "type: !custom widget"},
		{"second document", readerPackYAML, readerPackYAML + "---\n" + readerPackYAML},
		{"empty second document", readerPackYAML, readerPackYAML + "---\n"},
		{"malformed suffix", readerPackYAML, readerPackYAML + "---\n[private-value"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := strings.Replace(readerPackYAML, tc.from, tc.to, 1)
			pack, err := parseCheckPack("policy", readerPackBundle(t, text), readerPackPath)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private-value")
			require.Empty(t, pack.Checks)
		})
	}
}

func TestCheckPackReaderReservesUserNamespace(t *testing.T) {
	text := strings.Replace(readerPackYAML, "policy/", "user/", 1)
	_, err := parseCheckPack("user", readerPackBundle(t, text), readerPackPath)
	require.Error(t, err)
}

func TestCheckPackEngineRejectsUndeclaredBodyReads(t *testing.T) {
	engine, _ := readerPackEngine(t)
	for _, tc := range []struct{ field, from, to string }{
		{"when", "self.facts.status ==", "self.body.status =="},
		{"evidence.*", "observed: self.facts.status", "observed: self.body.status"},
		{"message", "{evidence.observed}", "{self.body.status}"},
		{"each.in", "    when:", "    each: {in: self.body.items, as: item}\n    when:"},
	} {
		t.Run(tc.field, func(t *testing.T) {
			text := strings.Replace(readerPackYAML, tc.from, tc.to, 1)
			pack, err := parseCheckPack("policy", readerPackBundle(t, text), readerPackPath)
			require.NoError(t, err)
			problems := engine.LoadPacks("policy", []check.Pack{pack})
			require.NotEmpty(t, problems)
			require.Equal(t, tc.field, problems[0].Field)
			require.Contains(t, problems[0].Message, "self.body")
		})
	}
}

func TestCheckPackReaderPaths(t *testing.T) {
	root := readerPackBundle(t, readerPackYAML)
	for _, name := range []string{"", ".", "/checks/widget.yaml", "checks/../checks/widget.yaml", "checks//widget.yaml", `checks\widget.yaml`, "C:widget.yaml"} {
		_, err := parseCheckPack("policy", root, name)
		require.ErrorContains(t, err, "path", name)
	}
	outside := t.TempDir()
	writeBundleFile(t, outside, "outside.yaml", readerPackYAML)
	require.NoError(t, os.Symlink(filepath.Join(outside, "outside.yaml"), filepath.Join(root.Name(), "link.yaml")))
	for _, name := range []string{"link.yaml", "checks", "missing.yaml"} {
		_, err := parseCheckPack("policy", root, name)
		require.Error(t, err, name)
	}
	if runtime.GOOS != "windows" {
		require.NoError(t, makeFIFO(filepath.Join(root.Name(), "pipe.yaml")))
		_, err := parseCheckPack("policy", root, "pipe.yaml")
		require.Error(t, err)
	}
}

func TestCheckPackReaderLimits(t *testing.T) {
	atLimit := readerPackYAML + "#" + strings.Repeat("x", check.MaxPackBytes-len(readerPackYAML)-1)
	_, err := parseCheckPack("policy", readerPackBundle(t, atLimit), readerPackPath)
	require.NoError(t, err)
	_, err = parseCheckPack("policy", readerPackBundle(t, atLimit+"x"), readerPackPath)
	require.ErrorContains(t, err, "bytes")

	for _, value := range []string{
		strings.Repeat("[", check.MaxPackDepth) + "0" + strings.Repeat("]", check.MaxPackDepth),
		"[" + strings.Repeat("0,", check.MaxPackChildren) + "0]",
	} {
		text := strings.Replace(readerPackYAML, "default: failed", "default: "+value, 1)
		_, err = parseCheckPack("policy", readerPackBundle(t, text), readerPackPath)
		require.ErrorContains(t, err, "oversized")
	}

	header, item, _ := strings.Cut(readerPackYAML, "checks:\n")
	var text strings.Builder
	text.WriteString(header + "checks:\n")
	for i := range check.MaxChecksPerPack {
		text.WriteString(strings.Replace(item, "widget.failed", fmt.Sprintf("widget.%d", i), 1))
	}
	pack, err := parseCheckPack("policy", readerPackBundle(t, text.String()), readerPackPath)
	require.NoError(t, err)
	require.Len(t, pack.Checks, check.MaxChecksPerPack)
	text.WriteString(item)
	_, err = parseCheckPack("policy", readerPackBundle(t, text.String()), readerPackPath)
	require.ErrorContains(t, err, "checks")
}
