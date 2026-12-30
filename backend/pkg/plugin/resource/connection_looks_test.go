package resource

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"maps"
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	"github.com/omniviewdev/omniview/internal/appstate"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// looksHost is a host that lists connections and has a visual store and an image store, as the application has.
type looksHost struct {
	ctrl   *controller
	engine *derived.Engine
	images *visualassets.Disk
	source *namesSource
}

func startLooksHost(t *testing.T, svc *appstate.Service, images string, listed ...types.Connection) *looksHost {
	t.Helper()
	store, err := visualassets.Open(images)
	require.NoError(t, err)
	t.Cleanup(store.Close)
	store.Retain(visualassets.UserRoot, nil)
	h := &looksHost{engine: derived.NewEngine(derived.Options{Assets: store}), images: store, source: &namesSource{}}
	h.source.set(listed...)
	ctrl, _ := newLastKnownController(t, svc)
	ctrl.SetDerived(h.engine)
	t.Cleanup(ctrl.visualDemand.stop)
	require.NoError(t, KeepConnectionPictures(ctrl, svc.Plugins()))
	h.ctrl = ctrl
	provider := integrationProvider("pods")
	provider.LoadConnectionsFunc = h.source.load
	registerMockPlugin(ctrl, namesPlugin, provider)
	ctrl.identities.looks.start(namesPlugin)
	ctrl.identities.names.start(namesPlugin)
	h.load(t)
	t.Cleanup(func() { h.settled(t) })
	return h
}

func (h *looksHost) load(t *testing.T) {
	t.Helper()
	_, err := h.ctrl.LoadConnections(testInvocationContext(), namesPlugin)
	require.NoError(t, err)
	h.ctrl.emitConnectionSync(namesPlugin)
}

func (h *looksHost) style(t *testing.T, id string) derived.VisualStyle {
	t.Helper()
	style := h.engine.Visual(derived.ConnectionKeyPrefix + namesPlugin + "/" + id)
	require.NotNil(t, style, id)
	shown := *style
	shown.ID = 0
	return shown
}

// settled waits until nothing is being saved.
func (h *looksHost) settled(t *testing.T) {
	t.Helper()
	require.Eventually(t, func() bool {
		h.ctrl.identities.looks.proposing.Lock()
		defer h.ctrl.identities.looks.proposing.Unlock()
		return !h.ctrl.identities.looks.saving[namesPlugin]
	}, 10*time.Second, time.Millisecond)
}

func (h *looksHost) kept(id string) connectionLook {
	return h.ctrl.identities.looks.of(namesPlugin)[id]
}

// setLook gives a connection a look as an editor that was opened just now does.
func setLook(ctrl *controller, ctx context.Context, pluginID, id string, look derived.ConnectionLook) error { //nolint:revive // The arguments of the call.
	now, err := ctrl.identities.SetIdentity(ctx, pluginID, id, ConnectionIdentityChange{Look: &look, Revision: lookRevision(ctrl.identities.looks.chosen(pluginID, id, lookUseOf(ctrl.identities.lookClaims(pluginID))))})
	if now != nil {
		return errLookMoved
	}
	return err
}

func (h *looksHost) picture(t *testing.T, shade uint8) string {
	t.Helper()
	pixels := image.NewNRGBA(image.Rect(0, 0, 256, 256))
	for i := range pixels.Pix {
		pixels.Pix[i] = 0xff
	}
	pixels.Set(1, 1, color.NRGBA{R: shade, A: 0xff})
	for x := range 128 {
		pixels.Set(x, 0, color.NRGBA{G: shade, A: 0xff})
	}
	var out bytes.Buffer
	require.NoError(t, png.Encode(&out, pixels))
	asset, err := h.images.Put(t.Context(), "", out.Bytes(), visualassets.PictureSide)
	require.NoError(t, err)
	return asset.ID
}

func callable(names ...string) []types.Connection {
	out := make([]types.Connection, len(names))
	for i, name := range names {
		out[i] = sourceConnection(name, name, "", "https://"+name, nil)
	}
	return out
}

func looksPath(svc *appstate.Service) string {
	return filepath.Join(svc.Root(), "plugins", namesPlugin, "store", connectionLooksStoreName)
}

func TestAConnectionKeepsItsColorThroughARenameANewSiblingAndARestart(t *testing.T) {
	svc, images := appstate.NewTestService(t), t.TempDir()
	h := startLooksHost(t, svc, images, callable("ml-cmb-dev", "ml-cmb-prd")...)
	dev, prd := h.style(t, "ml-cmb-dev"), h.style(t, "ml-cmb-prd")
	require.Equal(t, "CD", dev.Letters)
	require.NotEqual(t, dev.Tone, prd.Tone)

	require.NoError(t, h.ctrl.RenameConnection(testInvocationContext(), namesPlugin, "ml-cmb-prd", "Payments prod"))
	require.Equal(t, derived.VisualStyle{Letters: "PP", Tone: prd.Tone, Auto: true}, h.style(t, "ml-cmb-prd"), "the letters follow the name and the color stays")

	h.source.set(callable("ml-cmb-aaa", "ml-cmb-dev", "ml-cmb-prd", "ml-cmb-stg")...)
	h.load(t)
	require.Equal(t, dev, h.style(t, "ml-cmb-dev"))
	require.Equal(t, prd.Tone, h.style(t, "ml-cmb-prd").Tone)
	fresh := h.style(t, "ml-cmb-aaa")
	h.settled(t)

	again := startLooksHost(t, svc, images, callable("ml-cmb-aaa")...)
	require.Equal(t, fresh, again.style(t, "ml-cmb-aaa"), "also when its siblings are not listed any more")
}

