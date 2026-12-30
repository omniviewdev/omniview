//go:build devcontrol

package host

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devcontrol"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

type connectionRuntime struct {
	lists, starts, checks int
	answer                types.ConnectionStatus
	err                   error
}

func (r *connectionRuntime) BorrowableConnections(plugin string) []resource.BorrowableConnection {
	r.lists++
	if plugin != "one" {
		return nil
	}
	return []resource.BorrowableConnection{{ID: "scope/id", Name: hostCanary}, {ID: "running", Started: true}}
}

func (r *connectionRuntime) GetConnection(_ context.Context, plugin, id string) (types.Connection, error) {
	if plugin != "one" || id != "scope/id" {
		return types.Connection{}, apperror.ConnectionNotFound(plugin, id)
	}
	return types.Connection{ID: id, Data: map[string]any{"endpoint": hostCanary}}, nil
}

func (r *connectionRuntime) StartConnection(context.Context, string, string) (types.ConnectionStatus, error) {
	r.starts++
	return r.answer, r.err
}

func (r *connectionRuntime) CheckConnection(context.Context, string, string) (types.ConnectionStatus, error) {
	r.checks++
	return r.answer, r.err
}

func TestConnectionInventoryAndProviderProjection(t *testing.T) {
	r := &connectionRuntime{answer: types.ConnectionStatus{Status: types.ConnectionStatusConnected, Error: hostCanary, Details: hostCanary, Connection: &types.Connection{ID: hostCanary}}}
	a := connectionAdapter{r}
	inventory, err := json.Marshal(a.List("one"))
	if err != nil || string(inventory) != `[{"id":"scope/id","started":false},{"id":"running","started":true}]` || r.lists != 1 || r.starts+r.checks != 0 {
		t.Fatalf("unexpected inventory or provider call: %s %v", inventory, err)
	}
	p := devcontrol.ConnectionParams{PluginID: "one", ConnectionID: "missing"}
	if _, err := a.Start(t.Context(), p); devcontract.ExitCode(err) != 3 || r.starts != 0 {
		t.Fatalf("unknown ID reached provider: %v", err)
	}
	p.ConnectionID = "scope/id"
	r.err = &apperror.AppError{Type: apperror.TypeCancelled}
	if _, err := a.Check(t.Context(), p); !errors.Is(err, context.Canceled) {
		t.Fatalf("provider cancellation lost: %v", err)
	}
	r.err = nil
	result, err := a.Start(t.Context(), p)
	if err != nil || result.ID != p.ConnectionID || result.Status != "CONNECTED" || r.starts != 1 {
		t.Fatalf("start: %+v %v", result, err)
	}
	for _, tc := range []struct {
		status types.ConnectionStatusCode
		err    error
		exit   int
	}{
		{types.ConnectionStatusUnauthorized, nil, 6},
		{types.ConnectionStatusTimeout, nil, 7},
		{types.ConnectionStatusCode(hostCanary), nil, 5},
		{"", apperror.Forbidden(hostCanary, hostCanary), 6},
		{"", context.DeadlineExceeded, 7},
		{"", errors.New(hostCanary), 5},
	} {
		r.answer.Status, r.err = tc.status, tc.err
		result, err = a.Check(t.Context(), p)
		if devcontract.ExitCode(err) != tc.exit || strings.Contains(err.Error(), hostCanary) || result != (devcontrol.ConnectionResult{}) || r.starts != 1 {
			t.Fatalf("unsafe or incorrect check result: %+v %v", result, err)
		}
	}
}
