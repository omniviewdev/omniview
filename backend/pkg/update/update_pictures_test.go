package update

import (
	"testing"

	"github.com/stretchr/testify/require"

	coresettings "github.com/omniviewdev/omniview/internal/settings"
)

func TestPicturesAreFetchedOnlyWhereTheAppMayAsk(t *testing.T) {
	mode := coresettings.UpdateModeManual
	s := &UpdateService{configured: true, updateMode: func() string { return mode }}
	require.False(t, MayFetchPictures(s), "checks are off, and nobody asked")
	s.lastCheckedAt = "2026-12-29T00:00:00Z"
	require.False(t, MayFetchPictures(s), "a check that ran by itself, before the checks were turned off")
	s.asked = true
	require.True(t, MayFetchPictures(s), "the person checked")
	s.asked = false
	for _, mode = range []string{coresettings.UpdateModeAutomatic, coresettings.UpdateModeCheckOnly} {
		require.True(t, MayFetchPictures(s), mode)
	}
	require.False(t, MayFetchPictures(&UpdateService{updateMode: s.updateMode}), "a build without an updater asks nobody")
}
