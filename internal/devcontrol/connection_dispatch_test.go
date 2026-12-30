//go:build devcontrol

package devcontrol

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

type connectionFixture struct {
	calls []string
}

func (f *connectionFixture) List(plugin string) []ConnectionInfo {
	f.calls = append(f.calls, "list:"+plugin)
	return []ConnectionInfo{{ID: "unbound"}}
}

func (f *connectionFixture) Start(ctx context.Context, p ConnectionParams) (ConnectionResult, error) {
	f.calls = append(f.calls, "start:"+p.PluginID+":"+p.ConnectionID)
	if deadline, ok := ctx.Deadline(); !ok || time.Until(deadline) > 30*time.Second {
		return ConnectionResult{}, context.DeadlineExceeded
	}
	return ConnectionResult{ID: p.ConnectionID, Status: "CONNECTED"}, nil
}

func (f *connectionFixture) Check(ctx context.Context, p ConnectionParams) (ConnectionResult, error) {
	f.calls = append(f.calls, "check:"+p.PluginID+":"+p.ConnectionID)
	if _, ok := ctx.Deadline(); !ok {
		return ConnectionResult{}, context.DeadlineExceeded
	}
	return ConnectionResult{}, devcontract.Fail(6, "unauthorized", "access denied")
}

func TestConnectionControlGenerationAndExplicitActions(t *testing.T) {
	s, _, _ := fixtureServer(t)
	f := &connectionFixture{}
	s.adapters.Connections = f
	p := ConnectionParams{PluginID: "one", ConnectionID: "unbound"}
	for _, op := range []string{"connection.list", "connection.start", "connection.check"} {
		result := send(t, s, op, p, func(_ *http.Request, r *devcontract.Request) { r.Generation = "stale" })
		if result.Error == nil || result.Error.Code != "stale_target" {
			t.Fatalf("%s accepted stale generation: %+v", op, result)
		}
		var bad any = ConnectionListParams{PluginID: "one"}
		if op == "connection.list" {
			bad = p
		}
		result = send(t, s, op, bad, nil)
		if result.Error == nil || result.Error.Code != "invalid_params" || result.OperationID != "" {
			t.Fatalf("%s accepted invalid target: %+v", op, result)
		}
	}
	list := send(t, s, "connection.list", ConnectionListParams{PluginID: "one"}, nil)
	if string(list.Result) != `[{"id":"unbound","started":false}]` || len(f.calls) != 1 || f.calls[0] != "list:one" {
		t.Fatalf("inventory: %s calls=%v", list.Result, f.calls)
	}
	for _, action := range []string{"start", "check"} {
		accepted := send(t, s, "connection."+action, p, nil)
		if accepted.Status != "accepted" {
			t.Fatalf("%s: %+v", action, accepted)
		}
		result := waitOperation(t, s, accepted)
		if f.calls[len(f.calls)-1] != action+":one:unbound" {
			t.Fatalf("wrong action: %v", f.calls)
		}
		if action == "start" && string(result.Result) != `{"id":"unbound","status":"CONNECTED"}` {
			t.Fatalf("start: %+v", result)
		}
		if action == "check" && (result.Error == nil || result.Error.Code != "unauthorized") {
			t.Fatalf("check: %+v", result)
		}
	}
}
