package store

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	bolt "go.etcd.io/bbolt"

	"github.com/omniviewdev/plugin-sdk/settings"
)

func auditSelectionFor(scope string) AuditSelection {
	return AuditSelection{SourceID: "ledger", ConnectorID: "reader", Authority: "tenant-north", ResourceType: "build", Scope: scope}
}

func auditSelectionSnapshot(t *testing.T, s *Store, connection string) (settings.Overrides, AuditSelection) {
	t.Helper()
	table, selection, err := s.LoadOverridesWithAuditSelection("flux", connection)
	require.NoError(t, err)
	return table, selection
}

func TestAuditSelectionPersistsWithOverridesAndSurvivesOrdinaryWrites(t *testing.T) {
	s := openPatchStore(t)
	selection := auditSelectionFor("")
	selection.Revision = "not-chosen-by-the-store"
	want := settings.Overrides{"north": {"count": json.Number("9007199254740993")}, "south": {"image": "south"}}
	stored, err := s.ReplaceOverridesWithAuditSelection("flux", want, "north", "", &selection)
	require.NoError(t, err)
	require.Equal(t, want, stored)
	_, before := auditSelectionSnapshot(t, s, "north")
	require.NotEmpty(t, before.Revision)
	require.NotEqual(t, selection.Revision, before.Revision)
	selection.Revision = before.Revision
	require.Equal(t, selection, before)

	require.NoError(t, s.Close())
	reopened, err := Open(s.path)
	require.NoError(t, err)
	t.Cleanup(func() { require.NoError(t, reopened.Close()) })
	stored, after := auditSelectionSnapshot(t, reopened, "north")
	require.Equal(t, want, stored)
	require.Equal(t, before, after)

	// Generic clear/reset cannot revoke or reinterpret a receipt, even if the
	// sparse replacement has no overrides for its connection.
	_, err = reopened.ReplaceOverrides("flux", settings.Overrides{"south": {"image": "changed"}})
	require.NoError(t, err)
	stored, after = auditSelectionSnapshot(t, reopened, "north")
	require.Equal(t, settings.Overrides{"south": {"image": "changed"}}, stored)
	require.Equal(t, before, after)
}

func TestAuditSelectionStaleDisconnectAndOffABA(t *testing.T) {
	s := openPatchStore(t)
	first := auditSelectionFor("release")
	active := settings.Overrides{"north": {"enabled": true}, "south": {"image": "south"}}
	_, err := s.ReplaceOverridesWithAuditSelection("flux", active, "north", "", &first)
	require.NoError(t, err)
	_, old := auditSelectionSnapshot(t, s, "north")

	peer := auditSelectionFor("tools")
	_, err = s.ReplaceOverridesWithAuditSelection("flux", active, "south", "", &peer)
	require.NoError(t, err)
	_, savedPeer := auditSelectionSnapshot(t, s, "south")

	replacement := auditSelectionFor("security")
	_, err = s.ReplaceOverridesWithAuditSelection("flux", active, "north", old.Revision, &replacement)
	require.NoError(t, err)
	_, latest := auditSelectionSnapshot(t, s, "north")
	inactive := settings.Overrides{"north": {"enabled": false}, "south": {"image": "south"}}
	_, err = s.ReplaceOverridesWithAuditSelection("flux", inactive, "north", old.Revision, nil)
	require.ErrorIs(t, err, ErrAuditSelectionChanged)
	stored, selection := auditSelectionSnapshot(t, s, "north")
	require.Equal(t, active, stored)
	require.Equal(t, latest, selection)

	_, err = s.ReplaceOverridesWithAuditSelection("flux", inactive, "north", latest.Revision, nil)
	require.NoError(t, err)
	stored, selection = auditSelectionSnapshot(t, s, "north")
	require.Equal(t, inactive, stored)
	require.NotEmpty(t, selection.Revision)
	require.NotEqual(t, latest.Revision, selection.Revision)
	require.Equal(t, AuditSelection{Revision: selection.Revision}, selection)
	_, err = s.ReplaceOverridesWithAuditSelection("flux", active, "north", "", &first)
	require.ErrorIs(t, err, ErrAuditSelectionChanged)
	_, afterPeer := auditSelectionSnapshot(t, s, "south")
	require.Equal(t, savedPeer, afterPeer)
}

func TestAuditSelectionConcurrentCASCommitsOneMatchingTable(t *testing.T) {
	s := openPatchStore(t)
	type outcome struct {
		scope string
		err   error
	}
	start, outcomes := make(chan struct{}), make(chan outcome, 2)
	for _, scope := range []string{"release", "security"} {
		go func() {
			<-start
			selection := auditSelectionFor(scope)
			_, err := s.ReplaceOverridesWithAuditSelection("flux", settings.Overrides{"north": {"value": scope}}, "north", "", &selection)
			outcomes <- outcome{scope: scope, err: err}
		}()
	}
	close(start)
	a, b := <-outcomes, <-outcomes
	if a.err != nil {
		a, b = b, a
	}
	require.NoError(t, a.err)
	require.ErrorIs(t, b.err, ErrAuditSelectionChanged)
	stored, selection := auditSelectionSnapshot(t, s, "north")
	require.Equal(t, settings.Overrides{"north": {"value": a.scope}}, stored)
	authored := auditSelectionFor(a.scope)
	authored.Revision = selection.Revision
	require.Equal(t, authored, selection)
}

