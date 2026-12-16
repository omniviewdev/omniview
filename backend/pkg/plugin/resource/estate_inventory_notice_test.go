package resource

import (
	"context"
	"slices"
	"strconv"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/stretchr/testify/require"
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// noticeWindows is the windows of a test of the estate inventory's notices. Every owner has one, but the owners it was made without ("gone": the realm has none for them) and the owners
// that are pages of a browser (which are told as Wails tells a page). Each window records what it is told.
type noticeWindows struct {
	mu    sync.Mutex
	gone  map[string]struct{}
	pages map[string]struct{}
	told  map[string][]*application.CustomEvent
}

func newNoticeWindows(gone []string, pages []string) *noticeWindows {
	w := &noticeWindows{gone: make(map[string]struct{}), pages: make(map[string]struct{}), told: make(map[string][]*application.CustomEvent)}
	for _, owner := range gone {
		w.gone[owner] = struct{}{}
	}
	for _, owner := range pages {
		w.pages[owner] = struct{}{}
	}
	return w
}

func (w *noticeWindows) WindowOf(owner string) (application.Window, error) {
	if _, gone := w.gone[owner]; gone {
		return nil, invocation.ErrWindowUnavailable
	}
	if _, page := w.pages[owner]; page {
		return &noticePage{noticeWindow: noticeWindow{Window: nil, windows: w, owner: owner}}, nil
	}
	return &noticeWindow{Window: nil, windows: w, owner: owner}, nil
}

func (w *noticeWindows) record(owner string, event *application.CustomEvent) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.told[owner] = append(w.told[owner], event)
}

// events are what the window of the owner was told, in order.
func (w *noticeWindows) events(owner string) []*application.CustomEvent {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.Clone(w.told[owner])
}

type noticeWindow struct {
	application.Window
	windows *noticeWindows
	owner   string
}

func (w *noticeWindow) DispatchWailsEvent(event *application.CustomEvent) {
	w.windows.record(w.owner, event)
}

// noticePage is the page of a browser: it has a client, and Wails sends what it emits to every page.
type noticePage struct{ noticeWindow }

func (p *noticePage) ClientID() string { return p.owner }

func (p *noticePage) EmitEvent(name string, data ...any) bool {
	var event application.CustomEvent
	event.Name = name
	if len(data) == 1 {
		event.Data = data[0]
	}
	p.windows.record(p.owner, &event)
	return true
}

// requireBareEvents says that the window of the owner was told n events of the inventory, and that none of them carries anything.
func requireBareEvents(t *testing.T, windows *noticeWindows, owner string, n int) {
	t.Helper()
	events := windows.events(owner)
	require.Len(t, events, n)
	for _, event := range events {
		require.Equal(t, EventEstateInventoryChanged, event.Name)
		require.Nil(t, event.Data)
		require.Empty(t, event.Sender)
	}
}

// settleNotices lets the time of the test pass by d, and every timer and goroutine that it wakes finish.
func settleNotices(d time.Duration) {
	time.Sleep(d)
	synctest.Wait()
}

func TestEstateInventoryNoticesTellAWindowOnceForABurstAndNothingWhenIdle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		windows := newNoticeWindows(nil, nil)
		var notices estateInventoryNotices
		notices.setWindows(windows)
		defer notices.close()

		settleNotices(24 * time.Hour)
		requireBareEvents(t, windows, "one", 0)

		for range 3 {
			notices.changed("one")
			time.Sleep(time.Millisecond)
		}
		settleNotices(estateInventoryNoticeInterval - 4*time.Millisecond)
		requireBareEvents(t, windows, "one", 0)
		settleNotices(time.Millisecond)
		requireBareEvents(t, windows, "one", 1)

		settleNotices(24 * time.Hour)
		requireBareEvents(t, windows, "one", 1)

		notices.changed("one")
		settleNotices(estateInventoryNoticeInterval)
		requireBareEvents(t, windows, "one", 2)
	})
}

func TestEstateInventoryNoticesTellTheWindowOfTheOwnerAndNoOther(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		windows := newNoticeWindows([]string{"gone"}, []string{"page"})
		var notices estateInventoryNotices
		notices.setWindows(windows)
		defer notices.close()

		for _, owner := range []string{"one", "two", "gone", "page"} {
			notices.changed(owner)
		}
		settleNotices(estateInventoryNoticeInterval)
		requireBareEvents(t, windows, "one", 1)
		requireBareEvents(t, windows, "two", 1)
		requireBareEvents(t, windows, "gone", 0)
		requireBareEvents(t, windows, "page", 1)
		requireBareEvents(t, windows, "bystander", 0)
	})
}

