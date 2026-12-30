package resource

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protowire"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/organization"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/union"
	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// unionRig is a host with a plugin of several connections, and the lists that windows read over them.
type unionRig struct {
	*audienceRig
	arm     *UnionArm
	folders *unionFolders
	// streams are the open streams, by connection.
	streams map[string]scriptedSourceOpen
}

// unionFolders has one folder.
type unionFolders struct {
	in   []organization.Pinned
	told []func(organization.Version)
	left int
	// slow holds up the next answer, which is of what was asked.
	slow chan struct{}
}

func (f *unionFolders) Pin(_ context.Context, selection organization.Selection) (organization.PinnedSet, error) {
	var set organization.PinnedSet
	if slow := f.slow; slow != nil {
		f.slow = nil
		<-slow
	}
	if selection.Folder == "" {
		for _, key := range selection.Keys {
			set.In = append(set.In, organization.Pinned{Key: key, Name: "the " + key.Connection})
		}
		return set, nil
	}
	if f.in == nil {
		return set, organization.ErrNoFolder
	}
	set.Name, set.In = "Shop", f.in
	return set, nil
}

func (f *unionFolders) Subscribe(told func(organization.Version)) func() {
	f.told = append(f.told, told)
	return func() { f.left++ }
}

func (f *unionFolders) holds(connections ...string) {
	f.in = nil
	for _, connection := range connections {
		plugin, name, named := strings.Cut(connection, "/")
		if !named {
			plugin, name = "p1", connection
		}
		f.in = append(f.in, organization.Pinned{Key: organization.AddressKey{Plugin: plugin, Connection: name}, Name: name})
	}
	for _, told := range f.told {
		told(organization.Version{})
	}
}

func newUnionRig(t *testing.T, connections ...string) *unionRig {
	t.Helper()
	r := &unionRig{audienceRig: newAudienceRig(t, nil), folders: &unionFolders{}, streams: map[string]scriptedSourceOpen{}}
	r.arm = NewUnionArm(r.ctrl, r.folders)
	r.ctrl.pluginsMu.Lock()
	state := r.ctrl.plugins["p1"]
	state.sourceEpoch, state.borrowableStarts = map[string]uint64{}, map[string]uint64{}
	r.ctrl.pluginsMu.Unlock()
	r.ctrl.connsMu.Lock()
	for _, connection := range append(connections, "conn-1") {
		r.ctrl.connections["p1"] = append(r.ctrl.connections["p1"], types.Connection{ID: connection, Name: connection})
	}
	r.ctrl.connsMu.Unlock()
	for _, connection := range connections {
		r.connect(connection)
	}
	return r
}

// connect has the host take a connection to be running.
func (r *unionRig) connect(connection string) {
	r.ctrl.pluginsMu.Lock()
	state := r.ctrl.plugins["p1"]
	state.borrowableStarts[connection] = state.sourceEpoch[connection]
	r.ctrl.pluginsMu.Unlock()
	r.ctrl.connectionsChanged()
}

func unionSettle() {
	synctest.Wait()
	time.Sleep(2 * unionInterval)
	synctest.Wait()
}

// streamed takes the streams that were opened, and answers which connections they are of.
func (r *unionRig) streamed() []string {
	unionSettle()
	opens, _ := r.provider.drain()
	var of []string
	for _, open := range opens {
		connection := open.request.Target.Route.Connection
		r.streams[connection] = open
		of = append(of, connection)
	}
	slices.Sort(of)
	return of
}

func unionReads() viewdata.Reader {
	return viewdata.Reader{Projection: viewdata.Projection{Fields: []string{"/metadata/name"}}}
}

func (r *unionRig) list(ctx context.Context, t *testing.T, binding viewdata.UnionBinding) viewdata.Opened {
	t.Helper()
	opened, err := r.arm.Open(ctx, binding, unionReads())
	require.NoError(t, err)
	require.NoError(t, r.arm.Sync(ctx, opened.ViewID))
	return opened
}

