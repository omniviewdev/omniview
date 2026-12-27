package resource

import (
	"testing"
	"testing/synctest"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

func coverageChange(enumeration string) resourcev2.SourceFrame {
	return resourcev2.SourceFrame{Changes: &resourcev2.SourceChanges{Coverage: &resourcev2.SourceCoverage{Enumeration: enumeration, Consistency: resourcev2.ConsistencyBestEffort}}}
}

// A list and an object that are read again, or could not be, say beside the time how much of the answer there was when it was confirmed.
func TestWhatIsHeldOverSaysHowMuchOfItThereWas(t *testing.T) {
	for name, one := range map[string]struct {
		enumeration string
		changes     []string
		held        viewdata.Coverage
	}{
		"the whole":                              {enumeration: resourcev2.EnumerationExhausted, changes: nil, held: viewdata.CoverageComplete},
		"a part":                                 {enumeration: resourcev2.EnumerationPartial, changes: nil, held: viewdata.CoveragePartial},
		"not known":                              {enumeration: resourcev2.EnumerationUnknown, changes: nil, held: ""},
		"the whole, and then a part":             {enumeration: resourcev2.EnumerationExhausted, changes: []string{resourcev2.EnumerationPartial}, held: viewdata.CoveragePartial},
		"the whole, and then nothing known more": {enumeration: resourcev2.EnumerationExhausted, changes: []string{resourcev2.EnumerationUnknown}, held: viewdata.CoverageComplete},
	} {
		for kind, binding := range map[string]func(*audienceRig) viewdata.Binding{
			"list":   func(rig *audienceRig) viewdata.Binding { return resourcesBindingOf(rig.target) },
			"object": func(rig *audienceRig) viewdata.Binding { return objectBindingOf(rig.target, "a", "first") },
		} {
			t.Run(kind+" of "+name, func(t *testing.T) {
				synctest.Test(t, func(t *testing.T) {
					rig := newAudienceRig(t, nil)
					_, ctx := rig.window(t)
					arm := rig.ctrl.ViewArm()
					opened, err := arm.Open(ctx, binding(rig), viewdata.Reader{})
					require.NoError(t, err)
					require.NoError(t, arm.Sync(ctx, opened.ViewID))
					open := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
					sourceSend(open.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: []resourcev2.SourceObservation{
						coverageObservation(open.request.Target, "a", "first", "1"),
					}}})
					sourceSend(open.stream, sourceBoundary(one.enumeration))
					for _, enumeration := range one.changes {
						synctest.Wait()
						sourceSend(open.stream, coverageChange(enumeration))
					}
					require.Empty(t, lastBindingEvent(t, rig, opened).State.HeldCoverage, "a followed answer says it in its coverage")
					before := len(rig.events.EventsWithKey(opened.ViewID))

					sourceSend(open.stream, resourcev2.SourceFrame{Reset: &resourcev2.SourceReset{Reason: resourcev2.SourceResetContinuityLost}})
					// Read again, and then not at all, for a reason that no attempt mends.
					again := sourceNextOpen(t, rig.provider.scriptedSourceProvider)
					sourceSend(again.stream, resourcev2.SourceFrame{Failed: &resourcev2.SourceFailure{Code: "CERTIFICATE_ERROR", Message: "unreachable"}})
					synctest.Wait()

					told := 0
					for _, emitted := range rig.events.EventsWithKey(opened.ViewID)[before:] {
						state := requireSourceViewEvent(t, emitted).State
						if state == nil || state.AsOf.IsZero() || state.Coverage != viewdata.CoverageUnknown {
							continue
						}
						told++
						require.Equal(t, one.held, state.HeldCoverage, state.Phase)
					}
					require.Greater(t, told, 1, "the states that hold the answer over were told")
					require.Equal(t, viewdata.PhaseFailed, lastBindingEvent(t, rig, opened).State.Phase)
				})
			})
		}
	}
}
