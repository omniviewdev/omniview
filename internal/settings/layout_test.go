package categories

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

func layoutDocumentOf(revision int, lists string) string {
	return fmt.Sprintf(`{"version":1,"revision":%d,"lists":{%s},"details":{},"chrome":{}}`, revision, lists)
}

func TestLayoutDocumentNeedsASoundEnvelopeAndNothingDeeper(t *testing.T) {
	require.True(t, validateLayoutDocument(layoutDefaultDocument).Valid)
	require.True(t, validateLayoutDocument(layoutDocumentOf(3, `"k8s:/pods":{"columns":"not a list"}`)).Valid,
		"Go reads no column: a list the window cannot read does not make the document unusable")
	require.True(t, validateLayoutDocument(`{"version":2,"revision":0,"future":true}`).Valid,
		"a document of a later version is kept for the build that reads it")
	for name, value := range map[string]any{
		"not text":         42,
		"not JSON":         "{",
		"not an object":    `[]`,
		"no version":       `{"revision":0}`,
		"no revision":      `{"version":1}`,
		"a fractional one": `{"version":1,"revision":1.5}`,
		"a negative one":   `{"version":1,"revision":-1}`,
		"past 2^53 - 1":    `{"version":1,"revision":9007199254740992}`,
		"oversize":         layoutDocumentOf(1, `"k":{"pad":"`+strings.Repeat("x", layoutDocumentLimit)+`"}`),
	} {
		require.False(t, validateLayoutDocument(value).Valid, name)
	}
}

func TestLayoutGuardRefusesAStaleWindowAndPassesTheNextRevision(t *testing.T) {
	guard := GuardLayout()
	current := layoutDocumentOf(4, "")
	require.NoError(t, guard(current, layoutDocumentOf(5, `"k8s:/pods":{"columns":[{"id":"name"}]}`)))
	for name, revision := range map[string]int{"the same revision": 4, "an older one": 3, "one ahead": 6} {
		err := guard(current, layoutDocumentOf(revision, ""))
		require.Equal(t, codes.Aborted, status.Code(err), name)
	}
	require.NoError(t, guard(layoutDefaultDocument, layoutDocumentOf(1, "")), "the first write is revision one")
}

func TestLayoutGuardRefusesWhatIsNotAVersionOneDocumentOrIsTooLarge(t *testing.T) {
	guard := GuardLayout()
	current := layoutDocumentOf(0, "")
	for name, proposed := range map[string]any{
		"not text":    7,
		"not JSON":    "{",
		"version two": `{"version":2,"revision":1}`,
		"oversize":    layoutDocumentOf(1, `"k":{"pad":"`+strings.Repeat("x", layoutDocumentLimit)+`"}`),
	} {
		require.Equal(t, codes.InvalidArgument, status.Code(guard(current, proposed)), name)
	}
}

func TestLayoutResetToAFreshDocumentPasses(t *testing.T) {
	guard := GuardLayout()
	current := layoutDocumentOf(7, `"k8s:/pods":{"columns":[{"id":"name","hidden":true}]}`)
	require.NoError(t, guard(current, `{"version":1,"revision":8,"lists":{},"details":{},"chrome":{}}`))
	require.NoError(t, guard(`{"version":2,"revision":7}`, layoutDocumentOf(8, "")),
		"a reset replaces a document of a later version: the person asked for a fresh one")
}

// What an earlier build kept in the places MigrateLayout reads, written as the earlier build wrote it.
const (
	earlierKubernetes = `{"version":1,"lists":{"k8s:/pods":{"columns":[{"id":"name"},{"id":"status","hidden":true},{"id":"age","width":96}]},"page:connections":{"columns":[{"id":"name","width":240},{"id":"cluster","hidden":true,"width":120}]}}}`
	earlierAWS        = `{"version":1,"lists":{"aws:ec2/instances":{"columns":[{"id":"id","hidden":true}]}}}`
	earlierHost       = `{"version":1,"lists":{"host:problems":{"columns":[{"id":"condition"},{"id":"target","hidden":true,"width":180}]}}}`
)