func of(connections ...string) viewdata.UnionBinding {
	return viewdata.UnionBinding{Plugin: "p1", Type: "native::Pod", Representation: canonicalTestRepresentation().ID, Connections: connections}
}

func inFolder(key string) viewdata.UnionBinding {
	b := of()
	b.Folder = key
	return b
}

// members is what the window was told last.
func (r *unionRig) members(t *testing.T, list viewdata.Opened) []viewdata.UnionMember {
	t.Helper()
	return r.union(t, list).Members
}

func (r *unionRig) union(t *testing.T, list viewdata.Opened) *viewdata.UnionPayload {
	t.Helper()
	unionSettle()
	events := r.events.EventsWithKey(list.ViewID)
	require.NotEmpty(t, events)
	event := requireSourceViewEvent(t, events[len(events)-1])
	require.NotNil(t, event.Union)
	return event.Union
}

// says is how the connections stand, with the rows that the window holds of each. It syncs each view that it is told of the first time, as a window does.
func (r *unionRig) says(ctx context.Context, t *testing.T, list viewdata.Opened, synced map[string]bool) string {
	t.Helper()
	for _, member := range r.members(t, list) {
		if member.View != nil && !synced[member.View.ViewID] {
			synced[member.View.ViewID] = true
			require.NoError(t, r.ctrl.syncView(ctx, "p1", member.View.ViewID))
		}
	}
	var out []string
	for _, member := range r.members(t, list) {
		text := member.Connection + ":" + string(member.State)
		if member.View != nil {
			text += "[" + strings.Join(r.rows(t, *member.View), ",") + "]" + strconv.Itoa(member.Rows)
		}
		out = append(out, text)
	}
	return strings.Join(out, " ")
}

func TestAListReadsItsConnectionsApartAndKeepsThoseThatStay(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a", "b", "c")
		_, window := r.window(t)
		list, synced := r.list(window, t, of("a", "b")), map[string]bool{}
		require.Equal(t, []string{"a", "b"}, r.streamed())
		snapshot(r.streams["a"], "web", "api")
		assert.Equal(t, "a:ready[api,web]2 b:reading[]0", r.says(window, t, list, synced), "one that is slow holds up no other")
		snapshot(r.streams["b"], "web")
		assert.Equal(t, "a:ready[api,web]2 b:ready[web]1", r.says(window, t, list, synced))
		assert.Equal(t, "the a", r.members(t, list)[0].Name)

		before := len(r.events.EventsWithKey(r.members(t, list)[0].View.ViewID))
		require.NoError(t, r.arm.Change(window, list.ViewID, of("a", "c")))
		assert.Equal(t, []string{"c"}, r.streamed(), "the one that stays is not read again")
		snapshot(r.streams["c"], "db")
		assert.Equal(t, "a:ready[api,web]2 c:ready[db]1", r.says(window, t, list, synced))
		assert.Len(t, r.events.EventsWithKey(r.members(t, list)[0].View.ViewID), before, "and the window is told nothing again of it")

		require.NoError(t, r.arm.Close(window, list.ViewID))
		synctest.Wait()
		assert.Empty(t, r.ctrl.sources.views, "nothing is held for a list that is closed")
		assert.Empty(t, r.ctrl.sources.interests)
	})
}

func TestTheKeyOfARowIsOfItsConnectionAndItsObject(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a", "b")
		_, window := r.window(t)
		keys := func() map[string]string {
			list, synced := r.list(window, t, of("a", "b")), map[string]bool{}
			for _, connection := range r.streamed() {
				snapshot(r.streams[connection], "web")
			}
			require.Equal(t, "a:ready[web]1 b:ready[web]1", r.says(window, t, list, synced))
			out := map[string]string{}
			for _, member := range r.members(t, list) {
				for _, told := range r.events.EventsWithKey(member.View.ViewID) {
					if event := requireSourceViewEvent(t, told); len(event.Records) != 0 {
						out[member.Connection] = event.Records[0].Key
					}
				}
			}
			require.NoError(t, r.arm.Close(window, list.ViewID))
			synctest.Wait()
			return out
		}
		first := keys()
		assert.NotEqual(t, first["a"], first["b"], "two objects of one name")
		r.ctrl.sources.closeIdle("p1", "")
		assert.Equal(t, first, keys(), "the same after they were read again")
	})
}