func TestAPersonsLookIsKeptAndResetToTheSameDefault(t *testing.T) {
	svc, images, ctx := appstate.NewTestService(t), t.TempDir(), testInvocationContext()
	h := startLooksHost(t, svc, images, callable("prod")...)
	before := h.style(t, "prod")
	require.NoError(t, setLook(h.ctrl, ctx, namesPlugin, "prod", derived.ConnectionLook{Letters: " é1 ", Tone: visuals.ToneRed}))
	require.Equal(t, derived.VisualStyle{Letters: "É1", Tone: visuals.ToneRed}, h.style(t, "prod"))

	restarted := startLooksHost(t, svc, images, callable("prod")...)
	require.Equal(t, derived.VisualStyle{Letters: "É1", Tone: visuals.ToneRed}, restarted.style(t, "prod"))
	state, err := restarted.ctrl.identities.Look(ctx, namesPlugin, "prod", "Big one")
	require.NoError(t, err)
	require.Equal(t, derived.ConnectionLook{Letters: "É1", Tone: visuals.ToneRed}, state.Look)
	require.Equal(t, derived.VisualStyle{Letters: "BO", Tone: before.Tone, Auto: true}, *state.Default)
	require.NoError(t, setLook(restarted.ctrl, ctx, namesPlugin, "prod", derived.ConnectionLook{}))
	require.Equal(t, before, restarted.style(t, "prod"))
}

func TestALookThatIsNotOneIsRefused(t *testing.T) {
	h := startLooksHost(t, appstate.NewTestService(t), t.TempDir(), callable("prod")...)
	for name, look := range map[string]derived.ConnectionLook{
		"three letters":        {Letters: "ABC"},
		"an invisible letter":  {Letters: "\u202eA"},
		"two faces":            {Letters: "A", Icon: "star"},
		"a glyph that is none": {Icon: "../star"},
		"a color that is none": {Tone: "gold"},
		"an image that is not": {Asset: "x"},
		"one never uploaded":   {Asset: strings.Repeat("a", 64)},
		"a mask of nothing":    {Mask: true},
	} {
		require.Error(t, setLook(h.ctrl, testInvocationContext(), namesPlugin, "prod", look), name)
	}
	require.Error(t, setLook(h.ctrl, testInvocationContext(), namesPlugin, "other", derived.ConnectionLook{Tone: visuals.ToneRed}))
	require.Equal(t, derived.ConnectionLook{}, h.kept("prod").ConnectionLook)
}

