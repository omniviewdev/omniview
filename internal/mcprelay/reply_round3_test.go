package mcprelay

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
)

// TestResponsesThatAreNotEventsAreBoundedToo: the SDK answers some requests with a plain JSON-RPC body or with plain text, and echoes the request into
// it. Each is held to the caps of an error.
func TestResponsesThatAreNotEventsAreBoundedToo(t *testing.T) {
	huge := strings.Repeat("n", 300<<10)
	t.Run("a JSON body with an error", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		boundErrors(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("Content-Length", "999999")
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":3,"error":{"code":-32601,"message":"method \"` + huge + `\" not found"}}`))
		})).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/", nil))
		require.Equal(t, http.StatusNotFound, recorder.Code)
		require.Less(t, recorder.Body.Len(), 1<<10)
		require.Contains(t, recorder.Body.String(), `"code":-32601`)
		require.Contains(t, recorder.Body.String(), errorCut)
		require.Empty(t, recorder.Header().Get("Content-Length"), "the length of the original body is not the length of this one")
	})
	t.Run("a JSON body that is no error", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		body := `{"jsonrpc":"2.0","id":3,"result":{"x":"` + strings.Repeat("r", 5000) + `"}}`
		boundErrors(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(body))
		})).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/", nil))
		require.Equal(t, body, recorder.Body.String())
	})
	t.Run("a plain text error", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		boundErrors(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, "method "+huge+" is not handled", http.StatusBadRequest)
		})).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/", nil))
		require.Equal(t, http.StatusBadRequest, recorder.Code)
		require.LessOrEqual(t, recorder.Body.Len(), wireMessageBytes+len("\n"))
		require.Contains(t, recorder.Body.String(), errorCut)
	})
	t.Run("a plain text error that quotes a name", func(t *testing.T) {
		recorder := httptest.NewRecorder()
		boundErrors(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			http.Error(w, `method not handled: "`+huge+`" unsupported`, http.StatusBadRequest)
		})).ServeHTTP(recorder, httptest.NewRequest(http.MethodPost, "/", nil))
		body := recorder.Body.String()
		_, rest, found := strings.Cut(body, `"`)
		require.True(t, found)
		name, _, _ := strings.Cut(rest, `"`)
		require.LessOrEqual(t, len(name), echoBytes, "the name that the SDK echoed")
		require.Contains(t, body, ` unsupported`, "the sentence around it is whole")
	})
	t.Run("through the relay", func(t *testing.T) {
		h := newHarness(t)
		_, session := postRPC(t, h, "", "", `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`)
		postRPC(t, h, session, "2025-06-18", `{"jsonrpc":"2.0","method":"notifications/initialized"}`)
		unknown, _ := postRPC(t, h, session, "2025-06-18", `{"jsonrpc":"2.0","id":3,"method":"`+huge+`"}`)
		require.Less(t, len(unknown), 2<<10, "an unknown method with a long name")
		garbage, _ := postRPC(t, h, session, "2025-06-18", `not json `+huge)
		require.Less(t, len(garbage), 2<<10, "a body that is not JSON")
	})
}

// TestTheWriterPassesWholeEventsOnAndReportsWhatItWrote: a whole event that holds no error is written as it came, at once, and a write that fails
// reports the bytes of the request that were written.
func TestTheWriterPassesWholeEventsOnAndReportsWhatItWrote(t *testing.T) {
	first := "event: message\ndata: {\"id\":1,\"result\":{}}\n\n"
	second := "event: message\ndata: {\"id\":2,\"result\":{}}\n\n"
	counting := &countingWriter{ResponseRecorder: httptest.NewRecorder(), failAt: 0}
	writer := &boundedWriter{ResponseWriter: counting}
	writer.Header().Set("Content-Type", "text/event-stream")
	n, err := writer.Write([]byte(first + second[:10]))
	require.NoError(t, err)
	require.Equal(t, len(first)+10, n)
	require.Equal(t, []string{first}, counting.writes, "the whole event went on at once, the start of the next was kept")
	_, err = writer.Write([]byte(second[10:]))
	require.NoError(t, err)
	require.Equal(t, []string{first, second}, counting.writes)

	failing := &countingWriter{ResponseRecorder: httptest.NewRecorder(), failAt: 2}
	writer = &boundedWriter{ResponseWriter: failing}
	writer.Header().Set("Content-Type", "text/event-stream")
	n, err = writer.Write([]byte(first + second))
	require.Error(t, err)
	require.Equal(t, len(first), n, "the bytes that were written")
}

// TestAWriteThatFailsHalfWayReportsTheBytesItWrote: the bytes of the request that the response took before it failed are the bytes that are reported.
func TestAWriteThatFailsHalfWayReportsTheBytesItWrote(t *testing.T) {
	first := "event: message\ndata: {\"id\":1,\"result\":{}}\n\n"
	second := "event: message\ndata: {\"id\":2,\"result\":{}}\n\n"
	short := &shortWriter{ResponseRecorder: httptest.NewRecorder(), takes: 5}
	writer := &boundedWriter{ResponseWriter: short}
	writer.Header().Set("Content-Type", "text/event-stream")
	n, err := writer.Write([]byte(first + second))
	require.Error(t, err)
	require.Equal(t, len(first)+5, n)
}

// shortWriter writes the first event whole and takes some bytes of the second before it fails.
type shortWriter struct {
	*httptest.ResponseRecorder
	takes int
	calls int
}

func (s *shortWriter) Write(p []byte) (int, error) {
	s.calls++
	if s.calls == 1 {
		return len(p), nil
	}
	return s.takes, errors.New("closed")
}