func TestRowsGoWithTheAccessAndStayWhenNothingAnswers(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a", "b")
		_, window := r.window(t)
		list, synced := r.list(window, t, of("a", "b")), map[string]bool{}
		r.streamed()
		snapshot(r.streams["a"], "web")
		snapshot(r.streams["b"], "web")
		require.Equal(t, "a:ready[web]1 b:ready[web]1", r.says(window, t, list, synced))

		r.ctrl.sources.connectionHeard("p1", "a", false, true, false)
		assert.Equal(t, "a:stale[web]1 b:ready[web]1", r.says(window, t, list, synced))
		assert.False(t, r.members(t, list)[0].Since.IsZero())
		r.ctrl.sources.connectionHeard("p1", "a", true, false, false)
		assert.Equal(t, "a:ready[web]1 b:ready[web]1", r.says(window, t, list, synced))

		session := r.ctrl.sources.views[r.members(t, list)[0].View.ViewID].session
		session.receiveError(session.generation, resourcev2.NewError("FORBIDDEN", "no"))
		assert.Equal(t, "a:accessLost b:ready[web]1", r.says(window, t, list, synced))

		// A person disconnects the other one.
		r.ctrl.HoldConnection("p1", "b")
		assert.Equal(t, "a:accessLost b:notConnected", r.says(window, t, list, synced))
		assert.Empty(t, r.streamed(), "and nothing connects or reads it")
		require.NoError(t, r.arm.Refresh(window, list.ViewID))
		assert.Equal(t, []string{"a"}, r.streamed(), "a person asks: only the one that is connected is tried")
	})
}

func TestAListSaysWhyAConnectionGivesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a", "sso", "out", "lost")
		r.ctrl.connsMu.Lock()
		r.ctrl.startFailures = map[string]map[string]*apperror.AppError{"p1": {"sso": {Code: "UNAUTHORIZED"}, "out": {Code: "INTERNAL"}}}
		r.ctrl.connsMu.Unlock()
		r.ctrl.pluginsMu.Lock()
		delete(r.ctrl.plugins["p1"].borrowableStarts, "sso")
		delete(r.ctrl.plugins["p1"].borrowableStarts, "out")
		r.ctrl.pluginsMu.Unlock()
		r.ctrl.health.entries = map[healthKey]*healthEntry{{"p1", "lost"}: {lost: &apperror.AppError{Code: "UNAUTHORIZED"}}}
		_, window := r.window(t)
		list := r.list(window, t, of("a", "sso", "out", "lost", "gone"))
		assert.Equal(t, []string{"a"}, r.streamed())
		assert.Equal(t, "a:reading[]0 sso:needsSignIn out:notConnected lost:accessLost gone:removed", r.says(window, t, list, map[string]bool{}))
		r.connect("sso")
		assert.Equal(t, []string{"sso"}, r.streamed(), "it is read once somebody has connected it")
	})
}

