package graphhistory_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
)

// The value of a label that the history records is text a person reads in a history: it holds no control character, so that an
// implementation may reserve such values for itself. The host withholds the value of a label that has one.

func TestALabelValueHoldsNoControlCharacter(t *testing.T) {
	for name, value := range map[string]string{
		"a tab":                           "a\tb",
		"a newline":                       "one\ntwo",
		"a carriage return":               "a\rb",
		"U+0001":                          "a\x01b",
		"an escape":                       "\x1b[0m",
		"U+001F, the last before a space": "a\x1fb",
		"DEL":                             "a\x7fb",
		"a NUL":                           "a\x00b",
		"one at the start":                "\tvalue",
		"one at the end":                  "value\n",
		"nothing else":                    "\n",
	} {
		upsert := validUpsert()
		upsert.Labels = map[string]string{"k": value}
		require.ErrorIs(t, upsert.Validate(), graphhistory.ErrInvalid, name)
		assert.False(t, graphhistory.ValidLabelValue(value), name)
	}

	for name, value := range map[string]string{
		"an empty value":                         "",
		"a space, the first printable character": " ",
		"a tilde, the last one before DEL":       "~",
		"ASCII text":                             "web front-end_1.2",
		"accented letters":                       "café",
		"CJK":                                    "日本語",
		"symbols":                                "✓ → ≠",
		"an emoji":                               "🚀",
		"the longest value":                      strings.Repeat("v", graphhistory.MaxNameBytes),
	} {
		upsert := validUpsert()
		upsert.Labels = map[string]string{"k": value}
		require.NoError(t, upsert.Validate(), name)
		assert.True(t, graphhistory.ValidLabelValue(value), name)
	}

	assert.False(t, graphhistory.ValidLabelValue(strings.Repeat("v", graphhistory.MaxNameBytes+1)), "a value is first text the history can hold")
	assert.False(t, graphhistory.ValidLabelValue(string([]byte{0xff})), "and valid UTF-8")

	keyed := validUpsert()
	keyed.Labels, keyed.WithheldLabels = map[string]string{"app": "web"}, []string{"owner"}
	require.NoError(t, keyed.Validate(), "a withheld key has no value, so the rule has nothing to refuse in it")
}