// What colors a connection, first to last: the person's choice in the editor, a rule of the person's, one of a pack, the color that its
// plugin offered, and the host's own. Each stands over the next one, whichever came first.
func TestTheOrderOfWhatColorsAConnection(t *testing.T) {
	svc, images := appstate.NewTestService(t), t.TempDir()
	h, ctx := startLooksHost(t, svc, images, callable("prod")...), testInvocationContext()
	h.settled(t)
	rule := func(id string, tone visuals.Tone) []visuals.Rule {
		return []visuals.Rule{{ID: id, Target: visuals.Target{Connection: &visuals.PluginTarget{Plugin: namesPlugin}}, Style: visuals.Style{Tone: tone}}}
	}
	pack := func(rules []visuals.Rule) {
		h.engine.SetPluginPacks(ctx, namesPlugin, []visuals.Pack{{ID: "p", Plugin: namesPlugin, Connections: rules}}, nil)
	}
	users := func(rules []visuals.Rule) {
		doc, err := json.Marshal(map[string]any{"version": 2, "revision": 1, "rules": rules})
		require.NoError(t, err)
		parsed, issues := derived.ParseUserRules(doc)
		require.Empty(t, issues)
		require.Len(t, parsed.List(), len(rules))
		h.engine.SetUserRules(parsed, nil)
	}
	offer := func(tone visuals.Tone) bool {
		taken, err := h.ctrl.identities.OfferTone(ctx, namesPlugin, "prod", tone)
		require.NoError(t, err)
		return taken
	}
	drawn := func() visuals.Tone { return h.style(t, "prod").Tone }
	own := drawn()

	require.True(t, offer(visuals.ToneOrange))
	require.False(t, offer(visuals.ToneGreen), "it is taken once")
	require.Equal(t, visuals.ToneOrange, drawn(), "an offer over the host's own")
	state, err := h.ctrl.identities.Look(ctx, namesPlugin, "prod", "")
	require.NoError(t, err)
	require.Zero(t, state.Look, "an offer is no choice of the person's")
	require.Equal(t, visuals.ToneOrange, state.Default.Tone)

	pack(rule("p/1", visuals.TonePink))
	require.Equal(t, visuals.TonePink, drawn(), "a later rule of a pack over an offer")
	users(rule("user/1", visuals.ToneBlue))
	require.Equal(t, visuals.ToneBlue, drawn(), "a rule of the person's over a pack's")
	pack(nil)
	require.Equal(t, visuals.ToneBlue, drawn(), "and over an offer")
	require.NoError(t, setLook(h.ctrl, ctx, namesPlugin, "prod", derived.ConnectionLook{Tone: visuals.ToneRed}))
	require.Equal(t, visuals.ToneRed, drawn(), "a choice over a rule of the person's")
	users(nil)
	require.Equal(t, visuals.ToneRed, drawn(), "and over an offer")
	pack(rule("p/1", visuals.TonePink))
	require.Equal(t, visuals.ToneRed, drawn(), "and over a pack's rule")
	require.NoError(t, setLook(h.ctrl, ctx, namesPlugin, "prod", derived.ConnectionLook{}))
	require.Equal(t, visuals.TonePink, drawn())

	// An offer for a connection that a rule paints already, and after a start.
	h = startLooksHost(t, svc, images, callable("prod", "b")...)
	require.Equal(t, visuals.ToneOrange, drawn())
	pack(rule("p/1", visuals.TonePink))
	_, err = h.ctrl.identities.OfferTone(ctx, namesPlugin, "b", visuals.ToneGreen)
	require.NoError(t, err)
	require.Equal(t, visuals.TonePink, h.style(t, "b").Tone)
	pack(nil)
	require.Equal(t, visuals.ToneGreen, h.style(t, "b").Tone)
	require.NotEqual(t, visuals.ToneOrange, own)
}

func TestTheLooksOfRemovedConnectionsAndUninstalledPluginsGoWithTheirPictures(t *testing.T) {
	svc, ctx := appstate.NewTestService(t), testInvocationContext()
	h := startLooksHost(t, svc, t.TempDir(), callable("a", "b")...)
	picture := h.picture(t, 1)
	require.NoError(t, setLook(h.ctrl, ctx, namesPlugin, "a", derived.ConnectionLook{Asset: picture}))
	h.settled(t)
	h.ctrl.identities.looks.forget(namesPlugin, "a", lookUse{})
	h.ctrl.identities.looks.flush(namesPlugin)
	require.NotContains(t, h.ctrl.identities.looks.of(namesPlugin), "a")
	require.Contains(t, h.ctrl.identities.looks.of(namesPlugin), "b")

	h.ctrl.identities.looks.settle(namesPlugin)
	require.NoError(t, h.ctrl.identities.looks.erase(namesPlugin))
	require.NoFileExists(t, looksPath(svc))
	require.Empty(t, h.ctrl.identities.looks.of(namesPlugin))
}

// The store collects what nothing holds. The picture of a connection is held from before its look is saved until it is replaced, and by a
// plugin that does not start.
func TestThePicturesOfConnectionsAreHeld(t *testing.T) {
	svc, images, ctx := appstate.NewTestService(t), t.TempDir(), testInvocationContext()
	h := startLooksHost(t, svc, images, callable("a")...)
	first := h.picture(t, 1)
	require.NoError(t, setLook(h.ctrl, ctx, namesPlugin, "a", derived.ConnectionLook{Asset: first}))
	held := holdingStore{Disk: h.images, roots: map[string][]string{}}
	engine := derived.NewEngine(derived.Options{Assets: &held})
	ctrl, _ := newLastKnownController(t, svc)
	ctrl.SetDerived(engine)
	t.Cleanup(ctrl.visualDemand.stop)
	require.NoError(t, KeepConnectionPictures(ctrl, svc.Plugins()))
	require.Equal(t, map[string][]string{"looks:p": {first}, "looks": nil}, held.roots)

	require.NoError(t, os.WriteFile(looksPath(svc), []byte("{"), 0o600))
	held.roots = map[string][]string{}
	ctrl.identities.looks.unreadWait = time.Hour
	require.Error(t, KeepConnectionPictures(ctrl, svc.Plugins()))
	require.NotContains(t, held.roots, "looks", "nothing is collected when a file could not be used")
	aside, err := filepath.Glob(looksPath(svc) + ".invalid.*")
	require.NoError(t, err)
	require.Len(t, aside, 1)
	require.NoError(t, KeepConnectionPictures(ctrl, svc.Plugins()), "the next run is not held up again")
}