// A cluster that was restored from a copy of another has its identity and can have its address and its authority: nothing is hidden for that, and a person is told.
func TestTwoConnectionsThatMayBeOneSystemAreBothRead(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a", "again", "moved", "silent", "silent2")
		identity := func(id string) []resourcev2.EnvironmentIdentity {
			return []resourcev2.EnvironmentIdentity{{Scheme: "uid", ID: id, Strength: resourcev2.EnvironmentStrong, Exclusive: true}}
		}
		says := map[string][]resourcev2.EnvironmentIdentity{"a": identity("1"), "again": identity("1"), "moved": identity("1")}
		r.ctrl.noteTargets("p1", nil, []types.Connection{{ID: "a", Target: "x"}, {ID: "again", Target: "x"}, {ID: "moved", Target: "y"}, {ID: "silent", Target: "x"}, {ID: "silent2", Target: "x"}})
		plain := r.provider.CatalogFunc
		r.provider.setCatalog(func(ctx context.Context, request resourcev2.CatalogRequest) (resourcev2.Catalog, error) {
			catalog, err := plain(ctx, request)
			catalog.Types[0].Environment = says[request.Route.Connection]
			return catalog, err
		})
		_, window := r.window(t)
		list, synced := r.list(window, t, of("a", "again", "moved", "silent", "silent2")), map[string]bool{}
		for _, connection := range r.streamed() {
			snapshot(r.streams[connection], "web")
		}
		assert.Equal(t, "a:ready[web]1 again:ready[web]1 moved:ready[web]1 silent:ready[web]1 silent2:ready[web]1", r.says(window, t, list, synced))
		hints := map[string]string{}
		for _, member := range r.members(t, list) {
			if member.MaySameAs != "" {
				hints[member.Connection] = member.MaySameAs
			}
		}
		assert.Equal(t, map[string]string{"again": "a"}, hints)
	})
}

func TestAConnectionThatHasNoRoomIsNotReadToItsEnd(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a", "b")
		r.arm.maxRows = 2
		_, window := r.window(t)
		list, synced := r.list(window, t, of("a", "b")), map[string]bool{}
		r.streamed()
		snapshot(r.streams["a"], "web")
		stream := r.streams["b"]
		sourceSend(stream.stream, resourcev2.SourceFrame{Snapshot: &resourcev2.SourceSnapshot{Observations: observationsOf(stream.request.Target, "one", "two")}})
		assert.Equal(t, "a:ready[web]1 b:tooLarge", r.says(window, t, list, synced))
		assert.Len(t, r.ctrl.sources.sessions, 1, "what was read of it is let go")
	})
}

func TestAListFollowsItsFolder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a", "b")
		_, window := r.window(t)
		r.folders.holds("a", "aws/prod")
		list, synced := r.list(window, t, inFolder("g")), map[string]bool{}
		r.streamed()
		snapshot(r.streams["a"], "web")
		assert.Equal(t, "a:ready[web]1", r.says(window, t, list, synced))
		r.folders.holds("a", "b")
		assert.Equal(t, []string{"b"}, r.streamed())
		assert.Equal(t, "a:ready[web]1 b:reading[]0", r.says(window, t, list, synced))
		r.folders.holds()
		assert.Equal(t, "a:ready[web]1 b:reading[]0", r.says(window, t, list, synced), "a folder that is gone leaves the list as it was")
		require.NoError(t, r.arm.Change(window, list.ViewID, inFolder("g")), "also when a person tries again")
		assert.Equal(t, "a:ready[web]1 b:reading[]0", r.says(window, t, list, synced))
		assert.True(t, r.union(t, list).FolderGone)
		other := inFolder("other")
		assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(r.arm.Change(window, list.ViewID, other)), "another one that is not there is no reason to lose the list")
		assert.Equal(t, "a:ready[web]1 b:reading[]0", r.says(window, t, list, synced))
		r.folders.holds("a")
		assert.Equal(t, "a:ready[web]1", r.says(window, t, list, synced), "it is there again")
		assert.False(t, r.union(t, list).FolderGone)
		r.folders.holds()
		_, err := r.arm.Open(window, inFolder("gone"), unionReads())
		assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(err))
	})
}

func TestAListOfAFolderWithoutClustersSaysSoAtOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a")
		_, window := r.window(t)
		r.folders.holds("aws/prod")
		list := r.list(window, t, inFolder("g"))
		assert.Empty(t, r.members(t, list))
		assert.Len(t, r.union(t, list).Others, 1)
		events := r.events.EventsWithKey(list.ViewID)
		assert.Equal(t, viewdata.PhaseReady, requireSourceViewEvent(t, events[len(events)-1]).State.Phase)
	})
}

