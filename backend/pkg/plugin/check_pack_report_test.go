package plugin

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/check"
)

// checkDocumented is one check of widgetCheckPack, named name, that says where it is explained.
func checkDocumented(name, docs string) string {
	_, item, _ := strings.Cut(widgetCheckPack, "checks:\n")
	return strings.Replace(item, "rules/failed", "rules/"+name, 1) + "    docs: " + docs + "\n"
}

const checkPackHeader = "schema: omniview.checks/v1\nchecks:\n"

func TestCheckPackRefusalsAreKeptUntilTheUnload(t *testing.T) {
	pm := newTestManager(t)
	engine := newPackEngine(t, pm)
	var told atomic.Int32
	pm.SetCheckPacks(engine, func(pluginID string) {
		if pluginID == "rules" {
			told.Add(1)
		}
	})
	dir := pm.pluginsRoot.ResolvePath("rules")
	writeBundleFile(t, dir, pluginMetaFile, strings.Replace(checksOnlyMeta, "[checks/rules.yaml]", "[checks/rules.yaml, checks/broken.yaml]", 1))
	_, item, _ := strings.Cut(widgetCheckPack, "checks:\n")
	body := strings.Replace(strings.Replace(item, "rules/failed", "rules/body", 1), "self.facts.status", "self.body.status", 1)
	writeBundleFile(t, dir, "checks/rules.yaml", widgetCheckPack+body)
	writeBundleFile(t, dir, "checks/broken.yaml", "secret-token: 1\n")
	_, decodeErr := check.DecodePack([]byte("secret-token: 1\n"))
	require.Error(t, decodeErr)

	require.Empty(t, pm.CheckPackReport("rules").Refusals)
	_, err := pm.LoadPlugin("rules", nil)
	require.NoError(t, err)
	requirePackFindings(t, pm, engine, "rules/failed|first")

	refusals := pm.CheckPackReport("rules").Refusals
	require.Len(t, refusals, 2)
	require.Equal(t, "checks/broken.yaml", refusals[0].Field)
	require.Empty(t, refusals[0].Check)
	require.Equal(t, checkPackDecodeWords, refusals[0].Message, "the host's words, not the decoder's")
	require.Equal(t, "rules/body", refusals[1].Check)
	require.NotEmpty(t, refusals[1].Field)
	require.NotEmpty(t, refusals[1].Message)
	require.Positive(t, told.Load(), "the load is told")

	told.Store(0)
	require.NoError(t, pm.UnloadPlugin("rules"))
	require.Empty(t, pm.CheckPackReport("rules").Refusals)
	require.Positive(t, told.Load(), "the unload is told")
}

func TestCheckPackRefusalsAreKeptWhenNothingLoads(t *testing.T) {
	pm := newTestManager(t)
	engine := newPackEngine(t, pm)
	dir := pm.pluginsRoot.ResolvePath("rules")
	writeBundleFile(t, dir, pluginMetaFile, checksOnlyMeta)
	writeBundleFile(t, dir, "checks/rules.yaml", strings.ReplaceAll(checkPackOf("body", 3), "self.facts.status", "self.body.status"))

	_, err := pm.LoadPlugin("rules", nil)
	require.NoError(t, err)
	requirePackFindings(t, pm, engine)

	require.Len(t, pm.CheckPackReport("rules").Refusals, 3)
	require.NoError(t, pm.UnloadPlugin("rules"))
}

func TestCheckPackRefusalsAreBounded(t *testing.T) {
	var report CheckPackReport
	for range maxCheckRefusals + 1 {
		report.refuse(strings.Repeat("é", maxRefusalNameBytes), "wh\u202een\x1b", strings.Repeat("m", maxRefusalBytes+1))
	}
	require.Len(t, report.Refusals, maxCheckRefusals)
	require.Equal(t, CheckRefusal{
		Check: strings.Repeat("é", maxRefusalNameBytes/2), Field: "when", Message: strings.Repeat("m", maxRefusalBytes),
	}, report.Refusals[0])
}

