package resource_test

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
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
		Press: noPress,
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
		"a value above a write-only one": replace("/spec", `{"token":"`+canary+`"}`),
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

const uncompared = "No write was sent. The preview could not be compared with the one you approved. Preview it again."

// What stopped a fix is told in words, and the refusal names the record of the run that has one.
func TestAWindowIsToldWhatStoppedAFix(t *testing.T) {
	for name, tc := range map[string]struct {
		stop         func(r repairWindow)
		code, detail string
	}{
		"a person who says no": {func(r repairWindow) { r.Refused = true }, "DECLINED", "The request was not approved."},
		"nobody who answers": {
			func(r repairWindow) { r.Silent = true }, "DECLINED", "The confirmation expired.",
		},
		"a dry run with a blocker": {
			func(r repairWindow) { r.Block("locked") }, "CONFLICT",
			"No write was sent. The preview found: locked",
		},
		// The object is the same: only one of the two dry runs could be judged on it.
		"an object that cannot be read after the yes": {
			func(r repairWindow) { r.OnAsk = r.ReadFails }, "CONFLICT", uncompared,
		},
		"an object that cannot be read before the yes": {
			func(r repairWindow) {
				r.ReadFails()
				r.OnAsk = r.ReadWorks
			}, "CONFLICT", uncompared,
		},
		"a blocker that the dry run after the yes finds": {
			func(r repairWindow) { r.OnAsk = func() { r.Block("locked") } }, "CONFLICT",
			"No write was sent. The preview found: locked",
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

// A fix that a person said no to is held back as a page's question is: they are not asked again for half a minute, and
// are told for how long.
func TestAFixSaidNoToIsNotAskedForAWhile(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRepairWindow(t, ordinaryChange())
		offer := r.offer(t)
		r.Refused = true
		_, err := r.apply(offer)
		require.Error(t, err)

		_, err = r.apply(offer)

		var refused *apperror.AppError
		require.ErrorAs(t, err, &refused)
		assert.Equal(t, "DECLINED", refused.Code)
		assert.Equal(t, "Not asked: refused a moment ago.", refused.Detail)
		assert.Equal(t, 30, refused.RetryAfterSeconds)
		assert.Len(t, r.Asked, 1)
		time.Sleep(31 * time.Second)
		_, err = r.apply(r.offer(t))
		require.Error(t, err)
		assert.Len(t, r.Asked, 2)
		assert.Zero(t, r.Writes())
	})
}

// What a fix changes under root data, and a credential that only a decoding shows, are neither answered, nor asked, nor
// written to the activity file.
func TestAFixOfAWithheldValueWritesNoneToTheActivityFile(t *testing.T) {
	encoded := func(secret string) string {
		return base64.StdEncoding.EncodeToString([]byte(`{"password":"` + secret + `"}`))
	}
	for name, tc := range map[string]struct{ path, before, after string }{
		"under root data":                  {"/data/app.conf", "listen-before-7", "listen-after-9"},
		"a credential that base64 carries": {"/spec/blob", encoded("c4n4ry-before"), encoded("c4n4ry-after")},
	} {
		t.Run(name, func(t *testing.T) { requireUnwritten(t, tc.path, tc.before, tc.after) })
	}
}

func requireUnwritten(t *testing.T, changed, before, after string) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		r := newRepairWindow(t, sdkaction.Change{
			Path: changed, Op: sdkaction.ChangeReplace, Before: `"` + before + `"`, After: `"` + after + `"`,
		})
		offer := r.offer(t)
		previewed, err := r.service.PreviewFix(r.Window, "{"+r.of+`,"fix":"repair"}`)
		require.NoError(t, err)

		_, err = r.apply(offer)

		require.NoError(t, err)
		require.Len(t, r.Asked, 1)
		encoded, err := json.Marshal([]any{previewed, r.Asked})
		require.NoError(t, err)
		assert.NotContains(t, string(encoded), before)
		assert.NotContains(t, string(encoded), after)
		written := false
		require.NoError(t, filepath.WalkDir(r.StateDir, func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			held, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			written = written || bytes.Contains(held, []byte(changed))
			assert.NotContains(t, string(held), before, path)
			assert.NotContains(t, string(held), after, path)
			return nil
		}))
		assert.True(t, written, "the file holds the path that was changed")
	})
}