func TestAnOldAnswerOfTheFoldersDoesNotUndoAChange(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a", "b", "c")
		_, window := r.window(t)
		list := r.list(window, t, of("a", "b"))
		r.streamed()
		slow := make(chan struct{})
		r.folders.slow = slow
		r.folders.told[0](organization.Version{})
		unionSettle()
		require.NoError(t, r.arm.Change(window, list.ViewID, of("a", "c")))
		close(slow)
		var names []string
		for _, member := range r.members(t, list) {
			names = append(names, member.Connection)
		}
		assert.Equal(t, []string{"a", "c"}, names)
	})
}

func TestAListThatOutgrowsAConnectionSaysWhy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a")
		_, window := r.window(t)
		list, synced := r.list(window, t, of("a")), map[string]bool{}
		r.streamed()
		snapshot(r.streams["a"], "web")
		require.Equal(t, "a:ready[web]1", r.says(window, t, list, synced))
		session := r.ctrl.sources.views[r.members(t, list)[0].View.ViewID].session
		session.receiveError(session.generation, resourcev2.NewError("RESOURCE_LIMIT", "no"))
		assert.Equal(t, "a:stale[web]1", r.says(window, t, list, synced))
		assert.Equal(t, "RESOURCE_LIMIT", r.members(t, list)[0].Code)
	})
}

func TestAListThatIsRefusedLeavesNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a")
		_, window := r.window(t)
		for range viewdata.MaxWindowViews {
			_, err := r.arm.Open(window, of("a"), unionReads())
			require.NoError(t, err)
		}
		_, err := r.arm.Open(window, of("a"), unionReads())
		require.Error(t, err)
		assert.Equal(t, 1, r.folders.left)
	})
}

func TestAListIsItsWindowsAlone(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a")
		scope, window := r.window(t)
		_, other := r.window(t)
		list := r.list(window, t, of("a"))
		for _, call := range []func() error{
			func() error { return r.arm.Sync(other, list.ViewID) }, func() error { return r.arm.Refresh(other, list.ViewID) },
			func() error { return r.arm.Visible(other, list.ViewID, false) }, func() error { return r.arm.Change(other, list.ViewID, of("a")) },
		} {
			assert.Equal(t, "NOT_FOUND", resourcev2.ErrorCode(call()))
		}
		require.NoError(t, r.arm.Close(other, list.ViewID))
		assert.Len(t, r.arm.views, 1)
		_, err := r.arm.Open(window, of("a"), viewdata.Reader{})
		assert.Equal(t, "INVALID_REQUEST", resourcev2.ErrorCode(err), "a page says what it reads")

		require.NoError(t, r.arm.Visible(window, list.ViewID, false))
		time.Sleep(viewdata.HiddenPause)
		synctest.Wait()
		assert.Empty(t, r.arm.views)
		assert.Empty(t, r.ctrl.sources.interests)

		again := r.list(window, t, of("a"))
		r.ctrl.EndSourcePage(scope.Principal().Owner())
		unionSettle()
		assert.Empty(t, r.arm.views, again)
		assert.Empty(t, r.ctrl.sources.interests)
	})
}

// A type that holds credentials is told without a value, whatever the page asks for. Its schema, which says what else is one, is read before its first row; until the host has it, every text is one.
func TestAListTellsNoValueOfATypeThatHoldsCredentials(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		f := newPresentationFixture(t, map[string]string{"widgets": closedDocument}, presentedType("widgets", nil))
		arm, route := NewUnionArm(f.ctrl, nil), resourcev2.AccessRoute{Connection: "conn-1"}
		f.catalog(t)
		member := &unionMember{sensitive: true}
		item := &queuedSourceViewEvent{
			projection: viewdata.Projection{Fields: []string{"/spec/httpTokens", "/spec/tokenOutside"}}, member: member, target: resourcev2.ReadTarget{Route: route, Type: "widgets"},
		}
		covered := func() []string {
			body := closedBody()
			return item.coversOf(f.ctrl, "p1").of(&body)
		}
		assert.ElementsMatch(t, []string{"/spec/httpTokens", "/spec/tokenOutside"}, covered())
		f.failure = resourcev2.NewError("UNAVAILABLE", "no")
		arm.judge(testInvocationContext(), "p1", route, "widgets")
		assert.Len(t, covered(), 2, "a schema that cannot be read shows nothing")
		f.failure = nil
		arm.judge(testInvocationContext(), "p1", route, "widgets")
		assert.Equal(t, []string{"/spec/tokenOutside"}, covered())
		item.member = &unionMember{}
		assert.Nil(t, item.coversOf(f.ctrl, "p1"), "any other type is told as its page asks")
	})
}

