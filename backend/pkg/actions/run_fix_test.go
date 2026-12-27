package actions

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"unicode/utf8"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// runFixRig is a fix rig whose action is discovered and whose person's questions are kept.
type runFixRig struct {
	*fixRig
	window context.Context
	asked  []access.Confirmation
}

func newRunFixRig(t *testing.T, declare ...func(*fixRig)) *runFixRig {
	t.Helper()
	r := &runFixRig{fixRig: newFixRig(t), window: previewWindow(t), asked: nil}
	for _, change := range declare {
		change(r.fixRig)
	}
	r.hub.SetBroker(NewBroker(brokerTestApprover(func(_ context.Context, question access.Confirmation) (bool, error) {
		r.asked = append(r.asked, question)
		return true, nil
	})))
	r.hub.SetChangeListConsent(true)
	r.discover(r.window, t)
	return r
}

func (r *runFixRig) fix() FixRun {
	return FixRun{Origin: fixtureOrigin(), Context: fixReason(), Fence: func(context.Context) error { return nil }, Notes: nil}
}

// hostNotes answers the notes of a run, in the host's words.
func hostNotes(texts ...string) func(context.Context, sdkaction.Preview) []access.Note {
	return func(context.Context, sdkaction.Preview) []access.Note {
		notes := make([]access.Note, len(texts))
		for i, text := range texts {
			notes[i] = access.Note{Text: text, Source: access.NoteFromHost}
		}
		return notes
	}
}

func TestRunFixRefusesWhatIsNotAFiniteFixBeforeAnyPluginCall(t *testing.T) {
	for name, change := range map[string]func(*runFixRig, *resourcev2.ActionRequest, *FixRun){
		"no origin":     func(_ *runFixRig, _ *resourcev2.ActionRequest, run *FixRun) { run.Origin = access.Origin{} },
		"no descriptor": func(_ *runFixRig, request *resourcev2.ActionRequest, _ *FixRun) { request.ExpectedDescriptor = nil },
		"a stream": func(_ *runFixRig, request *resourcev2.ActionRequest, _ *FixRun) {
			request.ExpectedDescriptor.Streaming = true
		},
		"a read effect": func(_ *runFixRig, request *resourcev2.ActionRequest, _ *FixRun) {
			request.ExpectedDescriptor.Effect = sdkaction.EffectRead
		},
		"an open-ui link": func(_ *runFixRig, request *resourcev2.ActionRequest, _ *FixRun) {
			request.ExpectedDescriptor.Effect = "open-ui"
		},
	} {
		r := newRunFixRig(t)
		request, run := r.request, r.fix()
		descriptor := *request.ExpectedDescriptor
		request.ExpectedDescriptor = &descriptor
		change(r, &request, &run)
		var acquired int
		r.hub.host = acquireCountingHost{Host: r.hub.host, acquired: &acquired}

		id, err := r.hub.RunFix(r.window, pipelineGuardPlugin, request, run, nil)

		requirePipelineCode(t, classifyRunError(err, false), "INVALID_REQUEST")
		require.Empty(t, id, name)
		require.Zero(t, acquired+r.plugin.calls+r.plugin.writes+len(r.asked), name)
		require.Empty(t, r.service.Snapshot().Records, name)
	}
}

func TestRunFixRecordsARefusalOfItsFenceAndWritesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRunFixRig(t)
		run := r.fix()
		fenced := 0
		run.Fence = func(context.Context) error {
			fenced++
			require.Len(t, r.asked, 1, "the fence runs after the approval")
			require.Equal(t, 1, r.plugin.calls, "and before the second preview")
			require.True(t, r.hub.consentMu.TryLock(), "under no hub lock")
			r.hub.consentMu.Unlock()
			return resourcev2.NewError("CONFLICT", "It changed while you were asked.")
		}

		id, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, run, nil)
		synctest.Wait()

		requirePipelineCode(t, classifyRunError(err, false), "CONFLICT")
		require.Equal(t, 1, fenced)
		require.Zero(t, r.plugin.writes)
		records := r.service.Snapshot().Records
		require.Len(t, records, 1)
		require.Equal(t, records[0].ID, id)
		require.Equal(t, string(sdkaction.OutcomeDenied), records[0].Task.State)
	})
}