func TestLooksThatCannotBeReadHoldCollectionUpUntilTheyCan(t *testing.T) {
	svc := appstate.NewTestService(t)
	require.NoError(t, os.MkdirAll(looksPath(svc), 0o700)) // a folder in the file's place
	ctrl, _ := newLastKnownController(t, svc)
	held := holdingStore{Disk: nil, roots: map[string][]string{}}
	ctrl.SetDerived(derived.NewEngine(derived.Options{Assets: &held}))
	t.Cleanup(ctrl.visualDemand.stop)
	ctrl.identities.looks.unreadWait = time.Millisecond
	released := func() bool {
		held.mu.Lock()
		defer held.mu.Unlock()
		_, let := held.roots["looks"]
		return let
	}
	require.Error(t, KeepConnectionPictures(ctrl, svc.Plugins()))
	require.Never(t, released, 100*time.Millisecond, time.Millisecond, "a read that fails again releases nothing")
	require.NoError(t, os.Remove(looksPath(svc)))
	require.Eventually(t, released, 10*time.Second, time.Millisecond)
}

// The limit of the file is the one that a person is told, whatever the ids are made of.
func TestTheSizeOfALookIsItsSizeInTheFile(t *testing.T) {
	const chars = "ab/:<>&\"\\\n\t\b\f\x01\x7f\u2028é漢😀"
	random := rand.New(rand.NewPCG(1, 2))
	text := func(most int) string {
		letters := make([]rune, random.IntN(most))
		for i := range letters {
			letters[i] = []rune(chars)[random.IntN(len([]rune(chars)))]
		}
		return string(letters)
	}
	looks := map[string]connectionLook{}
	size := len(`{"version":1,"looks":{}}`)
	for i := range 500 {
		id := strconv.Itoa(i) + text(120)
		looks[id] = connectionLook{Hue: visuals.TonePink, Offered: visuals.ToneGreen, Of: text(3), ConnectionLook: derived.ConnectionLook{
			Letters: text(3), Icon: text(3), Asset: text(3), Mask: random.IntN(2) == 0, Tone: visuals.Tone(text(3)),
		}}
		size += lookSize(id, looks[id])
	}
	file, err := newConnectionLooks(nil, nil, nil).kind.encode(looks)
	require.NoError(t, err)
	require.Equal(t, len(file), size-1, "the last entry has no comma")
}

type holdingStore struct {
	*visualassets.Disk
	mu    sync.Mutex
	roots map[string][]string
}

func (s *holdingStore) Retain(root string, ids []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.roots[root] = ids
}

func TestAWriteThatFailsLeavesTheLookAndTheListAsTheyWere(t *testing.T) {
	h := startLooksHost(t, appstate.NewTestService(t), t.TempDir(), callable("a")...)
	h.settled(t)
	h.ctrl.identities.looks.write = func(*appstate.ScopedRoot, string, []byte, func() bool) (bool, error) { return false, os.ErrPermission }
	before := h.style(t, "a")
	require.Error(t, setLook(h.ctrl, testInvocationContext(), namesPlugin, "a", derived.ConnectionLook{Tone: visuals.ToneRed}))
	require.Equal(t, before, h.style(t, "a"))

	h.source.set(callable("a", "b")...)
	h.load(t)
	given := h.style(t, "b")
	require.NotEmpty(t, given.Tone, "a list says a color that could not be saved")
	h.settled(t)
	h.load(t)
	require.Equal(t, given, h.style(t, "b"))
}

func TestAConnectionThatMovedTakesItsLookAlong(t *testing.T) {
	looks := newConnectionLooks(nil, nil, nil)
	kept := map[string]connectionLook{"old": {Hue: visuals.TonePink, ConnectionLook: derived.ConnectionLook{Icon: "star"}}}
	looks.pluginOf(namesPlugin).shown.Store(&kept)
	looks.saving[namesPlugin] = true // nothing is saved here
	moved := types.Connection{ID: "new", Name: "new", FormerIDs: []string{"old"}}
	for name, tc := range map[string]struct {
		listed []types.Connection
		want   string
	}{
		"to the one that claims it":  {[]types.Connection{moved}, "star"},
		"not from one that is there": {[]types.Connection{moved, {ID: "old", Name: "old"}}, ""},
		"not when two claim it":      {[]types.Connection{moved, {ID: "too", Name: "too", FormerIDs: []string{"old"}}}, ""},
	} {
		delete(looks.proposed, namesPlugin)
		worn := looks.worn(namesPlugin, tc.listed, claimsOfFormerIDs(tc.listed, true))
		require.Equal(t, tc.want, worn[0].Chosen.Icon, name)
	}
}