func TestCheckPackDocsAreReadFromTheBundleWithinTheirBounds(t *testing.T) {
	pm := newTestManager(t)
	engine := newPackEngine(t, pm)
	dir := pm.pluginsRoot.ResolvePath("rules")
	outside := t.TempDir()
	writeBundleFile(t, outside, "secret.md", "secret")
	writeBundleFile(t, dir, pluginMetaFile, checksOnlyMeta)
	writeBundleFile(t, dir, "docs/plain.md", "# Why\x00\x1b\n\tit fails\n")
	writeBundleFile(t, dir, "docs/large.md", strings.Repeat("a", maxCheckDocBytes+1))
	require.NoError(t, os.Symlink(filepath.Join(outside, "secret.md"), filepath.Join(dir, "docs", "linked.md")))
	pack := checkPackHeader +
		checkDocumented("plain", "docs/plain.md") +
		checkDocumented("same", "docs/plain.md") +
		checkDocumented("large", "docs/large.md") +
		checkDocumented("linked", "docs/linked.md") +
		checkDocumented("missing", "docs/missing.md")
	writeBundleFile(t, dir, "checks/rules.yaml", pack)

	_, err := pm.LoadPlugin("rules", nil)
	require.NoError(t, err)

	requirePackFindings(t, pm, engine,
		"rules/plain|first", "rules/same|first", "rules/large|first", "rules/linked|first", "rules/missing|first")
	docs := pm.CheckPackReport("rules").Docs
	require.Equal(t, map[string]string{"rules/plain": "# Why\n\tit fails\n", "rules/same": "# Why\n\tit fails\n"}, docs)
	require.NoError(t, pm.UnloadPlugin("rules"))
	require.Empty(t, pm.CheckPackReport("rules").Docs)
}

func TestCheckPackDocsOfAPluginAreBoundedTogether(t *testing.T) {
	pm := newTestManager(t)
	engine := newPackEngine(t, pm)
	dir := pm.pluginsRoot.ResolvePath("rules")
	writeBundleFile(t, dir, pluginMetaFile, checksOnlyMeta)
	var pack strings.Builder
	pack.WriteString(checkPackHeader)
	whole := maxCheckDocsBytes / maxCheckDocBytes
	expected := make([]string, 0, whole+1)
	for i := range whole + 1 {
		name := fmt.Sprintf("check-%d", i)
		writeBundleFile(t, dir, "docs/"+name+".md", strings.Repeat("a", maxCheckDocBytes))
		pack.WriteString(checkDocumented(name, "docs/"+name+".md"))
		if i == 0 {
			// Steps take only what the documents of the checks leave.
			writeBundleFile(t, dir, "docs/steps.md", strings.Repeat("b", maxCheckDocBytes))
			pack.WriteString("    fixes:\n      - id: hand\n        title: Add one\n        steps: docs/steps.md\n")
		}
		expected = append(expected, "rules/"+name+"|first")
	}
	writeBundleFile(t, dir, "checks/rules.yaml", pack.String())

	_, err := pm.LoadPlugin("rules", nil)
	require.NoError(t, err)

	requirePackFindings(t, pm, engine, expected...)
	require.Len(t, pm.CheckPackReport("rules").Docs, whole)
	require.NoError(t, pm.UnloadPlugin("rules"))
}

// The steps of a fix that a person carries out are read as the documents of the checks are.
func TestTheStepsOfAManualFixAreReadFromTheBundle(t *testing.T) {
	pm := newTestManager(t)
	engine := newPackEngine(t, pm)
	dir := pm.pluginsRoot.ResolvePath("rules")
	writeBundleFile(t, dir, pluginMetaFile, checksOnlyMeta)
	writeBundleFile(t, dir, "docs/add.md", "1. Add a replica.\n")
	_, item, _ := strings.Cut(widgetCheckPack, "checks:\n")
	writeBundleFile(t, dir, "checks/rules.yaml", checkPackHeader+item+
		"    fixes:\n      - id: hand\n        title: Add one\n        steps: docs/add.md\n      - id: lost\n        steps: docs/missing.md\n")

	_, err := pm.LoadPlugin("rules", nil)
	require.NoError(t, err)

	requirePackFindings(t, pm, engine, "rules/failed|first")
	require.Equal(t, map[string]map[string]string{"rules/failed": {"hand": "1. Add a replica.\n"}}, pm.CheckPackReport("rules").Steps)
}
