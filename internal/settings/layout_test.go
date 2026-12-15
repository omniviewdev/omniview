package categories

import (
	"fmt"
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