func TestRunFixAsksWithItsNotesAndTellsTheObserverHowItEnded(t *testing.T) {
	for name, test := range map[string]struct {
		fail error
		want sdkaction.EventType
	}{
		"done":            {fail: nil, want: sdkaction.EventComplete},
		"an unknown end":  {fail: MarkOutcomeUnknown(errors.New("lost")), want: sdkaction.EventUnknown},
		"a known refusal": {fail: resourcev2.NewError("CONFLICT", "Not ready."), want: sdkaction.EventError},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRunFixRig(t)
				r.plugin.fail = test.fail
				run := r.fix()
				run.Context.Notes = []access.Note{{Text: "a caller's own note is not taken", Source: access.NoteFromHost}}
				run.Context.Warnings = []string{"nor its own warning"}
				run.Notes = func(_ context.Context, preview sdkaction.Preview) []access.Note {
					changes := preview.Changes
					require.Len(t, changes, 1)
					changes[0].After = "overwritten"
					return []access.Note{{Text: "No rollback: it cannot be undone.", Source: access.NoteFromCheck}}
				}
				var seen []ActionSnapshot

				id, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, run, func(s ActionSnapshot) { seen = append(seen, s) })
				require.NoError(t, err)
				synctest.Wait()

				require.Len(t, r.asked, 1)
				require.Equal(t, []access.Note{{Text: "No rollback: it cannot be undone.", Source: access.NoteFromCheck}}, r.asked[0].Context.Notes)
				require.Empty(t, r.asked[0].Context.Warnings)
				require.Equal(t, fixtureOrigin(), *r.asked[0].Origin)
				require.Equal(t, 1, r.plugin.writes, "what Notes does with its copy changes nothing")
				require.NotEmpty(t, seen)
				require.True(t, seen[len(seen)-1].Terminal)
				require.Equal(t, test.want, seen[len(seen)-1].Event.Type)
				records := r.service.Snapshot().Records
				require.Len(t, records, 1)
				require.Equal(t, records[0].ID, id)
			})
		})
	}
}

// What the hub cannot show or could not hold to is refused before the plugin is looked up.
func TestRunFixRefusesWhatItCannotHoldToBeforeAnyPluginCall(t *testing.T) {
	for name, change := range map[string]func(*runFixRig, *resourcev2.ActionRequest, *FixRun){
		"a window that draws no changes": func(r *runFixRig, _ *resourcev2.ActionRequest, _ *FixRun) { r.hub.SetChangeListConsent(false) },
		"no fence":                       func(_ *runFixRig, _ *resourcev2.ActionRequest, run *FixRun) { run.Fence = nil },
		"no dry run": func(_ *runFixRig, request *resourcev2.ActionRequest, _ *FixRun) {
			request.ExpectedDescriptor.Preview = ""
		},
		"not one instance": func(_ *runFixRig, request *resourcev2.ActionRequest, _ *FixRun) {
			request.ExpectedDescriptor.Scope = sdkaction.ScopeConnection
		},
		"no incarnation": func(_ *runFixRig, request *resourcev2.ActionRequest, _ *FixRun) { request.Reference.Incarnation = nil },
	} {
		r := newRunFixRig(t)
		request, run := r.request, r.fix()
		descriptor := *request.ExpectedDescriptor
		request.ExpectedDescriptor = &descriptor
		change(r, &request, &run)
		var acquired int
		r.hub.host = acquireCountingHost{Host: r.hub.host, acquired: &acquired}

		id, err := r.hub.RunFix(r.window, pipelineGuardPlugin, request, run, nil)

		require.Error(t, err, name)
		require.Empty(t, id, name)
		require.Zero(t, acquired+r.plugin.calls+r.plugin.writes+len(r.asked), name)
	}
}

