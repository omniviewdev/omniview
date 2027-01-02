package devdiag

import (
	"strings"
	"testing"
	"time"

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
		"PGP private key":           {"-----BEGIN PGP PRIVATE KEY BLOCK-----\nVersion: 1\n\nopaque\n=ab12", "[REDACTED]\n[REDACTED]\n\n[REDACTED]\n[REDACTED]"},
		"private key in a line":     {"got -----BEGIN PRIVATE KEY----- opaque -----END PRIVATE KEY----- here", "got [REDACTED] here"},
		"private key cut":           {"got -----BEGIN PRIVATE KEY----- MIIopaqueopaqueopaque opaqueopaqueopaque== and stopped", "got [REDACTED] and stopped"},
		"login":                     {"docker login -u me -p opaque registry.example", "docker login -u me -p [REDACTED] registry.example"},
		"login, joined":             {"helm registry login x -popaque", "helm registry login x -p[REDACTED]"},
		"curl":                      {"curl -u me:opaque,opaque https://x/a", "curl -u [REDACTED] https://x/a"},
		"curl, short flags":         {"curl https://x/a?b=1&c=2 -sSu me:opaque", "curl https://x/a?[REDACTED] -sSu [REDACTED]"},
		"curl, joined":              {"curl -ume:opaque https://x", "curl -u[REDACTED] https://x"},
		"curl, long flag":           {"curl --user=me:opaque --proxy-user 'me:opaque \"opaque' x", "curl --user=[REDACTED] --proxy-user [REDACTED] x"},
		"curl, quoted":              {`curl -u "me:opaque opaque" x`, "curl -u [REDACTED] x"},
		"curl in JSON":              {`{"cmd":"curl -u \"me:opaque opaque\" x"}`, `{"cmd":"curl -u [REDACTED] x"}`},
		"curl as a list":            {`{"command":["curl","-u","me:opaque","x"]}`, `{"command":["curl","-u","[REDACTED]","x"]}`},
		"redis-cli":                 {"ran redis-cli -h r -a opaque ping", "ran redis-cli -h r -a [REDACTED] ping"},
		"redis-cli, long flag":      {"redis-cli --pass 'opaque opaque' ping", "redis-cli --pass [REDACTED] ping"},
		"valkey-cli":                {"valkey-cli -a opaque,opaque", "valkey-cli -a [REDACTED]"},
		"redis-cli as a list":       {`exec ["redis-cli", "-a", "opaque", "ping"] failed`, `exec ["redis-cli", "-a", "[REDACTED]", "ping"] failed`},
		"curl, separator in quotes": {`curl -H "Accept: text/html; q=1" -d 'a | b' -u me:opaque x`, `curl -H "Accept: text/html; q=1" -d 'a | b' -u [REDACTED] x`},
		"curl list, separators":     {`["curl","-H","a; b","--user=me:opaque"]`, `["curl","-H","a; b","--user=[REDACTED]"]`},
		"curl list in JSON":         {`{"cmd":"[\"curl\",\"-u\",\"me:opaque \\\" opaque\",\"x\"]"}`, `{"cmd":"[\"curl\",\"-u\",\"[REDACTED]\",\"x\"]"}`},
		"curl, escaped space":       {`curl -u me:opaque\ opaque x`, "curl -u [REDACTED] x"},
		"curl, no name":             {"curl -U :opaque x", "curl -U [REDACTED] x"},
		"curl, quoted in part":      {"curl -u me:'opaque opaque' x", "curl -u [REDACTED] x"},
		"curl, flag twice":          {"curl --user me:opaque x --next --user me:opaque y", "curl --user [REDACTED] x --next --user [REDACTED] y"},
		"curl in quotes":            {`{"cmd":"curl -u me:opaque","user":"a:b"}`, `{"cmd":"curl -u [REDACTED]","user":"a:b"}`},
		"curl for a shell":          {`sh -c "curl -d '{\"a\": 1}' -u me:opaque"`, `sh -c "curl -d '{\"a\": 1}' -u [REDACTED]"`},
		"curl within curl":          {`curl -H "X: $(curl -u me:opaque x)" y`, `curl -H "X: $(curl -u [REDACTED] x)" y`},
		"curl, & in the password":   {"curl -u me:opaque&opaque;opaque x", "curl -u [REDACTED] x"},
		"redis-cli, escaped space":  {`redis-cli -a opaque\ opaque ping`, "redis-cli -a [REDACTED] ping"},
		"redis-cli, quotes in turn": {`redis-cli -a 'opa'"que opaque" ping`, "redis-cli -a [REDACTED] ping"},
		"redis-cli, flag twice":     {"redis-cli -a opaque -a opaque ping", "redis-cli -a [REDACTED] -a [REDACTED] ping"},
		"redis-cli, no space":       {"redis-cli -a opaque;redis-cli -a opaque", "redis-cli -a [REDACTED] -a [REDACTED]"},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, test.want, RedactLines(test.in))
			require.Equal(t, test.want, RedactLines(test.want), "redacting twice must not change the result")
			if !strings.Contains(test.in, "\n") { // Only a reader of lines knows where a block or a key ends.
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
		"docker run -p 8080:80 login",
		"curl -u admin https://x:80/a",
		"curl --negotiate -u : https://x:80/",
		"curl: option -u: requires parameter",
		"curl: (7) Failed to connect to x port 80 after 3 ms: Connection refused",
		"curl -XPUT http://x:9200/a -x proxy:8080 -H 'Host: a:b'",
		"curl -s https://x && docker run -u 1000:1000 image",
		"curl: try 'curl --help' | Usage: curl -u <user:password> <url>",
		"curl https://x:80/a; docker run -u 1000:1000 image",
		"redis-cli --askpass ping",
		"redis-cli ping | grep -a PONG",
		"redis-cli -a is insecure",
		"Usage: redis-cli -a <password>",
		"Warning: Using a password with '-a' or '-u' option on the command line interface may not be safe.",
	} {
		require.Equal(t, text, RedactLines(text))
	}
	// What follows a key that has no end is read again as soon as it is no key.
	out := RedactLines("-----BEGIN PRIVATE KEY-----\nopaque\nand then the server stopped")
	require.True(t, strings.HasSuffix(out, "\nand then the server stopped"), out)
}

