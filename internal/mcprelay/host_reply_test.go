package mcprelay

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/omniview/backend/pkg/agentout/agentouttest"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	sdktools "github.com/omniviewdev/plugin-sdk/pkg/v1/tools"
)

const (
	fillID   = "omniview/fixture.fill.v1"
	fillName = "omniview_fixture_fill"
)

// fillFamily is a host family with one read whose answer a test sets, and that says what room the relay gave it.
type fillFamily struct {
	mu     sync.Mutex
	answer func() (*sdktools.Result, error)
	room   int
	size   int
}

func (f *fillFamily) ID() string              { return ident.HostPlugin }
func (f *fillFamily) Name() string            { return "Omniview" }
func (f *fillFamily) Subscribe(func()) func() { return func() {} }
func (f *fillFamily) set(answer func() (*sdktools.Result, error)) {
	f.mu.Lock()
	f.answer = answer
	f.mu.Unlock()
}

// heard is the room and the size that the family read from the context of its last call.
func (f *fillFamily) heard() (int, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.room, f.size
}

func (f *fillFamily) Tools() []actions.MCPHostTool {
	return []actions.MCPHostTool{{
		Descriptor: sdkaction.Descriptor{ID: fillID, Scope: sdkaction.ScopePlugin, Effect: sdkaction.EffectRead, ParamsSchema: closedFixtureSchema(nil)},
		Handler: func(ctx context.Context, _ json.RawMessage) (actions.MCPHostResult, error) {
			f.mu.Lock()
			answer := f.answer
			f.room, f.size = agentout.BodyBytesFrom(ctx), agentout.ResponseBytesFrom(ctx)
			f.mu.Unlock()
			result, err := answer()
			return actions.MCPHostResult{Result: result, Outcome: sdkaction.OutcomeSucceeded}, err
		},
	}}
}

func jsonAnswer(t testing.TB, v any) func() (*sdktools.Result, error) {
	t.Helper()
	return func() (*sdktools.Result, error) { return sdktools.JSONResult(v) }
}

// callFill calls the family's read and returns the result.
func callFill(t *testing.T, session *mcp.ClientSession) *mcp.CallToolResult {
	t.Helper()
	result, err := session.CallTool(t.Context(), &mcp.CallToolParams{Name: fillName, Arguments: map[string]any{}})
	require.NoError(t, err)
	return result
}

// A host family's reply is framed by the relay, once: its text is exactly one envelope of the family's data, its structured content is that same data, and its
// provenance names the host and the tool's area and verb, and no connection.
func TestAHostFamilysReplyIsOneEnvelopeOfItsData(t *testing.T) {
	family := &fillFamily{}
	h := hostHarness(t, family, nil)
	session := h.connect(t, nil)
	for _, c := range agentouttest.Corpus() {
		family.set(jsonAnswer(t, map[string]any{"said": c.Text, "n": 3}))
		result := callFill(t, session)
		require.False(t, result.IsError, c.Name)
		require.Len(t, result.Content, 1, c.Name)
		text := blockText(t, result.Content[0])
		data := dataIn(t, text)
		if result.StructuredContent == nil {
			require.Contains(t, data, `"truncated":true`, "%s: a body that is refused is the notice", c.Name)
			continue
		}
		require.Equal(t, 1, strings.Count(strings.ToLower(text), "<omniview-data"), "%s: one envelope, never two for one block", c.Name)
		require.Equal(t, 1, strings.Count(text, "</omniview-data>"), c.Name)

		var inText, inStructured map[string]any
		require.NoError(t, json.Unmarshal([]byte(data), &inText), c.Name)
		raw, err := json.Marshal(result.StructuredContent)
		require.NoError(t, err)
		require.NoError(t, json.Unmarshal(raw, &inStructured), c.Name)
		require.InDelta(t, 3, inStructured["n"], 0, "%s: numbers are kept: %v", c.Name, result.StructuredContent)
		require.Equal(t, inText["n"], inStructured["n"], c.Name)
		require.Equal(t, map[string]any{"plugin": ident.HostPlugin, "kind": "fixture.fill"}, result.Meta[provenanceKey], "ids only: no name, no connection")
	}
}