func TestADamagedEntryCostsItselfAndADamagedFileIsMovedAside(t *testing.T) {
	looks, leftOut, err := decodeConnectionLooks([]byte(`{"version":1,"looks":{"a":{"hue":"teal"},"b":{"hue":"red"},"c":7,"d":{"letters":"abc"},"e":{"icon":"star","tone":"red"},"f":{"hue":"pink","letters":"abc"},"g":{"hue":"teal","letters":7}}}`), 1<<20)
	require.NoError(t, err)
	require.Equal(t, 5, leftOut)
	require.Equal(t, map[string]connectionLook{
		"a": hueOnly(visuals.ToneTeal), "e": {ConnectionLook: derived.ConnectionLook{Icon: "star", Tone: visuals.ToneRed}},
		"f": hueOnly(visuals.TonePink), "g": hueOnly(visuals.ToneTeal),
	}, looks, "a good hue stays")
	for _, file := range []string{`{`, `{"version":2,"looks":{}}`, `{"version":1,"looks":{},"more":1}`, `{"version":1,"looks":{}} x`} {
		_, _, err = decodeConnectionLooks([]byte(file), 1<<20)
		require.Error(t, err, file)
	}
}

func hueOnly(hue visuals.Tone) connectionLook { return connectionLook{Hue: hue} }

func TestRoomIsMadeFromWhatIsMissedLeast(t *testing.T) {
	star := connectionLook{Hue: visuals.ToneBlue, ConnectionLook: derived.ConnectionLook{Icon: "star"}}
	copied := star
	copied.Of = "moved"
	saved := map[string]connectionLook{"listed": hueOnly(visuals.TonePink), "gone": hueOnly(visuals.TonePink), "gone too": star, "former": copied, "moved": star}
	use := lookUse{listed: map[string]bool{"listed": true, "moved": true, "new": true}, claimer: map[string]string{"former": "moved"}}
	left := func(limit int) []string {
		looks := newConnectionLooks(nil, nil, nil)
		looks.kind.maxEntries = limit
		next := maps.Clone(saved)
		next["new"] = hueOnly(visuals.ToneTeal)
		looks.makeRoom(next, saved, use)
		return slices.Sorted(maps.Keys(next))
	}
	require.Equal(t, []string{"former", "gone", "gone too", "listed", "moved", "new"}, left(6))
	require.Equal(t, []string{"gone", "gone too", "listed", "moved", "new"}, left(5))
	require.Equal(t, []string{"gone too", "listed", "moved", "new"}, left(4))
	require.Equal(t, []string{"gone too", "listed", "moved"}, left(1), "what is chosen and what is listed stays")
}

func TestEveryColorOfALongListIsSaved(t *testing.T) {
	const many = maxConnectionNames + 904
	names := make([]string, many)
	for i := range names {
		names[i] = "service-" + strconv.Itoa(i)
	}
	svc, images := appstate.NewTestService(t), t.TempDir()
	h := startLooksHost(t, svc, images, callable(names...)...)
	h.settled(t)
	require.Len(t, h.ctrl.identities.looks.of(namesPlugin), many)
	require.Empty(t, h.ctrl.identities.looks.proposed[namesPlugin])
	before := make([]visuals.Tone, 20)
	for i := range before {
		before[i] = h.style(t, names[i]).Tone
		require.NoError(t, h.ctrl.RenameConnection(testInvocationContext(), namesPlugin, names[i], "Renamed "+strconv.Itoa(i)))
	}
	again := startLooksHost(t, svc, images, callable(names...)...)
	for i := range before {
		require.Equal(t, before[i], again.style(t, names[i]).Tone, names[i])
	}
}

// A list that is longer than what is kept: as much as there is room for is saved, a person's choice is refused with the reason, and ids
// that come and go leave nothing in memory.
func TestAListBeyondTheLimitSavesWhatFits(t *testing.T) {
	h, ctx := startLooksHost(t, appstate.NewTestService(t), t.TempDir(), callable("a")...), testInvocationContext()
	h.settled(t)
	h.ctrl.identities.looks.kind.maxEntries = 3
	h.source.set(callable("a", "b", "c", "d", "e")...)
	h.load(t)
	h.settled(t)
	require.Len(t, h.ctrl.identities.looks.of(namesPlugin), 3)
	require.Contains(t, h.ctrl.identities.looks.of(namesPlugin), "a")

	unsaved := slices.Sorted(maps.Keys(h.ctrl.identities.looks.proposed[namesPlugin]))
	require.Len(t, unsaved, 2)
	err := setLook(h.ctrl, ctx, namesPlugin, unsaved[0], derived.ConnectionLook{Tone: visuals.ToneRed})
	require.ErrorContains(t, err, "Remove a connection to make room")

	h.settled(t)
	h.load(t) // the choice, which was refused, changed nothing
	h.settled(t)
	// A save that is tried waits for the lock.
	entries := h.ctrl.identities.looks.pluginOf(namesPlugin)
	require.NoError(t, entries.acquire(t.Context()))
	h.load(t)
	h.ctrl.identities.looks.proposing.Lock()
	tried := h.ctrl.identities.looks.saving[namesPlugin]
	h.ctrl.identities.looks.proposing.Unlock()
	entries.release()
	require.False(t, tried, "what had no room is not tried again beside the same entries")
	h.source.set(callable("b", "c", "d")...)
	h.load(t)
	h.settled(t)
	require.Empty(t, h.ctrl.identities.looks.proposed[namesPlugin], "it is tried again for another list")

	h.ctrl.identities.looks.write = func(*appstate.ScopedRoot, string, []byte, func() bool) (bool, error) { return false, os.ErrPermission }
	for round := range 20 {
		h.source.set(callable("a", "x"+strconv.Itoa(round))...)
		h.load(t)
	}
	h.settled(t)
	h.ctrl.identities.looks.proposing.Lock()
	defer h.ctrl.identities.looks.proposing.Unlock()
	require.LessOrEqual(t, len(h.ctrl.identities.looks.proposed[namesPlugin]), 2, "only what is listed is proposed")
}