func TestAuditSelectionResetAndPluginRemovalFenceOldSnapshots(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Store, string) error
		keep   bool
	}{
		{name: "reset overrides", change: (*Store).ResetOverrides, keep: false},
		{name: "delete plugin settings", change: (*Store).DeletePluginSettings, keep: true},
		{name: "erase plugin settings", change: func(s *Store, pluginID string) error {
			_, err := s.ErasePluginSettings(pluginID, nil)
			return err
		}, keep: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := openPatchStore(t)
			receipt := auditSelectionFor("release")
			table := settings.Overrides{"north": {"enabled": true}}
			_, err := s.ReplaceOverridesWithAuditSelection("flux", table, "north", "", &receipt)
			require.NoError(t, err)
			_, old := auditSelectionSnapshot(t, s, "north")
			_, absent := auditSelectionSnapshot(t, s, "never-configured")

			require.NoError(t, tc.change(s, "flux"))
			stored, after := auditSelectionSnapshot(t, s, "north")
			if tc.keep {
				require.Equal(t, table, stored, "plugin removal keeps existing override retention")
			} else {
				require.Empty(t, stored)
			}
			require.Empty(t, after.SourceID)
			require.NotEmpty(t, after.Revision)
			_, err = s.ReplaceOverridesWithAuditSelection("flux", table, "north", old.Revision, &receipt)
			require.ErrorIs(t, err, ErrAuditSelectionChanged)
			_, err = s.ReplaceOverridesWithAuditSelection("flux", table, "never-configured", absent.Revision, &receipt)
			require.ErrorIs(t, err, ErrAuditSelectionChanged)
		})
	}
}

func TestAuditSelectionCorruptionFailsClosedWithoutHidingOrdinarySettings(t *testing.T) {
	s := openPatchStore(t)
	table := settings.Overrides{"north": {"image": "before"}}
	_, err := s.ReplaceOverrides("flux", table)
	require.NoError(t, err)
	require.NoError(t, s.db.Update(func(tx *bolt.Tx) error {
		bucket, bucketErr := tx.Bucket([]byte(auditSelectionsBucketName)).CreateBucket([]byte("flux"))
		if bucketErr != nil {
			return bucketErr
		}
		return bucket.Put([]byte("north"), []byte(`{"v":99,"sourceID":"unverified"}`))
	}))

	_, _, err = s.LoadOverridesWithAuditSelection("flux", "north")
	require.ErrorIs(t, err, errAuditSelectionCorrupt)
	selection := auditSelectionFor("release")
	_, err = s.ReplaceOverridesWithAuditSelection("flux", nil, "north", "", &selection)
	require.ErrorIs(t, err, errAuditSelectionCorrupt)
	stored, err := s.LoadOverrides("flux")
	require.NoError(t, err)
	require.Equal(t, table, stored)

	require.NoError(t, s.ResetOverrides("flux"))
	stored, recovered := auditSelectionSnapshot(t, s, "north")
	require.Empty(t, stored)
	require.Empty(t, recovered.SourceID)
	require.NotEmpty(t, recovered.Revision)
}

func TestAuditSelectionReclaimsOnlyOffRecordsWithoutRevivingOldSnapshots(t *testing.T) {
	s := openPatchStore(t)
	ended := AuditSelection{Revision: "00000000-0000-4000-8000-000000000001"}
	active := auditSelectionFor("release")
	active.Revision = "00000000-0000-4000-8000-000000000002"
	endedData, err := json.Marshal(auditSelectionDocument{Version: auditSelectionVersion, AuditSelection: ended})
	require.NoError(t, err)
	activeData, err := json.Marshal(auditSelectionDocument{Version: auditSelectionVersion, AuditSelection: active})
	require.NoError(t, err)
	require.NoError(t, s.db.Update(func(tx *bolt.Tx) error {
		bucket, bucketErr := tx.Bucket([]byte(auditSelectionsBucketName)).CreateBucket([]byte("flux"))
		if bucketErr != nil {
			return bucketErr
		}
		for i := range settings.MaxOverrideConnections - 1 {
			if putErr := bucket.Put([]byte(fmt.Sprintf("active-%04d", i)), activeData); putErr != nil {
				return putErr
			}
		}
		return bucket.Put([]byte("ended"), endedData)
	}))

	newSelection := auditSelectionFor("security")
	table := settings.Overrides{"new": {"enabled": true}}
	_, err = s.ReplaceOverridesWithAuditSelection("flux", table, "new", "", &newSelection)
	require.NoError(t, err)
	stillActive, err := s.AuditSelection("flux", "active-0000")
	require.NoError(t, err)
	require.Equal(t, active, stillActive)
	off, err := s.AuditSelection("flux", "ended")
	require.NoError(t, err)
	require.Empty(t, off.SourceID)
	require.NotEmpty(t, off.Revision)
	require.NotEqual(t, ended.Revision, off.Revision)
	_, err = s.ReplaceOverridesWithAuditSelection("flux", nil, "ended", ended.Revision, nil)
	require.ErrorIs(t, err, ErrAuditSelectionChanged)
}