// What a family says is redacted by the relay when the family did not: a credential in a string, and a string under a key that names one.
func TestAHostFamilysCredentialsAreRemovedFromBothCopies(t *testing.T) {
	family := &fillFamily{}
	h := hostHarness(t, family, nil)
	session := h.connect(t, nil)
	const key = "AKIAIOSFODNN7EXAMPLE"
	require.NotEqual(t, key, agentout.Redact(key), "the fixture must be a credential the host removes")
	family.set(jsonAnswer(t, map[string]any{"line": "built with " + key, "password": "hunter2", "count": 2}))
	result := callFill(t, session)
	text := blockText(t, result.Content[0])
	raw, err := json.Marshal(result.StructuredContent)
	require.NoError(t, err)
	for _, written := range []string{text, string(raw)} {
		require.NotContains(t, written, key)
		require.NotContains(t, written, "hunter2")
		require.Contains(t, written, "[REDACTED]")
	}
	require.Contains(t, string(raw), `"count":2`, "a number under any key is kept")
}

// What Quote removes after the redaction cannot join the pieces of a credential: a key that a bidirectional control splits is redacted in the text and in the structured content,
// of a plugin's reply and of a host family's.
func TestACredentialThatAControlSplitsDoesNotSurviveTheQuote(t *testing.T) {
	const split = "AKIAIOS\u202eFODNN7EXAMPLE"
	body, err := json.Marshal(map[string]string{"line": "built with " + split})
	require.NoError(t, err)
	answer := &sdktools.Result{Content: []sdktools.Content{{Text: string(body)}}, StructuredContent: body}
	for name, reply := range map[string]*mcp.CallToolResult{
		"plugin": mustReply(pluginToolResult(sizedContext(agentout.DefaultResponseBytes), ToolInfo{PluginID: "alpha"}, "", answer)),
		"host":   mustReply(hostToolResult(sizedContext(agentout.DefaultResponseBytes), ToolInfo{PluginID: ident.HostPlugin, Name: fillID, Host: true}, answer)),
	} {
		require.NotNil(t, reply.StructuredContent, name)
		raw, marshalErr := json.Marshal(reply.StructuredContent)
		require.NoError(t, marshalErr)
		for _, written := range []string{blockText(t, reply.Content[0]), string(raw)} {
			require.NotContains(t, written, "FODNN7EXAMPLE", name)
			require.NotContains(t, written, "AKIAIOS", name)
		}
	}
	plain := &sdktools.Result{Content: []sdktools.Content{{Text: "built with " + split}}}
	require.NotContains(t, blockText(t, mustReply(pluginToolResult(sizedContext(agentout.DefaultResponseBytes), ToolInfo{PluginID: "alpha"}, "", plain)).Content[0]), "FODNN7EXAMPLE")
	require.NotContains(t, blockText(t, mustReply(hostToolResult(sizedContext(agentout.DefaultResponseBytes), ToolInfo{PluginID: ident.HostPlugin, Name: fillID, Host: true}, plain)).Content[0]), "FODNN7EXAMPLE")
}

// A line of a build log that is JSON is read as JSON: a key that names a credential hides its value whatever the key is, and a value of several words is one value.
func TestAJSONLogLineHasItsCredentialsRemoved(t *testing.T) {
	lines := []string{`{"privateKey":"opaque","step":"build"}`, `{"password":"two words","step":"build"}`}
	for _, line := range lines {
		body, err := json.Marshal(map[string]any{"entries": []map[string]string{{"message": line}}})
		require.NoError(t, err)
		answer := &sdktools.Result{Content: []sdktools.Content{{Text: string(body)}}, StructuredContent: body}
		for name, reply := range map[string]*mcp.CallToolResult{
			"plugin": mustReply(pluginToolResult(sizedContext(agentout.DefaultResponseBytes), ToolInfo{PluginID: "alpha"}, "", answer)),
			"host":   mustReply(hostToolResult(sizedContext(agentout.DefaultResponseBytes), ToolInfo{PluginID: ident.HostPlugin, Name: fillID, Host: true}, answer)),
		} {
			raw, marshalErr := json.Marshal(reply.StructuredContent)
			require.NoError(t, marshalErr)
			for _, written := range []string{blockText(t, reply.Content[0]), string(raw)} {
				for _, secret := range []string{"opaque", "words", "two"} {
					require.NotContains(t, written, secret, "%s: %s", name, line)
				}
				require.Contains(t, written, "build", name)
			}
		}
	}
}

