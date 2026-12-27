package bundle

import (
	"bytes"
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
	"go.opentelemetry.io/otel/trace"
	collogpb "go.opentelemetry.io/proto/otlp/collector/logs/v1"
	commonpb "go.opentelemetry.io/proto/otlp/common/v1"
	logspb "go.opentelemetry.io/proto/otlp/logs/v1"

	"github.com/omniviewdev/omniview/internal/knownnames"
	"github.com/omniviewdev/omniview/internal/telemetry/hub"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/store"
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
			logger := hclog.New(&hclog.LoggerOptions{Name: "acme", Output: &written, Level: hclog.Debug, JSONFormat: true,
				TimeFn: func() time.Time { return now.Add(-time.Minute) }})
			logger.Warn("field-marker request refused", "error", value)
			logger.Warn("message-marker " + value)
			logger.Debug("debug-marker")
			text := now.Add(-time.Minute).Format("2006-01-02T15:04:05.000Z") + " [ERROR] acme: text-marker " + value + "\n"
			writeFile(t, filepath.Join(dir, "logs", "plugin.acme.log"), written.String()+text)

			built, err := Build(context.Background(), acmeOptions(dir, now))
			require.NoError(t, err)
			var archive bytes.Buffer
			require.NoError(t, built.WriteZip(&archive))
			log := string(zipEntries(t, archive.Bytes())["logs/plugin.acme.jsonl"])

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
	writeFile(t, filepath.Join(dir, "logs", "plugin.acme.log"), strings.Join([]string{
		`{"@level":"error","@message":"list failed","@module":"acme","@timestamp":"` + at + `","resource":"widgets","count":3}`,
		`{"@level":"info","@message":"old","@timestamp":"` + now.Add(-3*time.Hour).Format(time.RFC3339Nano) + `"}`,
	}, "\n")+"\n")

	built, err := Build(context.Background(), acmeOptions(dir, now))
	require.NoError(t, err)
	var archive bytes.Buffer
	require.NoError(t, built.WriteZip(&archive))
	log := string(zipEntries(t, archive.Bytes())["logs/plugin.acme.jsonl"])

	require.JSONEq(t, `{"ts":"`+at+`","level":"error","msg":"acme: list failed count=3 resource=widgets"}`, strings.TrimSpace(log))
}

// Another plugin whose id begins with the selected one's has a log of its own beside it, live and rotated.
func TestAPluginsLogHoldsNoLineOfItsNeighbour(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	line := func(marker string) string {
		return `{"@level":"info","@message":"` + marker + `","@timestamp":"` + now.Add(-time.Minute).Format(time.RFC3339Nano) + `"}` + "\n"
	}
	logs := filepath.Join(dir, "logs")
	writeFile(t, filepath.Join(logs, "plugin.acme.log"), line("own-live"))
	writeFile(t, filepath.Join(logs, "plugin.acme-"+now.Add(-2*time.Minute).Format("2006-01-02T15-04-05.000")+".log"), line("own-rotated"))
	writeFile(t, filepath.Join(logs, "plugin.acme-tools.log"), line("neighbour-live"))
	writeFile(t, filepath.Join(logs, "plugin.acme-tools-"+now.Format("2006-01-02T15-04-05.000")+".log"), line("neighbour-rotated"))

	opts := acmeOptions(dir, now)
	built, err := Build(context.Background(), opts)
	require.NoError(t, err)
	var archive bytes.Buffer
	require.NoError(t, built.WriteZip(&archive))
	log := string(zipEntries(t, archive.Bytes())["logs/plugin.acme.jsonl"])

	require.Contains(t, log, "own-live")
	require.Contains(t, log, "own-rotated")
	require.NotContains(t, log, "neighbour")
}

// A line that an earlier release wrote into the host's log was redacted by the rules of then.
func TestAnOldLineOfTheHostsLogIsRedactedAsOneOfNow(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	writeFile(t, filepath.Join(dir, "logs", "omniview.log"),
		`{"level":"warn","ts":`+strconv.FormatInt(now.Add(-time.Minute).Unix(), 10)+`,"msg":"old-marker Bea\u200brer `+tokenHead+tokenTail+`"}`+"\n")

	log := bundledLog(t, dir, now, "logs/host.jsonl")

	require.Contains(t, log, "old-marker")
	require.NotContains(t, log, tokenHead)
}

// A bare account number is replaced as one within an ARN is; an id, a time and a fraction are not one.
func TestABareAccountNumberIsReplaced(t *testing.T) {
	r := newRedactor(LocalIdentity{UserName: "", HomeDir: "", HostName: ""}, nil, knownnames.Known{Names: nil, Words: nil, Keys: nil, Complete: true})
	require.Equal(t, "account <account> denied, <account> <account>, <account>.reg.example", r.String(
		"account 123456789012 denied, 123456789012 210987654321, 123456789012.reg.example"))
	require.Equal(t, "role <account>.", r.String("role 123456789012."))
	for _, kept := range []string{
		"at 1766790000123 ms", "ratio 3.141592653589 of", "0.000123456789 s", "id abc123456789012", "12345678901 and 1234567890123",
	} {
		require.Equal(t, kept, r.String(kept))
	}
}

// acmeOptions reports a problem of the made-up plugin acme.
func acmeOptions(dir string, now time.Time) Options {
	opts := baseOptions(dir, now)
	opts.Report.Plugin = "acme"
	return opts
}

// bundledLog is one file of the logs of a bundle of the state directory dir.
func bundledLog(t *testing.T, dir string, now time.Time, name string) string {
	t.Helper()
	built, err := Build(context.Background(), acmeOptions(dir, now))
	require.NoError(t, err)
	var archive bytes.Buffer
	require.NoError(t, built.WriteZip(&archive))
	return string(zipEntries(t, archive.Bytes())[name])
}

