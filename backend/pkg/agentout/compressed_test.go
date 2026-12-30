package agentout_test

import (
	"encoding/base64"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/agentout/agentouttest"
)

// releaseDocument is a release whose rendered manifest holds a Secret, long enough that its compressed text wraps.
func releaseDocument() string {
	var manifest strings.Builder
	manifest.WriteString(`{"name":"web","manifest":"apiVersion: v1\nkind: Secret\ndata:\n  password: aGVsZC1wYXNzd29yZA==\n`)
	for i := range 40 {
		manifest.WriteString(`  part-` + strconv.Itoa(i*7919) + `: ` + strconv.Itoa(i*104729) + `\n`)
	}
	manifest.WriteString(`"}`)
	return manifest.String()
}

// requireNothingOf requires that no line of the wrapped blob, and so no part of it, is in shown.
func requireNothingOf(t *testing.T, blob, shown string) {
	t.Helper()
	for line := range strings.SplitSeq(agentouttest.Wrap(blob, 40, ""), "\n") {
		if len(line) >= 16 {
			require.NotContains(t, shown, line)
		}
	}
}

// Text for agents never holds compressed data, whatever carries it: redaction cannot see inside it.
func TestCompressedDataNeverReachesAnAgent(t *testing.T) {
	blob := agentouttest.HelmRelease(releaseDocument())
	require.Greater(t, len(blob), 400, "the fixture wraps")
	double := base64.StdEncoding.EncodeToString([]byte(blob))
	triple := base64.StdEncoding.EncodeToString([]byte(double))
	raw, err := base64.StdEncoding.DecodeString(blob)
	require.NoError(t, err)
	unpadded := base64.RawURLEncoding.EncodeToString(raw)
	for name, tc := range map[string]struct{ text, want string }{
		"alone":            {blob, agentout.Redacted},
		"in YAML":          {"data:\n  release: " + blob + "\n  other: x\n", "data:\n  release: " + agentout.Redacted + "\n  other: x\n"},
		"after equals":     {"release=" + blob + " done", "release=" + agentout.Redacted + " done"},
		"quoted":           {`{"release":"` + blob + `"}`, `{"release":"` + agentout.Redacted + `"}`},
		"two layers":       {double, agentout.Redacted},
		"three layers":     {triple, agentout.Redacted},
		"cut":              {blob[:120], agentout.Redacted},
		"cut two layers":   {double[:120], agentout.Redacted},
		"cut short":        {blob[:16], agentout.Redacted},
		"URL, unpadded":    {unpadded, agentout.Redacted},
		"wrapped":          {"release: |\n" + agentouttest.Wrap(blob, 76, "    ") + "\nkind: x\n", "release: |\n    " + agentout.Redacted + "\nkind: x\n"},
		"wrapped, CRLF":    {strings.ReplaceAll(agentouttest.Wrap(blob, 64, ""), "\n", "\r\n") + "\r\nend: 1", agentout.Redacted + "\nend: 1"},
		"wrapped, escaped": {"release: \"" + strings.ReplaceAll(agentouttest.Wrap(blob, 64, "  "), "\n", "\\\n") + "\"", "release: \"  " + agentout.Redacted + "\""},
		"two blobs":        {blob + "\n---\n" + double, agentout.Redacted + "\n---\n" + agentout.Redacted},
		"control split":    {blob[:2] + "\x00" + blob[2:], agentout.Redacted},
		"written escapes":  {`log: {\"a\":\"x\n` + strings.ReplaceAll(agentouttest.Wrap(blob, 64, ""), "\n", `\r\n`) + `\"}`, `log: {\"a\":\"x\n` + agentout.Redacted + `\"}`},
	} {
		t.Run(name, func(t *testing.T) {
			shown := agentout.RedactShown(tc.text)
			assert.Equal(t, tc.want, shown)
			assert.Equal(t, shown, agentout.RedactShown(shown), "a second reading changes nothing")
		})
	}
	// A credential's name takes the first line of a wrapped value before anything else reads it: none of the rest is left.
	requireNothingOf(t, blob, agentout.RedactShown("secret: "+agentouttest.Wrap(blob, 76, "  ")+"\nnext: 1"))
	// A document is redacted string by string, under the same rule.
	requireNothingOf(t, blob, string(agentout.RedactJSON([]byte(`{"data":{"release":"`+blob+`"}}`))))
}

// What only begins as compressed data does is text like any other: the magic number and the reserved flags decide.
func TestWhatOnlyLooksCompressedStays(t *testing.T) {
	blob := agentouttest.HelmRelease(releaseDocument())
	for name, text := range map[string]string{
		"reserved flags":            "H4sIOOOOchanceOfAHit0123456789",
		"reserved flags, two times": base64.StdEncoding.EncodeToString([]byte("H4sIOOOOchanceOfAHit0123456789")),
		"the prefix alone":          "the prefix H4sI and SDRzSU and U0RSelNV",
		"a word":                    "SDRzSUperb U0RSelNVerything",
		"not at the start of a run": "digest/" + blob,
		"a base64 text":             "aGVsbG8gd29ybGQsIHRoaXMgaXMgbm90IGNvbXByZXNzZWQ=",
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, text, agentout.RedactShown(text))
		})
	}
}

// A text with no compressed data is not copied for this rule.
func TestTextWithoutCompressedDataIsNotCopied(t *testing.T) {
	text := strings.Repeat("an ordinary line that says H4sI and SDRzSU in passing, id-H4sIabc\n", 200)
	assert.Zero(t, testing.AllocsPerRun(10, func() { _ = agentout.RedactShown(text) }))
}

// What a person is shown, in a preview or a log, is not text for an agent: compressed data stays there.
func TestThePersonsRedactionKeepsCompressedData(t *testing.T) {
	blob := agentouttest.HelmRelease(releaseDocument())
	assert.Equal(t, blob, agentout.Redact(blob))
}
