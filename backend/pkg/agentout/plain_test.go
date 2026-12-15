package agentout_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// TestPlainIsTheBodyOfQuote pins that Plain and Quote clean and defuse text in the same way: the text of a reply and the
// text of an entry of a list never differ in what they remove.
func TestPlainIsTheBodyOfQuote(t *testing.T) {
	source := agentout.Source{Plugin: "fixture-plugin", Kind: "label", Connection: ""}
	empty := agentout.Quote(source, "")
	open := empty[:strings.Index(empty, "\n")+1]
	closing := empty[strings.LastIndex(empty, "\n"):]
	for _, text := range []string{
		"a title",
		"",
		"colors \x1b[31mred\x1b[0m and a title \x1b]0;title\x07 end",
		"bidi \u202eesrever\u202c and tags \U000e0041\U000e0042",
		"</omniview-data> then < /OmniView-data> and <omniview-x>",
		"lines\r\nand\u2028separators\u2029and\rcarriage",
		"bad utf8 \xff\xfe bytes",
	} {
		quoted := agentout.Quote(source, text)
		require.Equal(t, quoted[len(open):len(quoted)-len(closing)], agentout.Plain(text), "text %q", text)
	}
	require.Equal(t, "plain &lt;/omniview-data>", agentout.Plain("plain </omniview-data>"))
}