// Every run that has a record ends with one notice, as it was recorded.
func TestRunFixTellsTheObserverOnceHowARecordedRunThatNeverStartedEnded(t *testing.T) {
	for name, test := range map[string]struct {
		arrange func(*testing.T, *runFixRig, *FixRun)
		event   sdkaction.EventType
		state   sdkaction.Outcome
	}{
		"its fence refuses": {
			arrange: func(_ *testing.T, _ *runFixRig, run *FixRun) {
				run.Fence = func(context.Context) error { return resourcev2.NewError("CONFLICT", "It changed.") }
			},
			event: sdkaction.EventError, state: sdkaction.OutcomeDenied,
		},
		"the person says no": {
			arrange: func(_ *testing.T, r *runFixRig, _ *FixRun) {
				r.hub.SetBroker(NewBroker(&countedApprover{approved: false}))
			},
			event: sdkaction.EventError, state: sdkaction.OutcomeDenied,
		},
		"the second dry run is not a preview": {
			arrange: func(_ *testing.T, r *runFixRig, _ *FixRun) {
				first := r.plugin.preview
				r.plugin.preview = func(ctx context.Context, request resourcev2.ActionRequest) (sdkaction.Preview, error) {
					if r.plugin.calls > 1 {
						return sdkaction.Preview{}, &resourcev2.ResourceOperationError{Code: "INVALID_REQUEST", Message: "unexpected response result"}
					}
					return first(ctx, request)
				}
			},
			event: sdkaction.EventUnknown, state: sdkaction.OutcomeUnknown,
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRunFixRig(t)
				run := r.fix()
				test.arrange(t, r, &run)
				var seen []ActionSnapshot

				id, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, run, func(s ActionSnapshot) { seen = append(seen, s) })
				synctest.Wait()

				require.Error(t, err)
				require.NotEmpty(t, id)
				require.Len(t, seen, 1)
				require.True(t, seen[0].Terminal)
				require.Equal(t, test.event, seen[0].Event.Type)
				records := r.service.Snapshot().Records
				require.Len(t, records, 1)
				require.Equal(t, string(test.state), records[0].Task.State)
			})
		})
	}
}

// A hook that panics, or that waits for what never comes, refuses the run: nothing stays asked, recorded as running or written.
func TestRunFixAHookThatPanicsOrBlocksRefusesTheRun(t *testing.T) {
	blocked := func(ctx context.Context) error {
		<-ctx.Done()
		return nil
	}
	for name, arrange := range map[string]func(*FixRun){
		"notes that panic": func(run *FixRun) {
			run.Notes = func(context.Context, sdkaction.Preview) []access.Note { panic("private-detail") }
		},
		"a fence that panics": func(run *FixRun) { run.Fence = func(context.Context) error { panic("private-detail") } },
		"notes that block": func(run *FixRun) {
			run.Notes = func(ctx context.Context, _ sdkaction.Preview) []access.Note {
				_ = blocked(ctx)
				return nil
			}
		},
		"a fence that blocks": func(run *FixRun) { run.Fence = blocked },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				r := newRunFixRig(t)
				run := r.fix()
				arrange(&run)

				var err error
				require.NotPanics(t, func() { _, err = r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, run, nil) })
				synctest.Wait()

				require.Error(t, err)
				require.NotContains(t, err.Error(), "private-detail")
				require.Zero(t, r.plugin.writes)
				for _, record := range r.service.Snapshot().Records {
					require.Equal(t, string(sdkaction.OutcomeDenied), record.Task.State)
				}
				require.NoError(t, r.hub.ShutdownActions(context.Background()))
			})
		})
	}
}

// ShutdownActions waits for a dispatched fix until its one terminal notice, which says that the host no longer knows.
func TestRunFixIsCountedUntilItsTerminalNotice(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRunFixRig(t)
		release := make(chan struct{})
		r.plugin.run = func(context.Context, resourcev2.ActionRequest) { <-release }
		var seen []ActionSnapshot
		_, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, r.fix(), func(s ActionSnapshot) { seen = append(seen, s) })
		require.NoError(t, err)
		synctest.Wait()
		require.Equal(t, 1, r.plugin.writes)

		var returned atomic.Bool
		var shutdown sync.WaitGroup
		shutdown.Go(func() {
			require.NoError(t, r.hub.ShutdownActions(context.Background()))
			returned.Store(true)
		})
		synctest.Wait()
		require.False(t, returned.Load(), "shutdown returned while the write ran")

		close(release)
		shutdown.Wait()
		require.Len(t, seen, 1)
		require.Equal(t, sdkaction.EventUnknown, seen[0].Event.Type)
		require.Equal(t, string(sdkaction.OutcomeUnknown), r.service.Snapshot().Records[0].Task.State)
	})
}

// The question carries what the dry run said beside its changes.
func TestRunFixAsksWithTheDryRunsWarnings(t *testing.T) {
	r := newRunFixRig(t)
	first := r.plugin.preview
	r.plugin.preview = func(ctx context.Context, request resourcev2.ActionRequest) (sdkaction.Preview, error) {
		preview, err := first(ctx, request)
		preview.Warnings = []string{"Some changes were omitted."}
		return preview, err
	}

	_, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, r.fix(), nil)

	require.NoError(t, err)
	require.Equal(t, []string{"Some changes were omitted."}, r.asked[0].Context.Warnings)
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