// The saver installs what it saved and then takes the proposal away. A list at that moment finds the color in one of the two.
func TestAListThatRacesTheSaveKeepsTheColor(t *testing.T) {
	const rounds = 20000
	looks := newConnectionLooks(nil, nil, nil)
	listed := []types.Connection{{ID: "a", Name: "prod"}}
	given := connectionHues[(connectionHueStart("prod")+1)%len(connectionHues)] // not the one that a list would give again
	claims := claimsOfFormerIDs(listed, false)
	p := looks.pluginOf(namesPlugin)
	none, saved := map[string]connectionLook{}, map[string]connectionLook{"a": hueOnly(given)}
	for range rounds {
		p.shown.Store(&none)
		looks.proposed[namesPlugin] = map[string]connectionLook{"a": hueOnly(given)}
		looks.saving[namesPlugin] = true
		var group sync.WaitGroup
		group.Go(func() {
			p.shown.Store(&saved)
			looks.proposing.Lock()
			delete(looks.proposed[namesPlugin], "a")
			looks.proposing.Unlock()
		})
		require.Equal(t, given, looks.worn(namesPlugin, listed, claims)[0].Hue)
		group.Wait()
	}
}

// Everything that is accepted is what a start reads back.
func TestAcceptedLettersAreTheOnesThatAreLoaded(t *testing.T) {
	marks := []string{"", "\u0301", "\u0302", "\u0307", "\u0308", "\u030a", "\u030c", "\u0323", "\u0327", "\u0328", "\u0345", "A"}
	accepted := 0
	for r := rune(1); r <= unicode.MaxRune; r++ {
		if !unicode.IsLetter(r) && !unicode.IsNumber(r) && !unicode.IsSymbol(r) || unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hangul, r) {
			continue
		}
		for _, mark := range marks {
			first, err := canonicalConnectionLook(derived.ConnectionLook{Letters: string(r) + mark})
			if err != nil {
				continue
			}
			accepted++
			again, err := canonicalConnectionLook(first)
			if err != nil || again != first {
				t.Fatalf("%q%q is kept as %q and is read as %q: %v", r, mark, first.Letters, again.Letters, err)
			}
		}
	}
	require.Greater(t, accepted, 100000)

	svc, images := appstate.NewTestService(t), t.TempDir()
	h := startLooksHost(t, svc, images, callable("prod")...)
	require.NoError(t, setLook(h.ctrl, testInvocationContext(), namesPlugin, "prod", derived.ConnectionLook{Letters: "i\u0307", Tone: visuals.ToneRed}))
	require.Equal(t, derived.VisualStyle{Letters: "\u0130", Tone: visuals.ToneRed}, startLooksHost(t, svc, images, callable("prod")...).style(t, "prod"))
}

func TestAConnectionThatGoesBackToItsFormerIDFindsItsLook(t *testing.T) {
	svc, images := appstate.NewTestService(t), t.TempDir()
	h := startLooksHost(t, svc, images, callable("old")...)
	require.NoError(t, setLook(h.ctrl, testInvocationContext(), namesPlugin, "old", derived.ConnectionLook{Icon: "star", Tone: visuals.ToneRed}))
	h.settled(t)
	chosen := h.style(t, "old")

	moved := callable("new")
	moved[0].FormerIDs = []string{"old"}
	use := claimsOfFormerIDs(moved, true)
	require.Equal(t, "star", h.ctrl.identities.looks.worn(namesPlugin, moved, use)[0].Chosen.Icon)
	h.settled(t)
	require.Equal(t, "star", h.kept("new").Icon)

	require.Equal(t, chosen, startLooksHost(t, svc, images, callable("old")...).style(t, "old"))
}

func TestAFailedLookIsToldAsAnyFailureOfAResource(t *testing.T) {
	h, ctx := startLooksHost(t, appstate.NewTestService(t), t.TempDir(), callable("prod")...), testInvocationContext()
	_, readErr := h.ctrl.identities.Look(ctx, namesPlugin, "other", "")
	_, offerErr := h.ctrl.identities.OfferTone(ctx, namesPlugin, "prod", "gold")
	for name, err := range map[string]error{
		"read": readErr, "offer": offerErr, "choose": setLook(h.ctrl, ctx, namesPlugin, "prod", derived.ConnectionLook{Letters: "ABC"}),
	} {
		var app *apperror.AppError
		require.ErrorAs(t, err, &app, name)
		require.NotEmpty(t, app.Class, name)
	}
}

