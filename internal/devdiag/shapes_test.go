package devdiag

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// Each text holds "opaque" in the place of a credential, and what is kept says what the text was about.
func TestRedactLinesFindsACredentialInEachOfItsForms(t *testing.T) {
	for name, test := range map[string]struct{ in, want string }{
		"flag":                         {"ran login --password opaque --user me", "ran login --password [REDACTED] --user me"},
		"flag with a prefix":           {"--registry-token opaque1 failed", "--registry-token [REDACTED] failed"},
		"quoted flag":                  {`x --api-key "opaque opaque" y`, `x --api-key "[REDACTED]" y`},
		"temporary AWS key":            {"key ASIAIOSFODNN7EXAMPLE rejected", "key [REDACTED] rejected"},
		"JSON in a string":             {`body: "{\"user\":\"me\",\"password\":\"opaque\",\"zone\":\"eu\"}"`, `body: "{\"user\":\"me\",\"password\":\"[REDACTED]\",\"zone\":\"eu\"}"`},
		"JSON in a string in a string": {`{\\\"password\\\":\\\"opaque\\\"}`, `{\\\"password\\\":\\\"[REDACTED]\\\"}`},
		"private key by name":          {"private_key=opaque secretKey: opaque", "private_key=[REDACTED] secretKey: [REDACTED]"},
		"kubeconfig":                   {"user:\n  client-key-data: opaque\n  client-certificate-data: opaque", "user:\n  client-key-data: [REDACTED]\n  client-certificate-data: [REDACTED]"},
		"value on the next line":       {"spec:\n  token:\n    opaque\n  zone: eu", "spec:\n  token:\n    [REDACTED]\n  zone: eu"},
		"JSON value on the next line":  {"{\n  \"password\":\n    \"opaque\",\n  \"zone\": \"eu\"\n}", "{\n  \"password\":\n    [REDACTED]\n  \"zone\": \"eu\"\n}"},
		"block":                        {"client-key-data: >-\n  opaque\n  opaque\nzone: eu", "client-key-data: [REDACTED]\n  [REDACTED]\n  [REDACTED]\nzone: eu"},
		"private key": {
			"read\n-----BEGIN RSA PRIVATE KEY-----\nProc-Type: 4,ENCRYPTED\n\nopaque\nopaque==\n-----END RSA PRIVATE KEY-----\nand failed",
			"read\n[REDACTED]\n[REDACTED]\n\n[REDACTED]\n[REDACTED]\n[REDACTED]\nand failed",
		},
		"PGP private key":       {"-----BEGIN PGP PRIVATE KEY BLOCK-----\nopaque", "[REDACTED]\n[REDACTED]"},
		"private key in a line": {"got -----BEGIN PRIVATE KEY----- opaque -----END PRIVATE KEY----- here", "got [REDACTED] here"},
		"private key cut":       {"got -----BEGIN PRIVATE KEY----- opaque opaque", "got [REDACTED]"},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, test.want, RedactLines(test.in))
			require.Equal(t, test.want, RedactLines(test.want), "redacting twice must not change the result")
			if name != "block" { // Only a reader of lines knows where a block ends.
				require.NotContains(t, Redact(test.in), "opaque")
			}
		})
	}
}

func TestRedactLinesLeavesOrdinaryWords(t *testing.T) {
	for _, text := range []string{
		"password reset failed",
		"Couldn't read kubeconfig: no such file",
		"the token expired, sign in again",
		"flag needs an argument: --password",
		"unknown flag: --token --verbose",
		"wrong --password-file /etc/x",
		"private key is missing",
		"credentials:\n  name: registry\n  zone: eu",
		"tokens:\n  - eu-west\nzone: eu",
		"refreshing token:\nnext line",
		"a public key\n-----BEGIN PUBLIC KEY-----\nAAAA\n-----END PUBLIC KEY-----",
		"ASIA region",
	} {
		require.Equal(t, text, RedactLines(text))
	}
	// What follows a key that has no end is read again as soon as it is a sentence.
	out := RedactLines("-----BEGIN PRIVATE KEY-----\nopaque\nand then the server stopped")
	require.True(t, strings.HasSuffix(out, "\nand then the server stopped"), out)
}
