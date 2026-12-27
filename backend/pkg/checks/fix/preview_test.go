package fix_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/checks"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

func resumed() sdkaction.Preview {
	return sdkaction.Preview{Revision: "7", Changes: []sdkaction.Change{{Path: "/spec/paused", Op: sdkaction.ChangeRemove, Before: "true"}}}
}

// untold are dry runs that do not tell the whole of their change.
func untold() map[string]func(*sdkaction.Preview) {
	return map[string]func(*sdkaction.Preview){
		"a warning": func(p *sdkaction.Preview) {
			p.Warnings = []string{"The cluster's dry run changes more than the action sets."}
		},
		"a redacted value":     func(p *sdkaction.Preview) { p.Changes[0].Before = `"[REDACTED]"` },
		"a withheld value":     func(p *sdkaction.Preview) { p.Changes[0].Before = `{"a":"[withheld]"}` },
		"a redacted path":      func(p *sdkaction.Preview) { p.Changes[0].Path = "/spec/[REDACTED]" },
		"a redacted new value": func(p *sdkaction.Preview) { p.Changes[0].After = `"x [REDACTED]"` },
	}
}

func TestAPreviewSaysWhatTheChecksWouldSayAfterIt(t *testing.T) {
	r := newRig(t)
	r.preview = resumed()
	r.projection = checks.Projection{Finding: checks.ProjectedClear, Opens: []string{"A widget token=" + canary + " is open"}}

	previewed, err := r.coordinator().PreviewFix(window(t), finding, "resume")

	require.NoError(t, err)
	require.Equal(t, [][]sdkaction.Change{resumed().Changes}, r.projected)
	assert.Equal(t, checks.ProjectedClear, previewed.Projection.Finding)
	require.Len(t, previewed.Projection.Opens, 1)
	assert.NotContains(t, previewed.Projection.Opens[0], canary)
}

func TestAPreviewThatDoesNotTellItsWholeChangeIsNotProjected(t *testing.T) {
	cases := untold()
	cases["a blocker"] = func(p *sdkaction.Preview) { p.Blockers = []string{"The cluster forbids this change."} }
	for name, spoil := range cases {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.preview = resumed()
			spoil(&r.preview)
			r.projection = checks.Projection{Finding: checks.ProjectedClear}

			previewed, err := r.coordinator().PreviewFix(window(t), finding, "resume")

			require.NoError(t, err)
			assert.Empty(t, r.projected)
			assert.Equal(t, checks.ProjectedNothing, previewed.Projection.Finding)
		})
	}
}

// question is what the person would be told of a fix whose first dry run is the preview.
func question(t *testing.T, r *rig, preview sdkaction.Preview) []access.Note {
	t.Helper()
	c := r.coordinator()
	_, err := apply(t, c, offer(t, c).Hash)
	require.NoError(t, err)
	require.Len(t, r.runs, 1)
	return r.runs[0].Notes(t.Context(), preview)
}

func TestTheQuestionOfAFixSaysWhatTheChecksWouldSayAfterIt(t *testing.T) {
	for name, told := range map[string]struct {
		projection checks.Projection
		notes      []access.Note
	}{
		"clears": {
			projection: checks.Projection{Finding: checks.ProjectedClear},
			notes:      []access.Note{{Text: "Projected: this change clears the finding.", Source: access.NoteFromHost}},
		},
		"still fires and opens": {
			projection: checks.Projection{Finding: checks.ProjectedFires, Opens: []string{"Too few", "Too many"}},
			notes: []access.Note{
				{Text: "Projected: the check would still fire.", Source: access.NoteFromHost},
				{Text: "Projected to open: Too few, Too many", Source: access.NoteFromCheck},
			},
		},
		"nothing": {projection: checks.Projection{Finding: checks.ProjectedNothing}, notes: nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.projection = told.projection

			assert.ElementsMatch(t, told.notes, question(t, r, resumed()))
		})
	}
}

func TestTheQuestionOfAFixSaysNothingOfAPreviewThatIsNotWhole(t *testing.T) {
	for name, spoil := range untold() {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.projection = checks.Projection{Finding: checks.ProjectedClear}
			preview := resumed()
			spoil(&preview)

			assert.Empty(t, question(t, r, preview))
			assert.Empty(t, r.projected)
		})
	}
}

// A note is bounded by the hub, which cleans it before it counts and refuses the run over it: what does not fit is
// counted.
func TestWhatWouldOpenFitsItsNote(t *testing.T) {
	for name, opens := range map[string][]string{
		"long titles": {strings.Repeat("a long title ", 20), strings.Repeat("another one ", 20)},
		// The hub spells a word that starts with a slash, which makes it longer.
		"titles that grow": {strings.Repeat(`/a\b `, 40), "Too few"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.projection = checks.Projection{Finding: checks.ProjectedClear, Opens: opens}

			notes := question(t, r, resumed())

			require.Len(t, notes, 2)
			assert.Equal(t, "Projected to open: 2 checks", notes[1].Text)
			assert.True(t, actions.RunNoteFits(notes[1].Text))
		})
	}
}
