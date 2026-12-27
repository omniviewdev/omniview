package bundle

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/stretchr/testify/require"
)

// The token of each spelling is its own, so that a leak names its source. It is in two halves for the spellings that part it.
const tokenHead, tokenTail = "RgZZq8VA8VMpm6", "Aff69ZUu8nnLdS"

// hostileSpellings are a bearer token as a plugin can write it, so that a person reads it and a pattern need not.
func hostileSpellings() map[string]string {
	t, a, b := tokenHead+tokenTail, tokenHead, tokenTail
	return map[string]string{
		"plain":                            "Bearer " + t,
		"control in the word":              "Be\x01arer " + t,
		"zero width in the word":           "Bea\u200brer " + t,
		"variation selector in the word":   "Bear\ufe0fer " + t,
		"control in the token":             "Bearer " + a + "\x02" + b,
		"DEL in the token":                 "Bearer " + a + "\x7f" + b,
		"zero width in the token":          "Bearer " + a + "\u200b" + b,
		"zero width joiner in the token":   "Bearer " + a + "\u200d" + b,
		"soft hyphen in the token":         "Bearer " + a + "\u00ad" + b,
		"grapheme joiner in the token":     "Bearer " + a + "\u034f" + b,
		"colour code in the token":         "Bearer " + a + "\x1b[31m" + b + "\x1b[0m",
		"override in the token":            "Bearer " + a + "\u202e" + b,
		"no-break space":                   "Bearer\u00a0" + t,
		"narrow no-break space":            "Bearer\u202f" + t,
		"ideographic space":                "Bearer\u3000" + t,
		"line break for the space":         "Bearer\n" + t,
		"Windows line break for the space": "Bearer\r\n" + t,
		"control for the space":            "Bearer\x03" + t,
		"zero width for the space":         "Bearer\u200b" + t,
		"byte order mark first":            "\ufeffBearer " + t,
		"several at once":                  "B\u200be\x01arer\u00a0" + a + "\u2060" + b,
		"header":                           "Authorization: Bearer " + a + "\u200b" + b,
		"in JSON, escaped":                 `{"authorization":"Bearer ` + a + `\u200b` + b + `"}`,
		"in JSON, escaped control in word": `{"h":"Be\u0001arer ` + t + `"}`,
		"line break in the token":          "Bearer " + a + "\n" + b,
		"quoted token":                     `Bearer "` + t + `"`,
		"colour codes around the word":     "\x1b[32mBearer\x1b[0m " + t,
	}
}

// A plugin's log is JSON as hclog writes it, or text from a plugin of an older SDK. The bundle holds its lines, and no token of
// them, also where the file was written before the log was redacted this well: it is written here as it came.
func TestThePluginsLogIsInTheBundleWithoutItsCredentials(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for name, value := range hostileSpellings() {
		t.Run(name, func(t *testing.T) {
			dir, _ := fixture(t, now)
			var written bytes.Buffer
			logger := hclog.New(&hclog.LoggerOptions{Name: "kubernetes", Output: &written, Level: hclog.Debug, JSONFormat: true,
				TimeFn: func() time.Time { return now.Add(-time.Minute) }})
			logger.Warn("field-marker request refused", "error", value)
			logger.Warn("message-marker " + value)
			logger.Debug("debug-marker")
			text := now.Add(-time.Minute).Format("2006-01-02T15:04:05.000Z") + " [ERROR] kubernetes: text-marker " + value + "\n"
			writeFile(t, filepath.Join(dir, "logs", "plugin.kubernetes.log"), written.String()+text)

			built, err := Build(context.Background(), baseOptions(dir, now))
			require.NoError(t, err)
			var archive bytes.Buffer
			require.NoError(t, built.WriteZip(&archive))
			log := string(zipEntries(t, archive.Bytes())["logs/plugin.kubernetes.jsonl"])

			for _, marker := range []string{"field-marker", "message-marker", "text-marker"} {
				require.Contains(t, log, marker)
			}
			require.NotContains(t, log, "debug-marker")
			require.NotContains(t, log, tokenHead, log)
			// What a real line break parts from a token is a line of its own, which no pattern knows.
			if name != "line break in the token" {
				require.NotContains(t, log, tokenTail, log)
			}
		})
	}
}

// A record keeps its time, its level and what the plugin said.
func TestAPluginsRecordKeepsItsTimeLevelAndFields(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	at := now.Add(-time.Minute).Format(time.RFC3339Nano)
	writeFile(t, filepath.Join(dir, "logs", "plugin.kubernetes.log"), strings.Join([]string{
		`{"@level":"error","@message":"list failed","@module":"kubernetes","@timestamp":"` + at + `","resource":"widgets","count":3}`,
		`{"@level":"info","@message":"old","@timestamp":"` + now.Add(-3*time.Hour).Format(time.RFC3339Nano) + `"}`,
	}, "\n")+"\n")

	built, err := Build(context.Background(), baseOptions(dir, now))
	require.NoError(t, err)
	var archive bytes.Buffer
	require.NoError(t, built.WriteZip(&archive))
	log := string(zipEntries(t, archive.Bytes())["logs/plugin.kubernetes.jsonl"])

	require.JSONEq(t, `{"ts":"`+at+`","level":"error","msg":"kubernetes: list failed count=3 resource=widgets"}`, strings.TrimSpace(log))
}