func writeEarlierChoices(t *testing.T, root, plugin, document string) {
	t.Helper()
	directory := filepath.Join(root, "plugins", plugin, "data")
	require.NoError(t, os.MkdirAll(directory, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(directory, tableLayoutKey+".json"), []byte(document), 0o600))
}

func writeEarlierSession(t *testing.T, root string, slots map[string]string) {
	t.Helper()
	session, err := json.Marshal(map[string]any{"windows": []any{}, "states": map[string]any{"main": slots, "other": map[string]string{columnsSlot: earlierAWS}}})
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(root, sessionFileName), session, 0o600))
}

func movedDocument(t *testing.T, values map[string]any, changed bool) string {
	t.Helper()
	require.True(t, changed)
	document, ok := values["document"].(string)
	require.True(t, ok)
	require.True(t, validateLayoutDocument(document).Valid)
	return document
}

func TestMigrateLayoutFilesEveryEarlierListUnderItsOwnerAndScope(t *testing.T) {
	root := t.TempDir()
	writeEarlierChoices(t, root, "kubernetes", earlierKubernetes)
	writeEarlierChoices(t, root, "aws", earlierAWS)
	writeEarlierSession(t, root, map[string]string{columnsSlot: earlierHost})

	values, changed := MigrateLayout(root)(map[string]any{})
	require.JSONEq(t, `{
		"version": 1, "revision": 0, "details": {}, "chrome": {},
		"lists": {
			"kubernetes/k8s:/pods": {"columns": [{"id":"name"},{"id":"status","hidden":true},{"id":"age","width":96}]},
			"kubernetes/page:connections": {"columns": [{"id":"name","width":240},{"id":"cluster","hidden":true,"width":120}]},
			"aws/aws:ec2/instances": {"columns": [{"id":"id","hidden":true}]},
			"host:tables/host:problems": {"columns": [{"id":"condition"},{"id":"target","hidden":true,"width":180}]}
		}
	}`, movedDocument(t, values, changed))
}

func TestMigrateLayoutSkipsWhatTheStoreWouldNotRead(t *testing.T) {
	root := t.TempDir()
	writeEarlierChoices(t, root, "damaged", `{"version":1,"lists":`)
	writeEarlierChoices(t, root, "newer", `{"version":2,"lists":{"k8s:/pods":{"columns":[{"id":"name"}]}}}`)
	writeEarlierChoices(t, root, "versionless", `{"lists":{"k8s:/pods":{"columns":[{"id":"name"}]}}}`)
	oversizedScope := strings.Repeat("s", maxLayoutScope+1)
	oversizedID := strings.Repeat("i", maxLayoutID+1)
	var many []string
	for i := range maxLayoutColumns + 3 {
		many = append(many, fmt.Sprintf(`{"id":"c%d"}`, i))
	}
	writeEarlierChoices(t, root, "partial", `{"version":1,"lists":{
		"`+oversizedScope+`": {"columns":[{"id":"a"}]},
		"": {"columns":[{"id":"a"}]},
		"only-bad": {"columns":[{"id":""},{"id":"`+oversizedID+`"},{"name":"x"},"text",7,null]},
		"not-a-list": "text",
		"mixed": {"columns":[{"id":"a","width":2.4},{"id":"a","hidden":true},{"id":"b","width":-5},{"id":"c","width":99999},{"id":"d","hidden":"yes","width":"wide"},{"id":"e","hidden":true}]},
		"many": {"columns":[`+strings.Join(many, ",")+`]}
	}}`)

	values, changed := MigrateLayout(root)(map[string]any{})
	var document struct {
		Lists map[string]struct {
			Columns []map[string]any `json:"columns"`
		} `json:"lists"`
	}
	require.NoError(t, json.Unmarshal([]byte(movedDocument(t, values, changed)), &document))
	require.Len(t, document.Lists, 2, "a damaged file, another version, no version and a list of no readable column leave nothing")
	require.JSONEq(t, `[{"id":"a","width":2},{"id":"b"},{"id":"c","width":8192},{"id":"d"},{"id":"e","hidden":true}]`, mustEncode(t, document.Lists["partial/mixed"].Columns),
		"a repeated id keeps the first, a width is a positive whole number cut at 8192, and only an explicit true hides")
	require.Len(t, document.Lists["partial/many"].Columns, maxLayoutColumns, "a list keeps at most 512 columns")
}