func TestRunFixRefusesNotesOverTheirBoundsBeforeAsking(t *testing.T) {
	for name, say := range map[string]func(context.Context, sdkaction.Preview) []access.Note{
		"six notes":  hostNotes("a", "b", "c", "d", "e", "f"),
		"a long one": hostNotes(strings.Repeat("n", 257)),
		"no text":    hostNotes("\xff"),
		"no source": func(context.Context, sdkaction.Preview) []access.Note {
			return []access.Note{{Text: "a", Source: ""}}
		},
	} {
		r := newRunFixRig(t)
		run := r.fix()
		run.Notes = say

		id, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, run, nil)

		requirePipelineCode(t, classifyRunError(err, false), "INVALID_REQUEST")
		require.Empty(t, id, name)
		require.Zero(t, r.plugin.writes+len(r.asked), name)
		require.Empty(t, r.service.Snapshot().Records, name)
	}
}

// A fix is asked in the host's window whatever the context of its caller carries, a yes to another question with it.
func TestRunFixAsksWhateverYesTheCallCarries(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRunFixRig(t)
		digest, err := sdkaction.DescriptorDigest(*r.request.ExpectedDescriptor)
		require.NoError(t, err)
		carried := context.WithValue(context.WithValue(r.window, approvedKey{}, true), approvedDigestKey{}, digest)

		_, err = r.hub.RunFix(carried, pipelineGuardPlugin, r.request, r.fix(), nil)
		synctest.Wait()

		require.NoError(t, err)
		require.Len(t, r.asked, 1)
	})
}

func TestRunFixSaysWhenItsPreviewWasShortened(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newRunFixRig(t, func(r *fixRig) { r.catalog.Resource.Types[0].History.Sensitive = true })
		// The paths alone fill the byte budget, so the notice of the withheld values takes the place of changes.
		full := sdkaction.Preview{Revision: "r1"}
		for range 30 {
			full.Changes = append(full.Changes, sdkaction.Change{Path: "/" + strings.Repeat("<", 175), Op: sdkaction.ChangeReplace})
		}
		encoded, err := full.MarshalJSON()
		require.NoError(t, err)
		room := sdkaction.MaxPreviewBytes - len(encoded)
		full.Changes[0].Path += strings.Repeat("<", room/6) + strings.Repeat("x", room%6)
		r.plugin.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) { return full, nil }
		told, listed := 0, 0
		run := r.fix()
		run.Shortened = func() { told++ }
		run.Notes = func(_ context.Context, preview sdkaction.Preview) []access.Note {
			changes := preview.Changes
			require.Equal(t, 1, told, "before the notes")
			listed = len(changes)
			return nil
		}

		_, err = r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, run, nil)
		synctest.Wait()

		require.NoError(t, err)
		require.Less(t, listed, len(full.Changes))
		require.Equal(t, 1, told)
	})
}

// A JSON Pointer is a list of names: a long one is no opaque run of a credential, in a change or in a note that names
// it. A name that is shaped as one stays hidden.
func TestRunFixCleansAPointerNameByName(t *testing.T) {
	const long = "/spec/template/spec/containers/0/env/1/value"
	const secret = "0123456789abcdef0123456789abcdef"
	r := newRunFixRig(t)
	r.provider.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
		return sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{
			{Path: long, Op: sdkaction.ChangeReplace, Before: "1", After: "2"},
			{Path: "/spec/keys/" + secret, Op: sdkaction.ChangeReplace, Before: "1", After: "2"},
		}}, nil
	}
	run := r.fix()
	run.Notes = hostNotes("Changed since the fix wrote it: "+long+", /spec/keys/"+secret+" and 2 more", "password="+secret)

	_, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, run, nil)

	require.NoError(t, err)
	require.Len(t, r.asked, 1)
	told := r.asked[0].Context
	require.Equal(t, long, told.Changes[0].Path)
	require.Equal(t, "/spec/keys/[REDACTED]", told.Changes[1].Path)
	require.Equal(t, "Changed since the fix wrote it: "+long+", /spec/keys/[REDACTED] and 2 more", told.Notes[0].Text)
	require.NotContains(t, told.Notes[1].Text, secret)
}