// Lists, choices, removals and stops at once end, and what is said last is what is kept.
func TestLooksUnderEverythingAtOnce(t *testing.T) {
	h, ctx := startLooksHost(t, appstate.NewTestService(t), t.TempDir(), callable("a", "b", "c")...), testInvocationContext()
	var group sync.WaitGroup
	for i := range 8 {
		group.Go(func() {
			for range 10 {
				switch i % 4 {
				case 0:
					_ = setLook(h.ctrl, ctx, namesPlugin, "a", derived.ConnectionLook{Letters: strconv.Itoa(i)})
				case 1:
					h.ctrl.emitConnectionSync(namesPlugin)
				case 2:
					h.ctrl.identities.looks.forget(namesPlugin, "b", lookUse{})
					h.ctrl.identities.looks.flush(namesPlugin)
				case 3:
					h.ctrl.identities.looks.settle(namesPlugin)
					h.ctrl.identities.looks.start(namesPlugin)
				}
			}
		})
	}
	group.Wait()
	require.NoError(t, setLook(h.ctrl, ctx, namesPlugin, "a", derived.ConnectionLook{Letters: "Z"}))
	require.Equal(t, "Z", h.style(t, "a").Letters)
}

// toldLook is how the visual store draws a connection, also one that no plugin lists; nil for one it knows nothing of.
func toldLook(engine *derived.Engine, id string) *derived.VisualStyle {
	style := engine.TypeStyles()[derived.ConnectionKeyPrefix+namesPlugin+"/"+id]
	if style == nil {
		return nil
	}
	shown := *style
	shown.ID = 0
	return &shown
}

// A window draws its first page before any plugin has listed a connection, and names connections of plugins that do not run and ones that
// are not listed any more.
func TestTheLooksOnFileAreToldBeforeAPluginListsAndWhereNoneDoes(t *testing.T) {
	svc, images, ctx := appstate.NewTestService(t), t.TempDir(), testInvocationContext()
	h := startLooksHost(t, svc, images, callable("payments-prod", "analytics", "gone")...)
	picture := h.picture(t, 1)
	require.NoError(t, setLook(h.ctrl, ctx, namesPlugin, "payments-prod", derived.ConnectionLook{Icon: "shield", Tone: visuals.ToneRed}))
	require.NoError(t, setLook(h.ctrl, ctx, namesPlugin, "gone", derived.ConnectionLook{Asset: picture}))
	h.settled(t)
	was := map[string]*derived.VisualStyle{}
	for _, id := range []string{"payments-prod", "analytics", "gone"} {
		was[id] = toldLook(h.engine, id)
		require.NotNil(t, was[id], id)
	}
	same := func(when string, engine *derived.Engine, ids ...string) {
		t.Helper()
		for _, id := range ids {
			require.Equal(t, was[id], toldLook(engine, id), "%s: %s", when, id)
			require.NotNil(t, engine.Visual(derived.ConnectionKeyPrefix+namesPlugin+"/"+id), "%s: %s by its key", when, id)
		}
	}

	h.source.set(callable("payments-prod", "analytics")...)
	h.load(t)
	h.settled(t)
	same("not listed any more", h.engine, "payments-prod", "analytics", "gone")

	require.NoError(t, h.ctrl.OnPluginStop(namesPlugin, config.PluginMeta{}))
	h.ctrl.emitConnectionSync(namesPlugin)
	same("listed by a plugin that stopped", h.engine, "payments-prod", "analytics", "gone")

	// The next run, before a plugin starts.
	store, err := visualassets.Open(images)
	require.NoError(t, err)
	t.Cleanup(store.Close)
	next, _ := newLastKnownController(t, svc)
	engine := derived.NewEngine(derived.Options{Assets: store})
	next.SetDerived(engine)
	t.Cleanup(next.visualDemand.stop)
	require.NoError(t, KeepConnectionPictures(next, svc.Plugins()))
	same("at the next start", engine, "payments-prod", "analytics", "gone")
	style, _ := engine.HostStyle(namesPlugin, "payments-prod")
	require.Nil(t, style, "a question of the approval window draws no connection that is not listed")
	require.Empty(t, engine.Catalog().Connections, "a rule is not offered what is not listed")
}

