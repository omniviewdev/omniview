package resource_test

import (
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	checksdesktop "github.com/omniviewdev/omniview/backend/pkg/checks/desktop"
	"github.com/omniviewdev/omniview/backend/pkg/checks/fix"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// repairWindow is a window over the fix service, the checks, the hub and its consent as main composes them.
type repairWindow struct {
	*resource.RepairRig
	service *checksdesktop.Service
	// of names the finding.
	of string
}

func newRepairWindow(t *testing.T, changes ...sdkaction.Change) repairWindow {
	t.Helper()
	rig := resource.NewRepairRig(t, changes...)
	fixes := windowFixes(t, rig.Host)
	service, err := checksdesktop.New(checksdesktop.Config{
		Engine: rig.Host.Engine(), Host: rig.Host, Settings: noSettings{}, Packs: noPacks{}, Windows: rig.Windows,
		Events: checksdesktop.NewEvents(func(string, string) {}), Fixes: fixes,
	})
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, service.ServiceShutdown()) })
	return repairWindow{RepairRig: rig, service: service, of: rig.Find(t)}
}

func (r repairWindow) offer(t *testing.T) string {
	t.Helper()
	offers, err := r.service.Offers(r.Window, "{"+r.of+"}")
	require.NoError(t, err)
	require.Len(t, offers.Fixes, 1)
	require.Empty(t, offers.Fixes[0].Reason, "%s", offers.Unproven)
	return offers.Fixes[0].Offer
}

func (r repairWindow) apply(offer string) (*checksdesktop.ApplyAnswer, error) {
	answer, err := r.service.ApplyFix(r.Window, "{"+r.of+`,"fix":"repair","offer":"`+offer+`"}`)
	synctest.Wait()
	return answer, err
}

func ordinaryChange() sdkaction.Change {
	return sdkaction.Change{Path: "/spec/mode", Op: sdkaction.ChangeReplace, Before: `"broken"`, After: `"fine"`}
}

// A window offers, previews and applies a fix, and the fix is verified when the check clears.
func TestAWindowAppliesAFixThroughTheRealHub(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRepairWindow(t, ordinaryChange())

		offer := r.offer(t)
		previewed, err := r.service.PreviewFix(r.Window, "{"+r.of+`,"fix":"repair"}`)
		require.NoError(t, err)
		require.Len(t, previewed.Changes, 1)
		assert.Equal(t, `"fine"`, previewed.Changes[0].After, "an ordinary value is told")
		require.Zero(t, r.Writes())

		applied, err := r.apply(offer)
		require.NoError(t, err)
		require.NotEmpty(t, applied.Record)
		require.Len(t, r.Asked, 1, "a person is asked once")
		assert.EqualValues(t, 1, r.Writes())

		r.Repair()

		fixes, err := r.service.Fixes(r.Window, "{"+r.of+"}")
		require.NoError(t, err)
		require.Len(t, fixes.Runs, 1)
		assert.Equal(t, string(fix.StateCleared), fixes.Runs[0].State)
	})
}

// What a dry run says of a secret is neither answered, nor asked, nor kept, of a fix or of its rollback.
func TestADryRunTellsNoSecretOfAFixOrItsRollback(t *testing.T) {
	const canary = "c4n4ry-value"
	replace := func(path, value string) sdkaction.Change {
		return sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: value, After: value}
	}
	for name, change := range map[string]sdkaction.Change{
		"a secret path":                  replace("/spec/password", `"`+canary+`"`),
		"a named value in a list":        replace("/spec/env", `[{"name":"DB_PASSWORD","value":"`+canary+`"}]`),
		"a write-only place":             replace("/spec/token", `"`+canary+`"`),
		"a value above a write-only one": replace("/spec", `{"other":"`+canary+`"}`),
		"a value beneath one":            replace("/spec/token/of", `"`+canary+`"`),
		"the value of a pair in a list":  replace("/spec/containers/0/env/0/value", `"`+canary+`"`),
		"a string item of a list":        replace("/spec/args/1", `"`+canary+`"`),
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRepairWindow(t, change)
				offer := r.offer(t)

				previewed, err := r.service.PreviewFix(r.Window, "{"+r.of+`,"fix":"repair"}`)
				require.NoError(t, err)
				require.Len(t, previewed.Changes, 1)
				applied, err := r.apply(offer)
				require.NoError(t, err)
				// A run is rolled back once it is verified.
				r.Repair()
				rolled, err := r.service.Rollback(r.Window, `{"plugin":"p1","connection":"conn-1","run":"`+applied.Record+`"}`)
				require.NoError(t, err)
				synctest.Wait()

				require.Len(t, r.Asked, 2)
				held := []any{previewed, r.Asked, r.History.Snapshot()}
				for _, record := range []string{applied.Record, rolled.Record} {
					kept, _ := r.History.PreImageOf(record)
					held = append(held, kept)
				}
				encoded, err := json.Marshal(held)
				require.NoError(t, err)
				assert.NotContains(t, string(encoded), canary)
			})
		})
	}
}

// The fix that a person approves is not run when the checks were turned off while they were asked.
func TestAFixIsNotRunWhenTheChecksWereTurnedOffWhileThePersonWasAsked(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRepairWindow(t, ordinaryChange())
		offer := r.offer(t)
		r.OnAsk = r.TurnChecksOff

		_, err := r.apply(offer)

		require.Error(t, err)
		require.Len(t, r.Asked, 1)
		assert.Zero(t, r.Writes())
	})
}

// What stopped a fix is told in words, and the refusal names the record of the run that has one.
func TestAWindowIsToldWhatStoppedAFix(t *testing.T) {
	for name, tc := range map[string]struct {
		stop         func(r repairWindow)
		code, detail string
	}{
		"a person who says no": {func(r repairWindow) { r.Refused = true }, "DECLINED", "You did not approve the fix."},
		"nobody who answers": {
			func(r repairWindow) { r.Silent = true }, "DECLINED", "Nobody answered the question in time, so nothing was run.",
		},
		"a dry run with a blocker": {
			func(r repairWindow) { r.Block("locked") }, "CONFLICT",
			"The preview found blockers, so nothing was asked. Preview the fix to read them.",
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRepairWindow(t, ordinaryChange())
				offer := r.offer(t)
				tc.stop(r)

				_, err := r.apply(offer)

				var refused *apperror.AppError
				require.ErrorAs(t, err, &refused)
				assert.Equal(t, tc.code, refused.Code)
				assert.Equal(t, tc.detail, refused.Detail)
				assert.Zero(t, r.Writes())
			})
		})
	}
}

// A person who says no to a fix is asked once more. After a second no within half a minute they are told so, and not
// asked for as long.
func TestAFixDeclinedTwiceIsNotAskedForAWhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRepairWindow(t, ordinaryChange())
		offer := r.offer(t)
		r.Refused = true

		_, err := r.apply(offer)
		require.Error(t, err)
		_, err = r.apply(offer)
		require.Error(t, err)
		require.Len(t, r.Asked, 2, "one no does not silence")

		_, err = r.apply(offer)

		var refused *apperror.AppError
		require.ErrorAs(t, err, &refused)
		assert.Equal(t, "DECLINED", refused.Code)
		assert.Equal(t, "You did not approve this twice. Try again in 30 seconds.", refused.Detail)
		assert.Len(t, r.Asked, 2)
		time.Sleep(31 * time.Second)
		_, err = r.apply(r.offer(t))
		require.Error(t, err)
		assert.Len(t, r.Asked, 3)
		assert.Zero(t, r.Writes())
	})
}
