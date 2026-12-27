package activity

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"
)

const fixOwner = "native:fixture-plugin"

func preImageInstant() time.Time { return time.Unix(1700000000, 123456789).UTC() }

func preImageOrigin() *access.Origin {
	return &access.Origin{
		Kind: "fix", CheckID: "fixture-check", CheckVersion: "1", FindingID: "finding-1", FixID: "repair",
		EvidenceHash: strings.Repeat("a", 64),
	}
}

func TestFixRunPreImageIsPrivateDurableAndWriteOnce(t *testing.T) {
	s, root := newActionBaselineService(t)
	changes := []sdkaction.Change{{Op: sdkaction.ChangeRemove, Path: "/old", Before: `"private"`}}
	ordinary, err := s.BeginUserActionTask(fixOwner, taskSpec("Ordinary"), nil)
	require.NoError(t, err)
	require.Error(t, s.SetActionPreImage(fixOwner, ordinary.ID, changes, preImageInstant()))
	run, err := s.BeginUserActionTask(fixOwner, taskSpec("Repair"), preImageOrigin())
	require.NoError(t, err)
	require.Error(t, s.SetActionPreImage("native:other", run.ID, changes, preImageInstant()))
	physical := countActionBaselineCommits(t, s, root, func() error {
		return s.SetActionPreImage(fixOwner, run.ID, changes, preImageInstant())
	})
	require.Equal(t, 1, physical.commits)
	changes[0].Before = `"changed"`
	revision := s.Snapshot().Revision
	require.Error(t, s.SetActionPreImage(fixOwner, run.ID, changes, preImageInstant()))
	require.Equal(t, revision, s.Snapshot().Revision)
	image, ok := s.PreImageOf(run.ID)
	require.True(t, ok)
	require.False(t, image.Truncated)
	require.Equal(t, []PreImageEntry{{Path: "/old", Before: `"private"`}}, image.Entries)
	image.Entries[0].Before = "mutated"
	_, err = s.FinishOwnedTask(fixOwner, sdk.FinishTaskRequest{ID: run.ID, State: stateSucceeded})
	require.NoError(t, err)
	require.NoError(t, s.Shutdown())
	reopened, err := NewService(root, nil)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Shutdown()) })
	require.Nil(t, reopened.LoadFailure())
	got, found := reopened.PreImageOf(run.ID)
	require.True(t, found)
	require.Equal(t, `"private"`, got.Entries[0].Before)
	require.Equal(t, preImageInstant(), got.PreviewedAt)
	wire, err := json.Marshal(reopened.Snapshot())
	require.NoError(t, err)
	require.NotContains(t, string(wire), "preImage")
	require.NotContains(t, string(wire), "private")
}

func TestFixRunPreImageCutsWholeValuesAndEntries(t *testing.T) {
	for _, tc := range []struct {
		name, path, before string
		count, kept        int
		wantValue          string
		truncated          bool
	}{
		{"root", "", "null", 1, 1, "null", false},
		{"paths only", "/sensitive", "", 1, 1, "", true},
		{"oversize path", "/" + strings.Repeat("p", 128), "2", 1, 0, "", true},
		{"oversize value", "/a", `"` + strings.Repeat("x", 255) + `"`, 1, 1, "", true},
		{"oversize count", "/a", "42", 17, 16, "42", true},
		{"escaped bytes", "/" + strings.Repeat("<", 127), "1", 6, 5, "1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			changes := make([]sdkaction.Change, tc.count)
			for i := range changes {
				changes[i] = sdkaction.Change{Op: sdkaction.ChangeRemove, Path: tc.path, Before: tc.before}
			}
			got, err := actionPreImage(changes, preImageInstant())
			require.NoError(t, err)
			require.Len(t, got.Entries, tc.kept)
			require.Equal(t, tc.truncated, got.Truncated)
			for _, entry := range got.Entries {
				require.Equal(t, tc.path, entry.Path)
				require.Equal(t, tc.wantValue, entry.Before)
			}
			encoded, err := json.Marshal(got)
			require.NoError(t, err)
			require.LessOrEqual(t, len(encoded), 4096)
			var saved savedActivityRecord
			require.NoError(t, saved.decodePreImage(activityJSONDecoder(encoded)))
			require.Equal(t, got, saved.preImage)
		})
	}
}

func TestFixRunRejectsForgedPreImageOnReload(t *testing.T) {
	s, _ := newActionBaselineService(t)
	run, err := s.BeginUserActionTask(fixOwner, taskSpec("Repair"), nil)
	require.NoError(t, err)
	data, err := json.Marshal(s.state)
	require.NoError(t, err)
	forged := bytes.Replace(data, []byte(`"record":`), []byte(`"preImage":{"entries":[],"truncated":false,"previewedAt":"2026-01-01T00:00:00Z"},"record":`), 1)
	_, _, err = decodePersistedState(forged)
	require.ErrorContains(t, err, "requires a run origin")
	_, present := s.PreImageOf(run.ID)
	require.False(t, present)
	for _, data := range []string{
		`{"entries":[{"path":"/a"}],"truncated":false}`,
		`{"entries":[{"path":"/a","before":"not-json"}],"truncated":false}`,
		`{"entries":[{"path":"/a","Path":"/other"}],"truncated":true}`,
		`{"entries":[],"Truncated":true,"truncated":false}`,
		`{"entries":null,"truncated":false}`,
	} {
		var saved savedActivityRecord
		stamped := strings.Replace(data, `{"entries":`, `{"previewedAt":"2026-01-01T00:00:00Z","entries":`, 1)
		require.Error(t, saved.decodePreImage(activityJSONDecoder([]byte(stamped))))
	}
}
