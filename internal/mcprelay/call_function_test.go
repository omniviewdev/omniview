package mcprelay

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
)

// What a call of a listed tool answers at each step, and what the audit says of it, in order: the sentences, the events and
// their order are what an agent and a person read, whatever function the call goes through.
func TestEveryStepOfACallAnswersAndIsAuditedAsBefore(t *testing.T) {
	h := newHarness(t)
	h.relay.mu.Lock()
	h.relay.cfg.Global.Preset = actions.PresetAll
	h.relay.mu.Unlock()
	require.NoError(t, h.service.SetConnectionAccess(h.settingsCtx, "kubernetes", "", "test", actions.AccessBlocked))
	rediscover(h.relay)
	session := h.connect(t, nil)

	var mu sync.Mutex
	var events []string
	h.relay.authority.SetAudit(func(event AuditEvent) {
		mu.Lock()
		defer mu.Unlock()
		events = append(events, fmt.Sprintf("%s %s %s %q", event.Outcome, event.Tool, event.Operation, event.ConnectionID))
	})

	call := func(name string, args any, asked bool) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		defer cancel()
		params := &mcp.CallToolParams{Name: name, Arguments: args}
		var result *mcp.CallToolResult
		var err error
		if asked {
			result, err = h.presenter.call(ctx, t, session, params, true)
		} else {
			result, err = session.CallTool(ctx, params)
		}
		var answer string
		if err != nil {
			answer = "error " + err.Error()
		} else {
			text, isError := toolText(t, result, err)
			answer = fmt.Sprintf("%t %s", isError, strings.SplitN(text, "\n", 2)[0])
		}
		mu.Lock()
		defer mu.Unlock()
		answer += " | " + strings.Join(events, "; ")
		events = nil
		return answer
	}

	const tool = "kubernetes_list_namespaces"
	refused := " | refused " + tool + ` tools.call ""`
	for _, step := range []struct {
		name  string
		args  any
		asked bool
		want  string
	}{
		{tool, json.RawMessage(`{"connection_id":"prod","connection_id":"prod"}`), false, `error calling "tools/call": duplicate JSON member` + refused},
		{tool, nil, false, "true connection_id is required; call kubernetes_list_connections" + refused},
		{tool, map[string]any{"connection_id": "ghost"}, false, `true unknown connection "ghost" for plugin kubernetes` + refused},
		{tool, map[string]any{"connection_id": "test"}, false, "true tool " + tool + ` is not permitted on connection "test" by the Omniview AI Tools policy` + refused},
		{tool, map[string]any{"connection_id": "prod"}, true,
			`false <omniview-data source="kubernetes" kind="tool"> | admitted ` + tool + ` resource.Action "prod"; consent-requested ` + tool + ` resource.Action "prod"; ` +
				`consent-approved ` + tool + ` resource.Action "prod"; dispatched ` + tool + ` resource.Action "prod"; succeeded ` + tool + ` resource.Action "prod"`},
		{"kubernetes_list_connections", nil, false, `false <omniview-data source="kubernetes" kind="connections"> | admitted kubernetes_list_connections resource.ListConnections ""; ` +
			`dispatched kubernetes_list_connections resource.ListConnections ""; succeeded kubernetes_list_connections resource.ListConnections ""`},
	} {
		require.Equal(t, step.want, call(step.name, step.args, step.asked), "%s %v", step.name, step.args)
	}
}