func TestAListSaysOfAConnectionThatItsRowsCannotBeTold(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a", "b")
		_, window := r.window(t)
		list, synced := r.list(window, t, of("a", "b")), map[string]bool{}
		r.streamed()
		snapshot(r.streams["a"], "web", "api")
		snapshot(r.streams["b"], "web")
		require.Equal(t, "a:ready[api,web]2 b:ready[web]1", r.says(window, t, list, synced))
		view := r.ctrl.sources.views[r.members(t, list)[0].View.ViewID]
		view.mu.Lock()
		view.failSnapshotLocked("Source view snapshot exceeds host limits.", scopeCodeResourceLimit)
		view.mu.Unlock()
		assert.Equal(t, "a:tooLarge b:ready[web]1", r.says(window, t, list, synced))
		assert.Equal(t, "RESOURCE_LIMIT", r.members(t, list)[0].Code)
		events := r.events.EventsWithKey(list.ViewID)
		assert.Equal(t, viewdata.CoveragePartial, requireSourceViewEvent(t, events[len(events)-1]).State.Coverage)

		require.NoError(t, r.arm.Change(window, list.ViewID, of("a", "b")))
		r.streamed()
		assert.Equal(t, "a:ready[api,web]2 b:ready[web]1", r.says(window, t, list, synced), "a person can have it tried again")
	})
}

func TestAListSaysOfAConnectionThatARowCannotBeRead(t *testing.T) {
	field := func(tag uint64, data []byte) []byte {
		return protowire.AppendBytes(protowire.AppendVarint(nil, tag), data)
	}
	object := func(key string, value []byte) []byte {
		return field(packedMapTag, field(packedChildTag, append(field(packedKeyTag, []byte(key)), field(packedEntryTag, value)...)))
	}
	for name, broken := range map[string][]byte{
		"when it is measured": []byte("{"),
		"when it is told":     object("metadata", object("name", field(packedStringTag, []byte{0xff}))),
	} {
		t.Run(name, func(t *testing.T) { rowCannotBeRead(t, broken) })
	}
}

func rowCannotBeRead(t *testing.T, broken []byte) {
	t.Helper()
	synctest.Test(t, func(t *testing.T) {
		r := newUnionRig(t, "a", "b")
		_, window := r.window(t)
		list, synced := r.list(window, t, of("a", "b")), map[string]bool{}
		r.streamed()
		snapshot(r.streams["a"], "web")
		snapshot(r.streams["b"], "web")
		session := r.ctrl.sources.views[r.members(t, list)[0].View.ViewID].session
		var whole []byte
		is := func(body []byte) {
			session.mu.Lock()
			defer session.mu.Unlock()
			for key, member := range session.members {
				whole, member.body = member.body, body
				session.members[key] = member
			}
		}
		is(broken)
		assert.Equal(t, "a:failed b:ready[web]1", r.says(window, t, list, synced))
		assert.Equal(t, union.CodeUnreadable, r.members(t, list)[0].Code)
		told := len(r.events.EventsWithKey(list.ViewID))
		time.Sleep(5 * time.Minute)
		unionSettle()
		assert.Len(t, r.events.EventsWithKey(list.ViewID), told, "it does not come and go by itself")

		is(whole)
		require.NoError(t, r.arm.Refresh(window, list.ViewID))
		assert.Equal(t, "a:ready[web]1 b:ready[web]1", r.says(window, t, list, synced), "a person can have it tried again")
	})
}