// What a person said of the connections of a plugin goes with it, all of it: neither a name nor a look is there for a plugin that is
// installed again.
func TestAnUninstallTakesTheNamesAndTheLooks(t *testing.T) {
	svc, ctx := appstate.NewTestService(t), testInvocationContext()
	h := startLooksHost(t, svc, t.TempDir(), callable("a")...)
	name := "Mine"
	look := derived.ConnectionLook{Tone: visuals.ToneRed}
	now, err := h.ctrl.identities.SetIdentity(ctx, namesPlugin, "a", ConnectionIdentityChange{Name: &name, Look: &look, Revision: lookRevision(derived.ConnectionLook{})})
	require.NoError(t, err)
	require.Nil(t, now)
	h.settled(t)
	require.NoError(t, h.ctrl.OnPluginStop(namesPlugin, config.PluginMeta{}))
	require.NoError(t, h.ctrl.OnPluginUninstalled(namesPlugin))
	require.Nil(t, toldLook(h.engine, "a"))
	h.ctrl.identities.start(namesPlugin)
	require.Empty(t, h.ctrl.identities.names.of(namesPlugin))
	require.Empty(t, h.ctrl.identities.looks.of(namesPlugin))
}

// A file from before the names were kept is read whole, and has them once its plugin has listed its connections.
func TestAFileOfLooksWithoutNamesReadsAndIsCompleted(t *testing.T) {
	svc := appstate.NewTestService(t)
	require.NoError(t, os.MkdirAll(filepath.Dir(looksPath(svc)), 0o700))
	require.NoError(t, os.WriteFile(looksPath(svc), []byte(`{"version":1,"looks":{"payments-prod":{"hue":"teal"},"dev":{"hue":"pink","name":7}}}`), 0o600))
	ctrl, _ := newLastKnownController(t, svc)
	engine := derived.NewEngine(derived.Options{})
	ctrl.SetDerived(engine)
	t.Cleanup(ctrl.visualDemand.stop)
	require.NoError(t, KeepConnectionPictures(ctrl, svc.Plugins()))
	require.Equal(t, &derived.VisualStyle{Tone: visuals.ToneTeal, Auto: true}, toldLook(engine, "payments-prod"))
	require.Equal(t, &derived.VisualStyle{Tone: visuals.TonePink, Auto: true}, toldLook(engine, "dev"), "what is no letters is left out alone")

	h := startLooksHost(t, svc, t.TempDir(), callable("payments-prod", "dev")...)
	h.settled(t)
	require.Equal(t, connectionLook{Hue: visuals.ToneTeal, Name: "payments-prod"}, h.kept("payments-prod"))
	saved, err := os.ReadFile(looksPath(svc))
	require.NoError(t, err)
	h.load(t)
	h.settled(t)
	again, err := os.ReadFile(looksPath(svc))
	require.NoError(t, err)
	require.Equal(t, string(saved), string(again), "a list that changes nothing saves nothing")
}

// A connection that is renamed and renamed back while its name is on its way to the disk is on file under the name it has.
func TestANameThatChangesWhileItIsSavedIsSavedAgain(t *testing.T) {
	named := func(name string) types.Connection { return sourceConnection("a", name, "", "https://a", nil) }
	h := startLooksHost(t, appstate.NewTestService(t), t.TempDir(), named("payments-prod"))
	h.settled(t)
	looks := h.ctrl.identities.looks
	write, begun, release := looks.write, make(chan struct{}), make(chan struct{})
	var once sync.Once
	looks.write = func(root *appstate.ScopedRoot, name string, data []byte, cancelled func() bool) (bool, error) {
		once.Do(func() { close(begun); <-release })
		return write(root, name, data, cancelled)
	}
	h.source.set(named("dev"))
	h.load(t)
	<-begun
	h.source.set(named("payments-prod"))
	h.load(t)
	close(release)
	h.settled(t)
	require.Equal(t, "payments-prod", h.kept("a").Name)
	require.Empty(t, looks.proposed[namesPlugin])
}

// A connection that its plugin does not list, or not yet, is under the person's rules as when it was listed.
func TestARuleColorsAConnectionThatIsNotListed(t *testing.T) {
	svc := appstate.NewTestService(t)
	h := startLooksHost(t, svc, t.TempDir(), callable("ml-stg", "dev")...)
	h.settled(t)
	rules := `{"version":2,"revision":1,"rules":[{"id":"user/stg","target":{"connection":{"plugin":"` + namesPlugin + `"}},"when":[{"field":"name","op":"eq","value":"ml-stg"}],"style":{"tone":"red"}}]}`
	h.engine.ApplySettings(rules, "", false)
	listed, dev := toldLook(h.engine, "ml-stg"), toldLook(h.engine, "dev")
	require.Equal(t, visuals.ToneRed, listed.Tone)
	h.source.set(callable("dev")...)
	h.load(t)
	require.Equal(t, listed, toldLook(h.engine, "ml-stg"), "not listed any more")

	next, _ := newLastKnownController(t, svc)
	engine := derived.NewEngine(derived.Options{})
	next.SetDerived(engine)
	t.Cleanup(next.visualDemand.stop)
	engine.ApplySettings(rules, "", false)
	require.NoError(t, KeepConnectionPictures(next, svc.Plugins()))
	require.Equal(t, listed, toldLook(engine, "ml-stg"), "at the next start")
	require.Equal(t, dev, toldLook(engine, "dev"))
}