// A host family that reads the size of the call learns the room the relay left it: the size less the frame. A body that fills that room exactly is shown, whole,
// and the result is the size; a body of one more entry is refused with the notice, with no structured content. At each size, whatever the family wrote.
func TestAHostFamilysBodyThatFillsTheRoomFitsAndOneMoreIsRefused(t *testing.T) {
	family := &fillFamily{}
	h := hostHarness(t, family, nil)
	session := h.connect(t, nil)
	body := func(n int) []byte {
		encoded, err := json.Marshal(map[string]string{"f": strings.Repeat("x", n)})
		require.NoError(t, err)
		return encoded
	}
	for _, size := range replySizes() {
		require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, size))
		family.set(jsonAnswer(t, map[string]string{"f": ""}))
		callFill(t, session)
		room, heard := family.heard()
		require.Equal(t, size, heard, "the family reads the person's size")
		require.Less(t, room, size, "the frame is taken out of it")
		require.Positive(t, room)

		fits := (room - agentout.BodyCost(body(0))) / 2 // an x costs a byte in each copy
		require.LessOrEqual(t, agentout.BodyCost(body(fits)), room)
		require.Greater(t, agentout.BodyCost(body(fits+1)), room)

		family.set(func() (*sdktools.Result, error) {
			return &sdktools.Result{Content: []sdktools.Content{{Text: string(body(fits))}}, StructuredContent: body(fits)}, nil
		})
		result := callFill(t, session)
		require.False(t, result.IsError)
		require.NotNil(t, result.StructuredContent, "at %d", size)
		got := wireSize(t, result) + resultTypeReserve
		require.LessOrEqual(t, got, size, "at %d", size)
		require.Less(t, size-got, 2, "the family and the relay measure the same: what is left is less than one more byte of each copy, at %d", size)

		family.set(func() (*sdktools.Result, error) {
			return &sdktools.Result{Content: []sdktools.Content{{Text: string(body(fits + 1))}}, StructuredContent: body(fits + 1)}, nil
		})
		result = callFill(t, session)
		require.Nil(t, result.StructuredContent, "at %d", size)
		require.LessOrEqual(t, wireSize(t, result)+resultTypeReserve, size)
		refusal := blockText(t, result.Content[0])
		require.NotContains(t, refusal, "xxxxx", "nothing of it is shown")
		require.Contains(t, dataIn(t, refusal), `"budget":{"responseBytes":`+strconv.Itoa(size)+`}`)
		require.Contains(t, refusal, askHostTooLarge)
	}
}

// A body costs the relay what agentout says it costs, whatever the body holds: the frame and the cost are the result.
func TestTheFrameAndTheCostOfABodyAreTheSizeOfTheResult(t *testing.T) {
	tool := ToolInfo{PluginID: ident.HostPlugin, Name: fillID, Host: true}
	for _, size := range replySizes() {
		ctx := sizedContext(size)
		frame := hostFrameBytes(ctx, tool)
		require.Positive(t, frame)
		for _, c := range agentouttest.Corpus() {
			body, err := json.Marshal(map[string]any{"said": c.Text, "list": []int{1, 2}})
			require.NoError(t, err)
			reply, err := hostToolResult(ctx, tool, &sdktools.Result{Content: []sdktools.Content{{Text: string(body)}}, StructuredContent: body})
			require.NoError(t, err)
			if reply.IsError || reply.StructuredContent == nil {
				continue // refused: the corpus is not larger than the least size
			}
			shown, isRaw := reply.StructuredContent.(json.RawMessage) // the bytes as the relay wrote them, which the text copy is made of
			require.True(t, isRaw)
			measured, err := encodedSize(reply)
			require.NoError(t, err)
			require.Equal(t, frame+agentout.BodyCost(shown), measured, "%s at %d", c.Name, size)
		}
	}
}

// A host family's error is its own sentence: not quoted, not given a provenance, and cut to the size when a family wrote more.
func TestAHostFamilysErrorIsItsSentenceAndAtMostTheSize(t *testing.T) {
	family := &fillFamily{}
	h := hostHarness(t, family, nil)
	session := h.connect(t, nil)
	for _, size := range replySizes() {
		require.NoError(t, h.service.SetResponseBytes(h.settingsCtx, size))
		family.set(func() (*sdktools.Result, error) { return sdktools.ErrorResult("FORBIDDEN: nothing to read."), nil })
		result := callFill(t, session)
		require.True(t, result.IsError)
		require.Equal(t, "FORBIDDEN: nothing to read.", blockText(t, result.Content[0]))
		require.Nil(t, result.Meta)

		family.set(func() (*sdktools.Result, error) { return sdktools.ErrorResult("%s", strings.Repeat("&", 3*size)), nil })
		result = callFill(t, session)
		require.True(t, result.IsError)
		require.LessOrEqual(t, wireSize(t, result)+resultTypeReserve, size)
	}
}