// countingWriter keeps what each write of it was, and fails the write that it is told to.
type countingWriter struct {
	*httptest.ResponseRecorder
	writes []string
	failAt int
}

func (c *countingWriter) Write(p []byte) (int, error) {
	if c.failAt > 0 && len(c.writes)+1 == c.failAt {
		return 0, errors.New("closed")
	}
	c.writes = append(c.writes, string(p))
	return len(p), nil
}

// TestCredentialKeysApplyToEveryStringBeneathThemAtAnyDepth: the key that names a credential applies until its value ends, whatever the nesting and
// whatever the keys that came before; and a tag is kept only where it is the tag of a value.
func TestCredentialKeysApplyToEveryStringBeneathThemAtAnyDepth(t *testing.T) {
	for name, c := range map[string]struct{ in, want string }{
		"a string that follows a tagged value in a list": {`{"secret":[{"kind":"string"},"hunter2"]}`, `{"secret":[{"kind":"string"},"[REDACTED]"]}`},
		"a tag that is a credential":                     {`{"token":{"kind":"s3cr3t-value"}}`, `{"token":{"kind":"[REDACTED]"}}`},
		"a kind that is not the tag of the value":        {`{"password":{"a":{"kind":"string"},"b":"hunter2"}}`, `{"password":{"a":{"kind":"string"},"b":"[REDACTED]"}}`},
		"the value of a tagged value":                    {`{"password":{"kind":"string","value":"string"}}`, `{"password":{"kind":"string","value":"[REDACTED]"}}`},
		"deep nesting":                                   {`{"a":{"secret":{"b":[[{"c":"x"}],{"kind":"map","value":{"d":"y"}}]}}}`, `{"a":{"secret":{"b":[[{"c":"[REDACTED]"}],{"kind":"map","value":{"d":"[REDACTED]"}}]}}}`},
		"what follows the value is not under the key":    {`{"secret":["a"],"after":"b"}`, `{"secret":["[REDACTED]"],"after":"b"}`},
		"a kind outside any credential":                  {`{"kind":"whatever","x":"y"}`, `{"kind":"whatever","x":"y"}`},
	} {
		t.Run(name, func(t *testing.T) {
			require.Equal(t, c.want, string(agentout.RedactJSON([]byte(c.in))))
		})
	}
}

// TestTypesAreAnsweredWhenNoToolFits: a call without a resource type whose first tool is larger than what the list of types leaves is answered with
// the types and no tool, and not with the refusal.
func TestTypesAreAnsweredWhenNoToolFits(t *testing.T) {
	descriptors := someDescriptors(50, "d")
	descriptors[0].Description = strings.Repeat("d", 6<<10)
	result, err := catalogResult(sizedContext(agentout.MinPersonBytes), fixtureName, "conn-1", askCatalog("", ""), descriptors)
	require.NoError(t, err)
	require.False(t, isRefusal(t, result), "the types are the answer")
	answer := catalogAnswerOf(t, result)
	require.Len(t, answer.Types, 10)
	require.Empty(t, answer.Tools)
	require.Equal(t, len(descriptors), answer.Cut.Omitted)
	require.LessOrEqual(t, wireSize(t, result), agentout.MinPersonBytes)
}

// TestTheSDKsNamesInAMessageAreCutToWhatACallerMayHaveWritten: the SDK writes the name of an unknown prompt, tool or resource into the message with
// %q; a quoted string of the message is at most 256 bytes.
func TestTheSDKsNamesInAMessageAreCutToWhatACallerMayHaveWritten(t *testing.T) {
	name := strings.Repeat("n", 490)
	bounded := boundedMessage(`unknown prompt "` + name + `"`)
	require.LessOrEqual(t, len(bounded), len(`unknown prompt ""`)+echoBytes)
	require.True(t, strings.HasPrefix(bounded, `unknown prompt "nnn`))
	require.Contains(t, bounded, errorCut)
	require.Equal(t, `unknown prompt "x"`, boundedMessage(`unknown prompt "x"`))
	require.Equal(t, `a "quote \" inside" is whole`, boundedMessage(`a "quote \" inside" is whole`))
}

// TestACompletionThatFitsWholeIsWhole: the SDK gives no member to the result of a completion, so one that is exactly the size is whole, with nothing
// said of more.
func TestACompletionThatFitsWholeIsWhole(t *testing.T) {
	f := newProvidersFixture(t)
	session := f.connect(t, nil)
	require.NoError(t, f.service.SetResponseBytes(f.settingsCtx, agentout.MinPersonBytes))
	build := func(last int) []string {
		values := make([]string, 0, 32)
		for i := range 31 {
			values = append(values, strings.Repeat("a", maxCompletionValueBytes-4)+string(rune('0'+i/10))+string(rune('0'+i%10))+"x")
		}
		return append(values, strings.Repeat("w", last))
	}
	exact := 0
	for last := 1; last <= maxCompletionValueBytes; last++ {
		if jsonBytes(completionResult(completion{values: build(last), total: 32, cut: false})) == agentout.MinPersonBytes {
			exact = last
		}
	}
	require.Positive(t, exact, "a last value makes the whole result exactly the size")
	values := build(exact)
	f.prompts.complete = func(context.Context, BoundRead, CompletionRef, string, string) ([]string, error) { return values, nil }
	got, err := session.Complete(t.Context(), completePrompt(fixturePrompt, "connection", ""))
	require.NoError(t, err)
	require.Len(t, got.Completion.Values, 32)
	require.False(t, got.Completion.HasMore)
}