func mustEncode(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	require.NoError(t, err)
	return string(encoded)
}

func TestMigrateLayoutRunsOnceWhateverItFound(t *testing.T) {
	root := t.TempDir()
	migrate := MigrateLayout(root)
	values, changed := migrate(map[string]any{})
	require.JSONEq(t, layoutDefaultDocument, movedDocument(t, values, changed), "nothing to move still leaves a document")

	writeEarlierChoices(t, root, "kubernetes", earlierKubernetes)
	again, changed := migrate(values)
	require.False(t, changed, "the category holds a document now, so the earlier places are not read again")
	require.Equal(t, values, again)

	for name, held := range map[string]map[string]any{"an empty text": {"document": " "}, "not text": {"document": 4}} {
		_, changed = migrate(held)
		require.True(t, changed, "%s is no document", name)
	}
	_, changed = migrate(map[string]any{"document": layoutDocumentOf(2, "")})
	require.False(t, changed, "a document the person's own edits made is never replaced")
}

func TestMigrateLayoutKeepsTheValuesOfTheRestOfTheCategory(t *testing.T) {
	values, changed := MigrateLayout(t.TempDir())(map[string]any{"other": "kept"})
	require.True(t, changed)
	require.Equal(t, "kept", values["other"])
}

func TestMigrateLayoutLeavesWhatItReadInPlace(t *testing.T) {
	root := t.TempDir()
	writeEarlierChoices(t, root, "kubernetes", earlierKubernetes)
	writeEarlierSession(t, root, map[string]string{columnsSlot: earlierHost})
	_, changed := MigrateLayout(root)(map[string]any{})
	require.True(t, changed)

	kept, err := os.ReadFile(filepath.Join(root, "plugins", "kubernetes", "data", tableLayoutKey+".json"))
	require.NoError(t, err)
	require.JSONEq(t, earlierKubernetes, string(kept), "a delete that fails half-way could lose a choice: nothing is deleted")
	session, err := os.ReadFile(filepath.Join(root, sessionFileName))
	require.NoError(t, err)
	require.Contains(t, string(session), `host:problems`)
}

func TestMigrateLayoutDoesNotFollowALinkOutOfAPluginsDirectory(t *testing.T) {
	root := t.TempDir()
	outside := filepath.Join(t.TempDir(), "elsewhere.json")
	require.NoError(t, os.WriteFile(outside, []byte(earlierKubernetes), 0o600))
	directory := filepath.Join(root, "plugins", "linked", "data")
	require.NoError(t, os.MkdirAll(directory, 0o700))
	if err := os.Symlink(outside, filepath.Join(directory, tableLayoutKey+".json")); err != nil {
		t.Skipf("no symbolic links here: %v", err)
	}

	values, changed := MigrateLayout(root)(map[string]any{})
	require.JSONEq(t, layoutDefaultDocument, movedDocument(t, values, changed))
}

func TestMigrateLayoutKeepsTheDocumentWithinTheLimit(t *testing.T) {
	root := t.TempDir()
	pad := strings.Repeat("p", 1000)
	for i := range 60 {
		var lists []string
		for j := range 5 {
			lists = append(lists, fmt.Sprintf(`"scope-%d-%s-%d":{"columns":[{"id":"name"}]}`, j, pad, i))
		}
		writeEarlierChoices(t, root, fmt.Sprintf("plugin-%02d", i), `{"version":1,"lists":{`+strings.Join(lists, ",")+`}}`)
	}

	values, changed := MigrateLayout(root)(map[string]any{})
	document := movedDocument(t, values, changed)
	require.LessOrEqual(t, len(document), layoutDocumentLimit)
	require.Contains(t, document, `plugin-00/`, "what fits is kept, in the order of the keys")
	require.NotContains(t, document, `plugin-59/`, "what does not fit is left out, last key first")
}
