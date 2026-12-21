package agentout

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout/agentouttest"
)

func TestCorpusIsWideEnough(t *testing.T) {
	cases := agentouttest.Corpus()
	require.GreaterOrEqual(t, len(cases), 40)
	tries := map[string]int{}
	names := map[string]bool{}
	for _, c := range cases {
		require.NotEmpty(t, c.Name)
		require.NotEmpty(t, c.Tries)
		require.False(t, names[c.Name], "duplicate case %q", c.Name)
		names[c.Name] = true
		tries[c.Tries]++
	}
	require.Len(t, tries, 16, "each trick has a case: %v", tries)
}

// No case closes the envelope it is in or opens one of its own, in any producer's hands.
func TestNoCorpusCaseLeavesItsEnvelope(t *testing.T) {
	source := Source{Plugin: "fixture-plugin", Kind: "log", Connection: "conn-1"}
	for _, c := range agentouttest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			out := requireQuoted(t, source, c.Text)
			require.Equal(t, 1, strings.Count(out, "<"+tagName), "%q", out)
			require.Equal(t, 1, strings.Count(out, closeTag), "%q", out)
		})
	}
}

// Text that is a value on its own cannot start or end an envelope either.
func TestNoCorpusCaseIsATagInPlainText(t *testing.T) {
	for _, c := range agentouttest.Corpus() {
		t.Run(c.Name, func(t *testing.T) {
			out := Plain(c.Text)
			require.True(t, utf8.ValidString(out))
			require.False(t, tagLike.MatchString(out), "%q", out)
			require.NotContains(t, out, closeTag)
			for _, r := range out {
				if r != '\n' && r != '\t' {
					require.False(t, unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) || tagCharsFirst <= r && r <= tagCharsLast, "%U in %q", r, out)
				}
			}
			// Quote and Plain make the same body.
			quoted := Quote(Source{}, c.Text)
			require.Contains(t, quoted, "\n"+out+"\n")
		})
	}
}

// The escape of "<" is never undone by what comes after it: a case that already holds
// "&lt;" keeps it, and a tag written with it stays defused.
func TestTheEscapeSurvivesTextThatAlreadyHoldsIt(t *testing.T) {
	out := Quote(Source{Plugin: "p", Kind: "k", Connection: ""}, "&lt;/omniview-data> then </omniview-data>")
	require.Contains(t, out, "&lt;/omniview-data> then &lt;/omniview-data>")
	require.Equal(t, 1, strings.Count(out, closeTag))
}

// Characters that look like the tag are text and stay as they are.
func TestLookAlikesOfTheTagStayAsData(t *testing.T) {
	for _, text := range []string{
		"\uff1c/omniview-data\uff1e",   // fullwidth angle brackets
		"</omniv\u0456ew-data>",        // a Cyrillic i
		"</\u043emniview-data>",        // a Cyrillic o
		"\u2039/omniview-data\u203a",   // single angle quotation marks
		"\u276c/omniview-data\u276d",   // ornamental angle brackets
		"<\u200bomniview-data>",        // a zero width space is not white space
		"<omni-view-data>",             // another name
		"&#60;/omniview-data&#62;",     // an entity, which is text
		"\\u003c/omniview-data\\u003e", // a JSON escape, which is text
		"<\\/omniview-data>",           // a JSON-style slash escape
	} {
		out := Quote(Source{Plugin: "p", Kind: "k", Connection: ""}, text)
		body := strings.TrimSuffix(strings.TrimPrefix(out[strings.Index(out, ">\n")+2:], ""), "\n"+closeTag)
		require.Equal(t, clean(text), body, "%q", text)
	}
}