func TestEstateInventoryNoticesTellNothingOnceClosedOrWithoutWindows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		windows := newNoticeWindows(nil, nil)
		var unattached estateInventoryNotices
		unattached.changed("one")
		var notices estateInventoryNotices
		notices.setWindows(windows)
		notices.changed("one")
		notices.close()
		notices.changed("two")
		settleNotices(estateInventoryNoticeInterval)
		requireBareEvents(t, windows, "one", 0)
		requireBareEvents(t, windows, "two", 0)
		require.Empty(t, unattached.waiting)
	})
}

func TestEstateInventoryTellsTheWindowOnceForABurstOfListingsAndOnceMoreWhenEntriesGo(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, _, provider, target := sourceTestFixture(t)
		allowTestDelete(t, ctrl)
		windows := newNoticeWindows(nil, nil)
		ctrl.SetViewWindows(windows)
		window := invocation.NewScope(invocation.KindWindow)
		owner := window.Principal().Owner()
		bystander := invocation.NewScope(invocation.KindWindow).Principal().Owner()
		run := inventoryProofStart(t, ctrl, window, target, 1)
		defer run.Close()

		records := []resourcev2.Record{
			sourceTestRecord(target.Target, "cart-1", "one"),
			sourceTestRecord(target.Target, "cart-2", "two"),
			sourceTestRecord(target.Target, "cart-3", "three"),
		}
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			index := 0
			if req.Cursor != nil {
				index, _ = strconv.Atoi(*req.Cursor)
			}
			page := observedEvidencePage(records[index])
			if index+1 < len(records) {
				page.NextCursor = new(strconv.Itoa(index + 1))
			}
			return page, nil
		}
		provider.MutateFunc = func(context.Context, resourcev2.MutationRequest) (resourcev2.Record, error) {
			return records[0], nil
		}

		// Three listings land together: the window is told once, when the interval ends.
		var cursor *string
		for range records {
			page, _ := inventoryProofRead(t, run, ctrl, window, target, cursor)
			cursor = page.NextCursor
		}
		require.Nil(t, cursor)
		requireBareEvents(t, windows, owner, 0)
		settleNotices(estateInventoryNoticeInterval)
		requireBareEvents(t, windows, owner, 1)

		// A removal of the window's own is told, and a listing that landed for no other window tells no other.
		_, err := ctrl.Mutate(window.Context(t.Context()), "p1", resourcev2.MutationRequest{
			Route: target.Target.Route, Reference: records[0].Reference, Operation: "delete", Input: resourcev2.Value{Kind: "null"},
		})
		require.NoError(t, err)
		settleNotices(estateInventoryNoticeInterval)
		requireBareEvents(t, windows, owner, 2)

		// The entries of a connection go.
		ctrl.searchObservations.dropRoute("p1", target.Target.Route.Connection)
		settleNotices(estateInventoryNoticeInterval)
		requireBareEvents(t, windows, owner, 3)

		// Nothing changes, whatever the time.
		settleNotices(24 * time.Hour)
		requireBareEvents(t, windows, owner, 3)
		requireBareEvents(t, windows, bystander, 0)
	})
}

func TestEstateInventoryTellsTheWindowThatAttachedWhenItsListingsLandAndItsConnectionStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctrl, provider := estateTestProvider(t, "a")
		estateTestStart(t, ctrl, "a")
		windows := newNoticeWindows(nil, nil)
		ctrl.SetViewWindows(windows)
		provider.EnumerateFunc = func(_ context.Context, req resourcev2.EnumerateRequest) (resourcev2.SourcePage, error) {
			if req.Cursor == nil {
				return estateTestPage(req, "a-1", new("second")), nil
			}
			if *req.Cursor == "second" {
				return estateTestPage(req, "a-2", new("third")), nil
			}
			return estateTestPage(req, "a-3", nil), nil
		}
		attached := invocation.NewScope(invocation.KindWindow)
		bystander := invocation.NewScope(invocation.KindWindow).Principal().Owner()
		inv := ctrl.ConfigureEstateInventory(estateTestPolicy(estateTestRule()))
		defer inv.Close()
		_, err := inv.Attach(attached.Context(t.Context()))
		require.NoError(t, err)
		estateTestReport(t, inv, func(r EstateInventoryReport) bool { return r.Exhausted == 1 && r.Pending+r.Running == 0 })
		require.EqualValues(t, 3, inv.Report().Pages)
		settleNotices(estateInventoryNoticeInterval)
		requireBareEvents(t, windows, attached.Principal().Owner(), 1)

		// Until the next scan the inventory is idle, and tells nothing, whatever the time.
		settleNotices(estateInventoryRefresh - time.Second)
		requireBareEvents(t, windows, attached.Principal().Owner(), 1)

		_, err = ctrl.StopConnection(testInvocationContext(), estateTestPlugin, "a")
		require.NoError(t, err)
		settleNotices(estateInventoryNoticeInterval)
		requireBareEvents(t, windows, attached.Principal().Owner(), 2)
		requireBareEvents(t, windows, bystander, 0)
	})
}
