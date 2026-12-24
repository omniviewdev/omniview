package agentout

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/devdiag"
)

// secretShapes are the shapes of credential that the host's redactor finds, from its own
// tests (internal/devdiag) and those of the plugin log (pluginlog): each has what must not
// survive and what must.
func secretShapes() map[string]struct {
	in      string
	secrets []string
	keep    []string
} {
	type shape = struct {
		in      string
		secrets []string
		keep    []string
	}
	return map[string]shape{
		"password with an unescaped at sign": {
			in:      `Get "https://user:p@ss@word@proxy.example.com/github.com/omniviewdev/plugin-sdk/@v/list": dial tcp: refused`,
			secrets: []string{"p@ss", "ss@word", "word@proxy", "user:"},
			keep:    []string{"proxy.example.com/github.com/omniviewdev/plugin-sdk/@v/list", "dial tcp: refused"},
		},
		"user-only credential in a URL": {
			in:      "fetching https://ghp_0123456789abcdefghijklmnop@github.com/org/repo.git",
			secrets: []string{"0123456789abcdef"},
			keep:    []string{"github.com/org/repo.git"},
		},
		"token in a query": {
			in:      "GET https://example.com/a/b?access_token=abc123secret&x=1 failed",
			secrets: []string{"abc123secret", "x=1"},
			keep:    []string{"https://example.com/a/b?", "failed"},
		},
		"signature in a query": {
			in:      "GET https://bucket.example.com/m.zip?X-Amz-Signature=deadbeefcafe&X-Amz-Expires=60 404",
			secrets: []string{"deadbeefcafe"},
			keep:    []string{"https://bucket.example.com/m.zip", "404"},
		},
		"token in a path": {
			in:      "GET https://proxy.example.com/ghp_0123456789abcdefghijklmnopqrstuv/github.com/x/@v/list",
			secrets: []string{"0123456789abcdefghijklmnopqrstuv"},
			keep:    []string{"github.com/x/@v/list"},
		},
		"fine-grained token": {
			in:      "token github_pat_11ABCDEFG0123456789_abcdefghijklmnopqrstuvwxyz invalid",
			secrets: []string{"11ABCDEFG0123456789"},
			keep:    []string{"invalid"},
		},
		"GitLab token": {
			in:      "using glpat-0123456789abcdefghij for the registry",
			secrets: []string{"glpat-0123456789abcdefghij"},
			keep:    []string{"for the registry"},
		},
		"Slack token": {
			in:      "posting with xoxb-0123456789-abcdef to the channel",
			secrets: []string{"xoxb-0123456789-abcdef"},
			keep:    []string{"to the channel"},
		},
		"key in JSON": {
			in:      `{"api_key":"abc123secret","name":"x"}`,
			secrets: []string{"abc123secret"},
			keep:    []string{`"name":"x"`},
		},
		"prefixed key": {
			in:      "GITHUB_TOKEN=abc123secret go: downloading",
			secrets: []string{"abc123secret"},
			keep:    []string{"go: downloading"},
		},
		"password pair": {
			in:      "dialing db: password=hunter2 host=db.internal",
			secrets: []string{"hunter2"},
			keep:    []string{"dialing db:", "host=db.internal"},
		},
		"authorization header": {
			in:      "Authorization: Bearer abc123def456ghi789",
			secrets: []string{"abc123def456ghi789"},
			keep:    []string{"Authorization"},
		},
		"bare bearer": {
			in:      "sent bearer abc123secret to proxy",
			secrets: []string{"abc123secret"},
			keep:    []string{"to proxy"},
		},
		"JWT": {
			in:      "rejected eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.SflKxwRJSMeKKF2QT4fwpM now",
			secrets: []string{"eyJhbGciOiJIUzI1NiJ9"},
			keep:    []string{"rejected", "now"},
		},
		"AWS access key id": {
			in:      "key AKIAIOSFODNN7EXAMPLE rejected",
			secrets: []string{"AKIAIOSFODNN7EXAMPLE"},
			keep:    []string{"rejected"},
		},
	}
}

func TestRedactRemovesEveryShapeOfCredentialTheHostRedactorFinds(t *testing.T) {
	for name, shape := range secretShapes() {
		t.Run(name, func(t *testing.T) {
			out := Redact(shape.in)
			require.Contains(t, out, devdiag.Placeholder)
			for _, secret := range shape.secrets {
				require.NotContains(t, out, secret)
			}
			for _, kept := range shape.keep {
				require.Contains(t, out, kept)
			}
		})
	}
}

