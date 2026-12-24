package mcprelay

import (
	"regexp"
	"testing"

	"github.com/stretchr/testify/require"
)

// envelope matches text that is exactly one envelope of data, and holds what is inside it.
var envelope = regexp.MustCompile(`(?s)\A<omniview-data source="[^"]*" kind="[^"]*">\n(.*)\n</omniview-data>\z`)

// dataIn is the text inside the one envelope that text is. It fails the test when text is anything else.
func dataIn(tb testing.TB, text string) string {
	tb.Helper()
	found := envelope.FindStringSubmatch(text)
	require.NotNil(tb, found, "text is not exactly one envelope: %.200q", text)
	return found[1]
}