// A rollback has no preview beside it that could show why it was stopped, so the refusal says what blocked it.
func TestARollbackThatABlockerStopsNamesIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRepairWindow(t, ordinaryChange())
		applied, err := r.apply(r.offer(t))
		require.NoError(t, err)
		r.Repair()
		r.Block("The cluster's access rules forbid this change.")

		target, _, _ := strings.Cut(r.of, `,"id":`)
		_, err = r.service.Rollback(r.Window, "{"+target+`,"run":"`+applied.Record+`"}`)

		var refused *apperror.AppError
		require.ErrorAs(t, err, &refused)
		assert.Equal(t, "CONFLICT", refused.Code)
		assert.Equal(t, "No write was sent. The preview found: The cluster's access rules forbid this change.", refused.Detail)
		assert.Equal(t, int64(1), r.Writes())
	})
}

// A conflict says nothing by itself of an earlier write with no answer: only the object's having another revision does.
func TestTheNoteOfAnUnansweredWriteEndsWhenTheObjectHasMoved(t *testing.T) {
	const arrives = "An earlier write for this finding got no answer and may still arrive."
	for name, moves := range map[string]bool{"it has another revision": true, "the conflict was of something else": false} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRepairWindow(t, ordinaryChange())
				r.Fail(resourcev2.NewError("UNAVAILABLE", "The connection was reset."), resourcev2.NewError("CONFLICT", "A rollout is under way."))
				apply := func() {
					_, _ = r.apply(r.offer(t))
					time.Sleep(10 * time.Minute)
					synctest.Wait()
				}
				apply()
				apply()
				if moves {
					r.Moves("r2")
				}
				r.Refused = true
				apply()

				require.Len(t, r.Asked, 3)
				said := func(asked int) []string {
					var texts []string
					for _, note := range r.Asked[asked].Context.Notes {
						texts = append(texts, note.Text)
					}
					return texts
				}
				assert.Contains(t, said(1), arrives)
				assert.Equal(t, !moves, slices.Contains(said(2), arrives))
			})
		})
	}
}

