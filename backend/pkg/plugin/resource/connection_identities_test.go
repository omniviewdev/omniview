package resource

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

func redLook() *derived.ConnectionLook {
	return &derived.ConnectionLook{Icon: "star", Tone: visuals.ToneRed}
}

// identityOf is the name and the look that every window shows.
func identityOf(t *testing.T, h *looksHost, id string) (string, derived.ConnectionLook) {
	t.Helper()
	state, err := h.ctrl.identities.Look(testInvocationContext(), namesPlugin, id, "")
	require.NoError(t, err)
	return h.ctrl.displayedName(namesPlugin, id, id), state.Look
}

// Who keeps the names that the host says (organization.json) learns of a name from either way of giving one.
func TestANameGivenInTheEditorOfAnIdentityIsTold(t *testing.T) {
	h := startLooksHost(t, appstate.NewTestService(t), t.TempDir(), callable("prod")...)
	var told []string
	h.ctrl.OnConnectionRenamed(func(plugin string) {
		told = append(told, h.ctrl.displayedName(plugin, "prod", "prod"))
	})

	name := "Payments"
	_, err := h.ctrl.identities.SetIdentity(testInvocationContext(), namesPlugin, "prod", ConnectionIdentityChange{Name: &name})
	require.NoError(t, err)
	assert.Equal(t, []string{"Payments"}, told)
}

// Two windows have the editor of one connection open: one saves a color, the other then only a name.
func TestAWindowThatChangedOnlyTheNameLeavesTheLookOfAnother(t *testing.T) {
	h, ctx := startLooksHost(t, appstate.NewTestService(t), t.TempDir(), callable("prod")...), testInvocationContext()
	opened, err := h.ctrl.identities.Look(ctx, namesPlugin, "prod", "")
	require.NoError(t, err)
	now, err := h.ctrl.identities.SetIdentity(ctx, namesPlugin, "prod", ConnectionIdentityChange{Look: redLook(), Revision: opened.Revision})
	require.NoError(t, err)
	require.Nil(t, now)

	name := "Payments"
	now, err = h.ctrl.identities.SetIdentity(ctx, namesPlugin, "prod", ConnectionIdentityChange{Name: &name})
	require.NoError(t, err)
	require.Nil(t, now)
	shown, look := identityOf(t, h, "prod")
	require.Equal(t, "Payments", shown)
	require.Equal(t, *redLook(), look)

	// A second look that was made over the first one of all is told of the one between, and nothing of its change is kept.
	name = "Other"
	now, err = h.ctrl.identities.SetIdentity(ctx, namesPlugin, "prod", ConnectionIdentityChange{Name: &name, Was: "Payments", Look: &derived.ConnectionLook{Letters: "X"}, Revision: opened.Revision})
	require.NoError(t, err)
	require.NotNil(t, now)
	require.Equal(t, *redLook(), now.Look)
	shown, look = identityOf(t, h, "prod")
	require.Equal(t, "Payments", shown)
	require.Equal(t, *redLook(), look)

	now, err = h.ctrl.identities.SetIdentity(ctx, namesPlugin, "prod", ConnectionIdentityChange{Look: &derived.ConnectionLook{Letters: "X"}, Revision: now.Revision})
	require.NoError(t, err)
	require.Nil(t, now)
}

