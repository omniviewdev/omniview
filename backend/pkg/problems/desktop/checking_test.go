package desktop_test

import (
	"encoding/json"
	"os"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/problemsource"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/omniview/backend/pkg/problems/desktop"
)

// checkingAnswer is what the service answers while the checks of a connection have not first answered. The window's tests
// draw it (ProblemsBody.recorded.test.tsx), so that they draw what the host says and not what a test thinks it says.
const checkingAnswer = "testdata/search_checking.json"

// firstListing is the checks of one connection while two types of it are still being listed and a third is refused: what
// [resource.CheckHost] says of a connection that has just connected.
type firstListing struct{}

func (firstListing) Connected(string, string) bool                         { return true }
func (firstListing) Findings(string, string, checks.Query) checks.Snapshot { return checks.Snapshot{} }
func (firstListing) TypeNamed(string, string, string) string               { return "" }
func (firstListing) TypeNames(string, string, string) [3]string            { return [3]string{} }
func (firstListing) Suggestible(string, string, string, string) []string   { return nil }
func (firstListing) Coverage(string, string) resource.CheckConnectionCoverage {
	return resource.CheckConnectionCoverage{Types: []resource.CheckTypeCoverage{
		{Type: "nodes", Reason: resource.CheckCoverageWaiting},
		{Type: "pods", Reason: resource.CheckCoverageWaiting},
		{Type: "secrets", Reason: resource.CheckCoverageDenied},
	}}
}

// recordedAs holds an answer of the service to the one that is recorded in file, which RECORD=1 writes. The times of the
// rows are left out: they are of the run and its time zone.
func recordedAs(t *testing.T, file string, service *desktop.Service) {
	t.Helper()
	answer, err := service.Search(t.Context(), `{"query":"-is:snoozed -is:suppressed -is:note","limit":500,"fold":true}`)
	require.NoError(t, err)
	for i := range answer.Rows {
		answer.Rows[i].FirstSeen, answer.Rows[i].LastSeen = time.Time{}, time.Time{}
	}
	said, err := json.MarshalIndent(answer, "", "  ")
	require.NoError(t, err)
	if os.Getenv("RECORD") != "" {
		require.NoError(t, os.WriteFile(file, append(said, '\n'), 0o644))
	}
	recorded, err := os.ReadFile(file)
	require.NoError(t, err)
	require.JSONEq(t, string(recorded), string(said))
}

func TestTheAnswerWhileTheChecksHaveNotFirstAnswered(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		list := problems.New(nil)
		t.Cleanup(list.Close)
		source := problemsource.New(problemsource.Config{
			Host: firstListing{}, Registry: list, Checks: func() []checks.LoadedCheck { return nil },
			Damaged: func(string, string) bool { return false }, Background: func() bool { return true },
		})
		t.Cleanup(source.Close)
		checking := &reading{}
		service, err := desktop.New(desktop.Config{
			Registry: list, Windows: &windows{scope: invocation.NewScope(invocation.KindWindow)}, Host: &host{connected: true, serving: true},
			Checks: checking.now, FollowChecks: checking.follow, Behind: source.Behind, Emit: func(string, string) {},
		})
		require.NoError(t, err)
		t.Cleanup(func() { require.NoError(t, service.ServiceShutdown()) })
		// Before any connection: what a window is answered while a connection is still being made.
		recordedAs(t, "testdata/search_nothing.json", service)

		checking.say(true, desktop.Read{Plugin: "alpha", Connection: "c-eu"})
		source.Changed("alpha", "c-eu")
		time.Sleep(time.Second)
		synctest.Wait()
		recordedAs(t, checkingAnswer, service)
	})
}