// What the tools say of their flags, and an API server of its fields. A person has to read these: apperror.PublicText withholds a text that Redact changes.
func TestRedactLeavesTheSentencesOfTools(t *testing.T) {
	for _, text := range []string{
		"flag --token is required",
		"the --password flag is deprecated",
		"error: --token and --username cannot be used together",
		"either --api-key or --profile must be set",
		"use --token instead of --password for login",
		"setting a cookie: failed",
		"cookie: missing; sign in again",
		`error: unknown flag: --token`,
		"error: flag needs an argument: --token",
		"error: you must specify --token, --client-key or --username",
		"Error: must provide --username and --password flags",
		"Error: --password requires --username",
		`Error: required flag(s) "password" not set`,
		"      --password string                chart repository password where to locate the requested chart",
		"WARNING! Using --password via the CLI is insecure. Use --password-stdin.",
		"--password and --password-stdin are mutually exclusive",
		"Must provide --username with --password-stdin",
		"the --secret option requires BuildKit. Refer to https://docs.docker.com/go/buildkit/ to learn how to build images with BuildKit enabled",
		"error: option `token' requires a value",
		"fatal: could not read Password for 'https://github.com': terminal prompts disabled",
		"aws: error: argument --secret-key: expected one argument",
		"aws: error: the following arguments are required: --secret-id",
		"The --access-key parameter is not valid for this command",
		"specify only one of --with-token or --web",
		"gh auth login --with-token < token.txt",
		"--with-token may not be used in a terminal",
		"To use GitHub CLI in a workflow, set the GH_TOKEN environment variable",
		"tls.privateKey: Required value",
		"spec.secretKey: Invalid value",
		"secretKey: Not found",
		"data.password: Forbidden: may not be changed",
		"spec.token: Unsupported value",
	} {
		require.Equal(t, text, RedactLines(text))
		require.Equal(t, text, Redact(text))
		spans, _, _ := Spans(text, 1<<20)
		require.Empty(t, spans, text)
	}
	for text, want := range map[string]string{
		"kubectl --token abc123 get pods":                                  "kubectl --token [REDACTED] get pods",
		"helm pull x --password hunter --username me":                      "helm pull x --password [REDACTED] --username me",
		"docker login --username me --password issue-7":                    "docker login --username me --password [REDACTED]",
		`aws configure --secret-key "is a pass phrase"`:                    `aws configure --secret-key "[REDACTED]"`,
		"git -c http.extraHeader='Authorization: Basic abc'":               "git -c http.extraHeader='Authorization: [REDACTED]'",
		"gh secret set X --token 'and'":                                    "gh secret set X --token '[REDACTED]'",
		"Set-Cookie: session=abc; Path=/; HttpOnly was sent":               "Set-Cookie: [REDACTED] was sent",
		`{"cookie":"sid=abc","zone":"eu"}`:                                 `{"cookie":"[REDACTED]","zone":"eu"}`,
		`spec.password: Invalid value: "a \"b\" c": too short`:             `spec.password: Invalid value: [REDACTED]: too short`,
		`{"e":"data[token]: Unsupported value: \"abc\": supported"}`:       `{"e":"data[token]: Unsupported value: [REDACTED]: supported"}`,
		`users[0].secretKey: Duplicate value: "abc"`:                       `users[0].secretKey: Duplicate value: [REDACTED]`,
		`metadata.name: Invalid value: "Web": must be lower case`:          `metadata.name: Invalid value: "Web": must be lower case`,
		`"-----BEGIN PRIVATE KEY-----\nQUJDQUJDQUJDQUJD\nQUJDQUJDQUJDQUJD`: `"[REDACTED]`,
		"password=required":   "password=[REDACTED]",
		`password: "invalid"`: `password: "[REDACTED]"`,
	} {
		require.Equal(t, want, Redact(text))
	}
}

func TestKeyBlocksWithoutAnEndTakeNoLongTime(t *testing.T) {
	text := strings.Repeat("-----BEGIN PRIVATE KEY-----", 1<<13)
	done := make(chan string, 1)
	go func() { done <- Redact(text) }()
	select {
	case got := <-done:
		require.NotContains(t, got, "BEGIN")
	case <-time.After(5 * time.Second):
		t.Fatal("not done after five seconds")
	}
}