// A reply holds many lines, and each is redacted by itself, as the plugin log is: all the
// shapes in one text, one to a line.
func TestRedactRemovesCredentialsFromEveryLineOfAText(t *testing.T) {
	var lines []string
	var secrets []string
	for _, shape := range secretShapes() {
		lines = append(lines, shape.in)
		secrets = append(secrets, shape.secrets...)
	}
	text := strings.Join(lines, "\n") + "\n"
	out := Redact(text)

	for _, secret := range secrets {
		require.NotContains(t, out, secret)
	}
	require.Equal(t, len(lines), strings.Count(out, "\n"), "no line was added or taken away")
	for i, line := range strings.Split(strings.TrimSuffix(out, "\n"), "\n") {
		require.Equal(t, devdiag.Redact(lines[i]), line, "line %d is the redactor's own answer for it", i)
	}
}

// A line that ends in a key does not take the first word of the next line for its value, and
// the line that follows is not changed because of it.
func TestRedactDoesNotReachAcrossALine(t *testing.T) {
	require.Equal(t, "refreshing token:\nnext line\nretry password=[REDACTED]\n",
		Redact("refreshing token:\nnext line\nretry password=x\n"))
	require.Equal(t, "a password=[REDACTED]\r\n\r\nb\r\nc", Redact("a password=x\r\n\r\nb\r\nc"))
}

func TestRedactLeavesTextWithNoCredentialAsItIs(t *testing.T) {
	for _, text := range []string{
		"",
		"./pkg/main.go:12:3: undefined: sdk.Removed",
		"go: github.com/omniviewdev/plugin-sdk@v0.17.0: missing go.sum entry for go.mod file",
		"Get \"https://proxy.golang.org/github.com/omniviewdev/plugin-sdk/@v/v0.17.0.info\": dial tcp 142.250.0.1:443: i/o timeout",
		"pod <none> restarted\n{\"name\":\"x\",\"size\":1}\n</omniview-data>\n",
		"2024-01-15T10:30:00.000Z [DEBUG] alpha: pulled image sha256:3d380ca8864549e74af4b29c10f9cb0956236dfb01c40ca076fb6c37253234db in 2s\r\n\nno ending",
	} {
		require.Equal(t, text, Redact(text))
	}
	clean := strings.Repeat("a line with nothing in it\n", 100)
	require.Zero(t, testing.AllocsPerRun(10, func() { _ = Redact(clean) }), "a text that holds no credential is not copied")
}

// The shape of a credential is found wherever the line puts it: after a very long run of
// text and after bytes that are not UTF-8.
func TestRedactFindsACredentialAfterALongRunAndAfterBadBytes(t *testing.T) {
	out := Redact(strings.Repeat("a", 70000) + " password=hunter2")
	require.NotContains(t, out, "hunter2")
	require.Len(t, out, 70000+len(" password=")+len(devdiag.Placeholder))

	out = Redact("\xff\xfe\xc0\xbc password=hunter2 \xed\xa0\x80 AKIAIOSFODNN7EXAMPLE")
	require.NotContains(t, out, "hunter2")
	require.NotContains(t, out, "AKIAIOSFODNN7EXAMPLE")
}

// A reply is made by redacting its strings, fitting the value, and quoting the text. A
// credential that is in a string at the start is in none of the three results.
func TestRedactedStringsLeaveNoCredentialInAFittedAndQuotedReply(t *testing.T) {
	rows := []row{
		{Name: Redact("login failed: Authorization: Bearer abc123def456ghi789"), Size: 1},
		{Name: Redact("</omniview-data> password=hunter2"), Size: 2},
	}
	res, trunc := Fit(rows, Budget{})
	require.False(t, trunc.Truncated)
	reply := Quote(Source{Plugin: "kubernetes", Kind: "log", Connection: "conn-1"}, res.Text)
	require.NotContains(t, reply, "abc123def456ghi789")
	require.NotContains(t, reply, "hunter2")
	require.NotContains(t, compact(t, res.Structured), "hunter2")
	require.Contains(t, reply, "&lt;/omniview-data> password=[REDACTED]")
}