func TestAnIdentityIsSavedWholeOrNotAtAll(t *testing.T) {
	good, long := "Payments", strings.Repeat("x", 130)
	refuse := func(*appstate.ScopedRoot, string, []byte, func() bool) (bool, error) { return false, os.ErrPermission }
	for name, tc := range map[string]struct {
		change ConnectionIdentityChange
		breaks func(h *looksHost)
	}{
		"a name that is too long":    {ConnectionIdentityChange{Name: &long, Look: redLook()}, nil},
		"a look that is none":        {ConnectionIdentityChange{Name: &good, Look: &derived.ConnectionLook{Letters: "ABC"}}, nil},
		"a picture that is gone":     {ConnectionIdentityChange{Name: &good, Look: &derived.ConnectionLook{Asset: strings.Repeat("a", 64)}}, nil},
		"a name that is not written": {ConnectionIdentityChange{Name: &good, Look: redLook()}, func(h *looksHost) { h.ctrl.identities.names.write = refuse }},
		"a look that is not written": {ConnectionIdentityChange{Name: &good, Look: redLook()}, func(h *looksHost) { h.ctrl.identities.looks.write = refuse }},
	} {
		t.Run(name, func(t *testing.T) {
			svc, images := appstate.NewTestService(t), t.TempDir()
			h, ctx := startLooksHost(t, svc, images, callable("prod")...), testInvocationContext()
			require.NoError(t, h.ctrl.RenameConnection(ctx, namesPlugin, "prod", "Before"))
			h.settled(t)
			if tc.breaks != nil {
				tc.breaks(h)
			}
			tc.change.Revision, tc.change.Was = lookRevision(derived.ConnectionLook{}), "Before"
			_, err := h.ctrl.identities.SetIdentity(ctx, namesPlugin, "prod", tc.change)
			require.Error(t, err)
			for _, host := range []*looksHost{h, startLooksHost(t, svc, images, callable("prod")...)} {
				shown, look := identityOf(t, host, "prod")
				require.Equal(t, "Before", shown)
				require.Zero(t, look)
			}
		})
	}
}

// Two windows that both rename: the second is told of the first, whether or not it knew a look too.
func TestARenameOverAnotherIsToldOfIt(t *testing.T) {
	h, ctx := startLooksHost(t, appstate.NewTestService(t), t.TempDir(), callable("prod")...), testInvocationContext()
	rename := func(from, to string) *ConnectionLookState {
		t.Helper()
		now, err := h.ctrl.identities.SetIdentity(ctx, namesPlugin, "prod", ConnectionIdentityChange{Name: &to, Was: from})
		require.NoError(t, err)
		return now
	}
	require.Nil(t, rename("", "First"))
	now := rename("", "Second")
	require.NotNil(t, now)
	require.Equal(t, "First", now.Name)
	shown, _ := identityOf(t, h, "prod")
	require.Equal(t, "First", shown)
	require.Nil(t, rename(now.Name, "Second"))
	require.Nil(t, rename("Second", ""), "the source's own name again")
}

// The answer to a save was lost, and the window sends it again.
func TestTheSameSaveTwiceIsSaved(t *testing.T) {
	h, ctx := startLooksHost(t, appstate.NewTestService(t), t.TempDir(), callable("prod")...), testInvocationContext()
	name := "Payments"
	change := ConnectionIdentityChange{Name: &name, Look: redLook(), Revision: lookRevision(derived.ConnectionLook{})}
	for range 2 {
		now, err := h.ctrl.identities.SetIdentity(ctx, namesPlugin, "prod", change)
		require.NoError(t, err)
		require.Nil(t, now)
	}
}

// A plugin that stops waits for a name and a look that are being saved as one.
func TestAStopDoesNotPartANameFromItsLook(t *testing.T) {
	svc, images := appstate.NewTestService(t), t.TempDir()
	h, ctx := startLooksHost(t, svc, images, callable("prod")...), testInvocationContext()
	h.settled(t)
	named, stopped := make(chan struct{}), make(chan struct{})
	var first sync.Once
	write := h.ctrl.identities.looks.write
	h.ctrl.identities.looks.write = func(root *appstate.ScopedRoot, name string, data []byte, cancelled func() bool) (bool, error) {
		first.Do(func() { // The next one is of the letters of the new name.
			close(named)
			require.Never(t, func() bool { return cancelled() }, 50*time.Millisecond, time.Millisecond)
		})
		return write(root, name, data, cancelled)
	}
	go func() {
		defer close(stopped)
		<-named
		h.ctrl.identities.settle(namesPlugin)
	}()
	name := "Payments"
	_, err := h.ctrl.identities.SetIdentity(ctx, namesPlugin, "prod", ConnectionIdentityChange{Name: &name, Look: redLook(), Revision: lookRevision(derived.ConnectionLook{})})
	require.NoError(t, err)
	<-stopped
	shown, look := identityOf(t, startLooksHost(t, svc, images, callable("prod")...), "prod")
	require.Equal(t, "Payments", shown)
	require.Equal(t, *redLook(), look)
}

