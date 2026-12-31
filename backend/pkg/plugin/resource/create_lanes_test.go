package resource

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// browserPage is a window as the server build has it: a page with a client of its own.
type browserPage struct{ estatePerfWindow }

func (*browserPage) ClientID() string { return "page" }

// A page in a browser has no window of the host's to be asked in, also where the host itself could ask.
func TestAPageThatIsNoWindowOfTheHostCreatesNothing(t *testing.T) {
	r := newCreateRig(t)
	call := r.call(pressOne, "db-1")
	own, native := r.window, r.service
	page := &browserPage{estatePerfWindow{id: 1}}
	socket := func(string) application.Window { return page }
	windows := invocation.NewAuthenticatedWindows(invocation.NewWindowRealm(nil, invocation.WithPageSweep(socket, time.Hour)))
	r.service = actions.NewService(r.ctrl, windows, nil, actions.NewHostCatalog())
	r.window = invocation.WithPage(context.WithValue(t.Context(), application.WindowKey, page), "page")
	answer := r.create(call)
	require.Equal(t, "refused", answer.Status)
	require.Equal(t, "This build of Omniview cannot ask you about a create, so it creates nothing.", answer.Message)
	require.Empty(t, r.questions())
	require.Empty(t, r.saved())
	require.Zero(t, r.plug.sends())
	r.window, r.service = own, native
	require.Equal(t, "Created", r.made(call).Words)
}

// What a page sends wrong is an error, and asks nobody.
func TestTheLanesOfRunsRefuseWhatTheyCannotRead(t *testing.T) {
	r := newCreateRig(t, byWrites)
	route := map[string]any{"connection": createConn}
	for name, one := range map[string]struct {
		lane string
		in   any
	}{
		"a short press":        {"create", r.call("short", "db-1")},
		"no press":             {"create", r.call(pressOne, "db-1", func(call createCall) { delete(call, "press") })},
		"a member of nobody":   {"create", r.call(pressOne, "db-1", func(call createCall) { call["approved"] = true })},
		"runs of nothing":      {"runs", map[string]any{}},
		"runs with no type":    {"runs", map[string]any{"route": route}},
		"a run and a type":     {"runs", map[string]any{"run": "one", "route": route, "type": createType}},
		"a run of nobody":      {"run-do", map[string]any{"run": "one", "do": "check"}},
		"nothing to withdraw":  {"create-withdraw", map[string]any{}},
		"no word for a button": {"run-do", map[string]any{"run": "one"}},
	} {
		_, err := r.lane(one.lane, one.in)
		require.Error(t, err, name)
	}
	r.observes(reports(goesOn(resourcev2.RunStatus{})))
	run := r.made(r.call(pressOne, "db-1"))
	_, err := r.lane("run-do", map[string]any{"run": run.ID, "do": "delete"})
	require.Error(t, err)
	require.True(t, r.file(run.ID).Open)
	require.Len(t, r.questions(), 1)
	require.Equal(t, 1, r.plug.sends())
}