// White space is of a name and of a value: a question that drops or folds it would name another.
func TestRunFixSpellsTheSpaceThatAQuestionWouldDrop(t *testing.T) {
	r := newRunFixRig(t)
	r.provider.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
		return sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{
			{Path: "/spec/ a", Op: sdkaction.ChangeReplace, Before: `"a  b"`, After: `"a b "`},
			{Path: "/spec/a\u00a0b", Op: sdkaction.ChangeReplace, Before: "1", After: "2"},
		}}, nil
	}

	_, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, r.fix(), nil)

	require.NoError(t, err)
	require.Len(t, r.asked, 1)
	told := r.asked[0].Context.Changes
	require.Equal(t, `/spec/\u0020a`, told[0].Path)
	require.Equal(t, `"a \u0020b"`, told[0].Before)
	require.Equal(t, `"a b "`, told[0].After)
	require.Equal(t, `/spec/a\u00a0b`, told[1].Path)
}

// What a question would drop from a name or a value is spelled out, so that no change reads as one that changes
// nothing: every character that is not seen. What is seen stays as it is.
func TestAQuestionSpellsEveryCharacterThatIsNotSeen(t *testing.T) {
	const limit = 256
	for name, tc := range map[string]struct{ text, want string }{
		"a zero-width space":          {"a\u200bb", `a\u200bb`},
		"a right-to-left override":    {"a\u202eb", `a\u202eb`},
		"a left-to-right override":    {"a\u202db", `a\u202db`},
		"a byte order mark":           {"a\ufeffb", `a\ufeffb`},
		"a control":                   {"a\u0007b", `a\u0007b`},
		"a terminal escape":           {"a\u001b[31mb", `a\u001b[31mb`},
		"a tag beyond the plane":      {"a\U000e0041b", `a\udb40\udc41b`},
		"a selector after an emoji":   {"team \u2764\ufe0f", "team \u2764\\ufe0f"},
		"a joiner between emoji":      {"\U0001f680\u200d\U0001f680", "\U0001f680\\u200d\U0001f680"},
		"a blank Braille pattern":     {"prod\u2800", `prod\u2800`},
		"a selector beyond the plane": {"a\U000e0100b", `a\udb40\udd00b`},
		"a grapheme joiner":           {"a\u034fb", `a\u034fb`},
		"a Hangul filler":             {"a\u3164b", `a\u3164b`},
		"a combining mark":            {"cafe\u0301", "cafe\u0301"},
		"an emoji":                    {"a \U0001f680 b", "a \U0001f680 b"},
		"Chinese and Japanese text":   {"\u8a2d\u5b9a\u30e2\u30fc\u30c9", "\u8a2d\u5b9a\u30e2\u30fc\u30c9"},
	} {
		require.Equal(t, `"`+tc.want+`"`, consentValue(`"`+tc.text+`"`, limit), name)
		require.Equal(t, "/spec/"+tc.want, consentPath("/spec/"+tc.text, limit), name)
	}
	require.Equal(t, `/spec/\u200b`, consentPath("/spec/\u200b", limit), "a name of nothing that is seen")
	// Nothing of a value with no letter or digit can be a credential: it is shown as it is.
	for _, value := range []string{`""`, "{}", "[]", `"-"`, `" "`, ""} {
		require.NotEqual(t, "[REDACTED]", consentValue(value, limit), value)
	}
	require.Equal(t, `""`, consentValue(`""`, limit))
	require.Equal(t, "{}", consentValue("{}", limit))
}

// A name that holds what reads as a spelled character is not one that holds the character: its backslash is doubled. A
// value is JSON, which has doubled its own.
func TestAQuestionDoublesTheBackslashOfAName(t *testing.T) {
	const limit = 256
	require.Equal(t, `/spec/a\\u200bb`, consentPath(`/spec/a\u200bb`, limit))
	require.NotEqual(t, consentPath("/spec/a\u200bb", limit), consentPath(`/spec/a\u200bb`, limit))
	require.Equal(t, `a\\u200bb`, apperror.SpelledDisplayText(`a\u200bb`))
	require.Equal(t, `"a\\u200bb"`, consentValue(`"a\\u200bb"`, limit))
}

// Two values that differ never read as the same in a question, also where they differ in what was cut off.
func TestAQuestionNeverShowsTwoValuesAsOne(t *testing.T) {
	long := `"a` + strings.Repeat("  ", 200)
	r := newRunFixRig(t)
	r.provider.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
		return sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{
			{Path: "/spec/long", Op: sdkaction.ChangeReplace, Before: long + `x"`, After: long + `y"`},
			{Path: "/spec/same", Op: sdkaction.ChangeReplace, Before: long + `x"`, After: long + `x"`},
		}}, nil
	}

	_, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, r.fix(), nil)

	require.NoError(t, err)
	require.Len(t, r.asked, 1)
	told := r.asked[0].Context.Changes
	require.NotEqual(t, told[0].Before, told[0].After)
	require.True(t, strings.HasSuffix(told[0].After, " (differs in a part that is not shown)"), told[0].After)
	require.LessOrEqual(t, utf8.RuneCountInString(told[0].After), sdkaction.MaxPreviewValueBytes)
	require.Equal(t, told[1].Before, told[1].After, "what does not differ is not said to")
}