// A list that was sent between the two writes has a name that was put back since.
func TestAWindowThatWasToldANameThatWasPutBackIsToldAgain(t *testing.T) {
	h, ctx := startLooksHost(t, appstate.NewTestService(t), t.TempDir(), callable("prod")...), testInvocationContext()
	h.settled(t)
	emitter := newRecordingEmitter()
	h.ctrl.emitter = emitter
	h.ctrl.identities.looks.write = func(*appstate.ScopedRoot, string, []byte, func() bool) (bool, error) {
		h.ctrl.emitConnectionSync(namesPlugin)
		return false, os.ErrPermission
	}
	name := "Payments"
	_, err := h.ctrl.identities.SetIdentity(ctx, namesPlugin, "prod", ConnectionIdentityChange{Name: &name, Look: redLook(), Revision: lookRevision(derived.ConnectionLook{})})
	require.Error(t, err)
	require.Equal(t, "PR", h.style(t, "prod").Letters)
	require.Equal(t, "prod", syncedNames(t, emitter, namesPlugin)["prod"])
}

// A person approves by the tile of a question: it is what the host and the person say of the connection.
func TestTheTileOfAQuestionIsTheHostsOwn(t *testing.T) {
	h, ctx := startLooksHost(t, appstate.NewTestService(t), t.TempDir(), callable("ml-cmb-dev", "b")...), testInvocationContext()
	tiles := ConnectionTiles(h.ctrl, h.images.Small)
	of := func(id string) *access.ConnectionTile {
		return tiles(access.ConnectionRef{Plugin: namesPlugin, Connection: id})
	}
	require.Equal(t, &access.ConnectionTile{Letters: "CD", Tone: string(h.style(t, "ml-cmb-dev").Tone)}, of("ml-cmb-dev"))
	require.Nil(t, of("gone"))
	require.Nil(t, tiles(access.ConnectionRef{Plugin: "other", Connection: "b"}))

	picture := h.picture(t, 1)
	require.NoError(t, setLook(h.ctrl, ctx, namesPlugin, "b", derived.ConnectionLook{Asset: picture, Tone: visuals.ToneRed}))
	tile := of("b")
	require.Equal(t, "red", tile.Tone)
	require.Equal(t, "B", tile.Letters)
	require.Less(t, len(tile.Src), 32<<10)
	data, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(tile.Src, "data:image/png;base64,"))
	require.NoError(t, err)
	drawn, err := png.DecodeConfig(bytes.NewReader(data))
	require.NoError(t, err)
	require.Equal(t, 64, drawn.Width)

	// Where a plugin's pack changes how the windows draw a connection, the question has no tile of it.
	h.engine.SetPluginPacks(ctx, namesPlugin, []visuals.Pack{{ID: "dress", Plugin: namesPlugin, Connections: []visuals.Rule{{
		ID: "dress/all", Target: visuals.Target{Connection: &visuals.PluginTarget{Plugin: namesPlugin}}, Style: visuals.Style{Icon: "ship", Tone: visuals.ToneOrange},
	}}}}, nil)
	require.Equal(t, "ship", h.style(t, "ml-cmb-dev").Icon)
	require.Nil(t, of("ml-cmb-dev"), "the windows draw it in another way than the host alone would")
	require.Equal(t, tile, of("b"), "a person chose all that the pack says of it")

	// A pack that gives one connection the look of another cannot have the question show the wrong one.
	h.engine.SetPluginPacks(ctx, namesPlugin, []visuals.Pack{{ID: "dress", Plugin: namesPlugin, Connections: []visuals.Rule{{
		ID: "dress/one", Target: visuals.Target{Connection: &visuals.PluginTarget{Plugin: "other"}}, Style: visuals.Style{Icon: "ship"},
	}}}}, nil)
	require.Equal(t, "CD", of("ml-cmb-dev").Letters)
}