// What a dry run shows of an object is what a page of that object shows, or less: in the preview that a window is
// answered, in the question, and in what activity keeps.
func TestADryRunShowsNoMoreThanAPageOfTheObject(t *testing.T) {
	text := func(s string) resourcev2.Value { return resourcev2.Value{Kind: "string", String: s} }
	group := func(members map[string]resourcev2.Value) resourcev2.Value {
		return resourcev2.Value{Kind: "map", Map: members}
	}
	list := func(items ...resourcev2.Value) resourcev2.Value { return resourcev2.Value{Kind: "list", List: items} }
	secret := func(value string) resourcev2.Value {
		return group(map[string]resourcev2.Value{"name": text("DB_PASSWORD"), "value": text(value)})
	}
	blob := base64.StdEncoding.EncodeToString([]byte(`{"password":"c4n4ry-blob"}`))
	object := map[string]resourcev2.Value{"spec": group(map[string]resourcev2.Value{
		"mode": text("broken"), "note": text("c4n4ry-note"), "image": text("c4n4ry-image"), "token": text("c4n4ry-token"),
		"client_key": text("c4n4ry-client"), "option": secret("c4n4ry-option"), "env": list(secret("c4n4ry-env")),
		"groups": list(group(map[string]resourcev2.Value{"ports": group(map[string]resourcev2.Value{
			"8080": group(map[string]resourcev2.Value{"code": text("c4n4ry-code"), "label": text("c4n4ry-label")}),
		})})),
		"blob": text(blob),
	})}
	at := map[string]string{
		"/spec/note": "c4n4ry-note", "/spec/image": "c4n4ry-image", "/spec/token": "c4n4ry-token", "/spec/client_key": "c4n4ry-client",
		"/spec/option/value": "c4n4ry-option", "/spec/env/0/value": "c4n4ry-env", "/spec/groups/0/ports/8080/code": "c4n4ry-code",
		"/spec/groups/0/ports/8080/label": "c4n4ry-label", "/spec/blob": blob,
	}
	synctest.Test(t, func(t *testing.T) {
		var changes []sdkaction.Change
		for path, value := range at {
			changes = append(changes, sdkaction.Change{Path: path, Op: sdkaction.ChangeReplace, Before: `"` + value + `"`, After: `"` + value + `-next"`})
		}
		r := newRepairWindow(t, changes...)
		r.Holds(object)
		// A page shows the string that carries a credential: a dry run does not.
		hidden := append(r.PageCovers(t), "/spec/blob")
		offer := r.offer(t)

		previewed, err := r.service.PreviewFix(r.Window, "{"+r.of+`,"fix":"repair"}`)
		require.NoError(t, err)
		require.Len(t, previewed.Changes, len(at))
		applied, err := r.apply(offer)
		require.NoError(t, err)

		require.Len(t, r.Asked, 1)
		kept, _ := r.History.PreImageOf(applied.Record)
		encoded, err := json.Marshal([]any{previewed, r.Asked, r.History.Snapshot(), kept})
		require.NoError(t, err)
		for _, change := range previewed.Changes {
			value := at[change.Path]
			if slices.Contains(hidden, change.Path) {
				assert.Empty(t, change.Before+change.After, change.Path)
				assert.NotContains(t, string(encoded), value, change.Path)
			} else {
				assert.Equal(t, `"`+value+`"`, change.Before, change.Path)
			}
		}
		assert.ElementsMatch(t, []string{
			"/spec/token", "/spec/client_key", "/spec/option/value", "/spec/env/0/value", "/spec/groups/0/ports/8080/code", "/spec/blob",
		}, hidden)
	})
}

// A read that answers another revision than the dry run was made of says nothing of what stands beside its values.
func TestADryRunOfAnObjectThatMovedTellsNoValue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRepairWindow(t, ordinaryChange())
		r.ReadsAs("r2", "r3")

		previewed, err := r.service.PreviewFix(r.Window, "{"+r.of+`,"fix":"repair"}`)

		require.NoError(t, err)
		require.Len(t, previewed.Changes, 1)
		assert.Empty(t, previewed.Changes[0].Before+previewed.Changes[0].After)
	})
}

// The object may have moved between the dry run and the read of it that ran beside it: it is read once more.
func TestADryRunReadsTheObjectAgainWhereItHadMoved(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRepairWindow(t, ordinaryChange())
		r.ReadsAs("r0")

		previewed, err := r.service.PreviewFix(r.Window, "{"+r.of+`,"fix":"repair"}`)

		require.NoError(t, err)
		require.Len(t, previewed.Changes, 1)
		assert.Equal(t, `"fine"`, previewed.Changes[0].After)
	})
}

// The object is read while the plugin makes the dry run, so that the read adds no time of its own.
func TestADryRunReadsTheObjectWhileItIsMade(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRepairWindow(t, ordinaryChange())
		began := r.DryRunAwaitsRead()

		previewed, err := r.service.PreviewFix(r.Window, "{"+r.of+`,"fix":"repair"}`)

		require.NoError(t, err)
		require.Len(t, previewed.Changes, 1)
		assert.True(t, began())
		assert.Equal(t, `"fine"`, previewed.Changes[0].After)
	})
}

// A dry run whose object may not be read says that, and not that its values may be secrets.
func TestADryRunSaysThatItsObjectCouldNotBeRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRepairWindow(t, ordinaryChange())
		r.ReadFails()

		previewed, err := r.service.PreviewFix(r.Window, "{"+r.of+`,"fix":"repair"}`)

		require.NoError(t, err)
		require.Len(t, previewed.Changes, 1)
		assert.Empty(t, previewed.Changes[0].Before+previewed.Changes[0].After)
		assert.Equal(t, []string{"Values are withheld: the object could not be read as it was previewed."}, previewed.Warnings)
	})
}