// A name too long to be asked about whole is not asked about in part: the question is refused. What a long value leaves
// out is counted.
func TestAQuestionLeavesNoPartOfANameOutUnsaid(t *testing.T) {
	// Spelled, the first part is past what a text may be, and the last is not.
	name := "prod/customers" + strings.Repeat(" ", 700) + "\U0001f680\u200d\U0001f680 old-logs"
	require.Empty(t, apperror.SpelledDisplayText(name))
	r := newRunFixRig(t)
	r.request.Reference.Address.ID = name

	_, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, r.fix(), nil)

	requirePipelineCode(t, classifyRunError(err, false), "INVALID_REQUEST")
	require.Empty(t, r.asked)

	const limit = 100
	padded := `"safe` + strings.Repeat(" ", 400) + `rm"`
	shown := consentValue(padded, limit)
	require.LessOrEqual(t, utf8.RuneCountInString(shown), limit)
	kept, count, found := strings.Cut(shown, "… ")
	require.True(t, found, shown)
	hidden, err := strconv.Atoi(strings.TrimSuffix(count, " more characters"))
	require.NoError(t, err, shown)
	require.Equal(t, apperror.Spelled(string([]rune(padded)[:len([]rune(padded))-hidden])), kept, "as many as are not shown")
}

// A path too long to be shown whole keeps the field that changes and says how much is left out between; where the name
// of the field does not fit, nothing says which field changes, and the question is refused.
func TestAQuestionKeepsTheFieldOfALongPath(t *testing.T) {
	const limit = 100
	middle := strings.Repeat("abc-", 40)
	require.Equal(t, "/spec/… 160 more characters …/image", consentPath("/spec/"+middle+"/image", limit))
	require.Equal(t, "/spec/"+middle+"/image", consentPath("/spec/"+middle+"/image", 256))
	require.Empty(t, consentPath("/spec/"+middle, limit))
	// The name alone, spelled and cut, would fit beside what stands before it.
	require.Empty(t, consentPath("/abc"+strings.Repeat(" ", 60)+"image", 256))

	// Spelled, this path is past what a question shows of one, though it is within what a dry run states.
	r := newRunFixRig(t)
	r.provider.preview = func(context.Context, resourcev2.ActionRequest) (sdkaction.Preview, error) {
		return sdkaction.Preview{Revision: "r1", Changes: []sdkaction.Change{
			{Path: "/spec/a" + strings.Repeat(" ", 60) + "image", Op: sdkaction.ChangeReplace, Before: "1", After: "2"},
		}}, nil
	}

	_, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, r.fix(), nil)

	requirePipelineCode(t, classifyRunError(err, false), "UNSUPPORTED")
	require.Empty(t, r.asked)
}

// Who suggests a run is told to the person, cleaned as every other word of the question.
func TestRunFixTellsWhoSuggestsIt(t *testing.T) {
	r := newRunFixRig(t)
	run := r.fix()
	run.Context.SuggestedBy = &access.Suggester{ID: "acme", Name: "Acme token=ghp_0123456789012345678901234567890123456"}

	_, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, run, nil)

	require.NoError(t, err)
	require.Len(t, r.asked, 1)
	require.NotNil(t, r.asked[0].Context.SuggestedBy)
	require.Equal(t, "acme", r.asked[0].Context.SuggestedBy.ID)
	require.NotContains(t, r.asked[0].Context.SuggestedBy.Name, "ghp_0123")
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}

// Final is the last look before the write, after the second preview.
func TestRunFixRefusesWhatFinalRefuses(t *testing.T) {
	r := newRunFixRig(t)
	run := r.fix()
	asked := 0
	run.Final = func(context.Context) error {
		asked++
		return resourcev2.NewError("CONFLICT", "Taken back.")
	}

	_, err := r.hub.RunFix(r.window, pipelineGuardPlugin, r.request, run, nil)

	require.ErrorContains(t, err, "Taken back")
	require.Equal(t, 1, asked)
	require.Zero(t, r.plugin.writes)
	require.NoError(t, r.hub.ShutdownActions(context.Background()))
}