// The names the host keeps of its connections are hidden where no plugin runs to say them: after a crash, and from the
// command line.
func TestTheHostsNamesOfItsConnectionsAreHiddenWithoutAPlugin(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	store := filepath.Join(dir, "plugins", "demo", "store")
	writeFile(t, filepath.Join(store, knownnames.FileName),
		`{"version":1,"names":{"acme-live":0,"api.acme.example":0,"team-ledger":0}}`)
	// The selected plugin has listed its connections too.
	writeFile(t, filepath.Join(dir, "plugins", "acme", "store", knownnames.FileName), `{"version":1,"names":{}}`)
	writeFile(t, filepath.Join(dir, "logs", "omniview.log"),
		`{"level":"warn","ts":`+strconv.FormatInt(now.Add(-time.Minute).Unix(), 10)+
			`,"msg":"old-marker dial api.acme.example for ACME-live in team-ledger failed; acme-liveliness stays"}`+"\n")

	built, err := Build(context.Background(), acmeOptions(dir, now))
	require.NoError(t, err)

	require.False(t, built.NamesMayBeLeft)
	require.False(t, built.Manifest().NamesMayBeLeft)
	log := bundledLog(t, dir, now, "logs/host.jsonl")
	require.Contains(t, log, "old-marker dial <redacted> for <redacted> in <redacted> failed; acme-liveliness stays")

	// Connections were listed by a version that kept no names.
	writeFile(t, filepath.Join(dir, "plugins", "older", "store", "resource-authorities-v1"), `[]`)
	built, err = Build(context.Background(), acmeOptions(dir, now))
	require.NoError(t, err)
	require.True(t, built.NamesMayBeLeft)
	require.True(t, built.Manifest().NamesMayBeLeft)
}

// A connection can be called what every log says: after the plugin that serves it, or "admin".
func TestAnOrdinaryNameLeavesThePluginAndTheOtherWordsAlone(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	writeFile(t, filepath.Join(dir, "plugins", "demo", "store", knownnames.FileName), `{"version":1,"names":{"demo":0,"admin":0,"info":0},"keys":["yard"]}`)
	writeFile(t, filepath.Join(dir, "logs", "omniview.log"),
		`{"level":"info","ts":`+strconv.FormatInt(now.Add(-time.Minute).Unix(), 10)+
			`,"msg":"old-marker demo asked the admin, yard=demo","yard":"admin","account":123456789012,"bytes":137438953472}`+"\n")
	opts := acmeOptions(dir, now)
	opts.LiteralSource = func(context.Context) []string { return []string{"admin", "demo"} }

	built, err := Build(context.Background(), opts)
	require.NoError(t, err)
	var archive bytes.Buffer
	require.NoError(t, built.WriteZip(&archive))
	log := string(zipEntries(t, archive.Bytes())["logs/host.jsonl"])

	require.Contains(t, log, `"msg":"old-marker demo asked the admin, yard=<redacted>"`)
	require.Contains(t, log, `"yard":"<redacted>"`)
	require.Contains(t, log, `"level":"info"`)
	require.Contains(t, log, `"account":"<account>"`)
	require.Contains(t, log, `"bytes":137438953472`)
}

// Events and traces are filtered by an exporter whose scrubber does not know the names.
func TestConnectionNamesDoNotLeaveInEventsOrTraces(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	dir, _ := fixture(t, now)
	writeFile(t, filepath.Join(dir, "plugins", "demo", "store", knownnames.FileName), `{"version":1,"names":{"coyote-kept":0}}`)
	said := "dial coyote-kept as coyote-live failed"
	st, err := store.Open(store.DefaultOptions(filepath.Join(dir, "telemetry", hub.StoreDirName)))
	require.NoError(t, err)
	st.WriteTraces(store.SpansToOTLP([]sdktrace.ReadOnlySpan{tracetest.SpanStub{
		Name: "frontend.resource.call",
		SpanContext: trace.NewSpanContext(trace.SpanContextConfig{
			TraceID: trace.TraceID{7, 7}, SpanID: trace.SpanID{7}, TraceFlags: trace.FlagsSampled,
		}),
		StartTime: now.Add(-time.Minute), EndTime: now.Add(-time.Minute).Add(2 * time.Second),
		Status: sdktrace.Status{Code: codes.Error, Description: said},
		Events: []sdktrace.Event{{Name: "exception", Time: now.Add(-time.Minute), Attributes: []attribute.KeyValue{attribute.String("exception.message", said)}}},
	}.Snapshot()}))
	st.WriteLogs(&collogpb.ExportLogsServiceRequest{ResourceLogs: []*logspb.ResourceLogs{{ScopeLogs: []*logspb.ScopeLogs{{LogRecords: []*logspb.LogRecord{
		{TimeUnixNano: uint64(now.Add(-time.Minute).UnixNano()), SeverityNumber: logspb.SeverityNumber_SEVERITY_NUMBER_ERROR,
			Body: &commonpb.AnyValue{Value: &commonpb.AnyValue_StringValue{StringValue: said}}},
	}}}}}})
	require.NoError(t, st.Close(context.Background()))
	opts := acmeOptions(dir, now)
	opts.ExtraLiterals = nil
	opts.LiteralSource = func(context.Context) []string { return []string{"coyote-live"} }

	built, err := Build(context.Background(), opts)
	require.NoError(t, err)
	var archive bytes.Buffer
	require.NoError(t, built.WriteZip(&archive))
	entries := zipEntries(t, archive.Bytes())

	for _, name := range []string{"events.jsonl", "traces.jsonl"} {
		require.Contains(t, string(entries[name]), "dial <redacted> as <redacted> failed", name)
		require.NotContains(t, string(entries[name]), "coyote", name)
	}
}
