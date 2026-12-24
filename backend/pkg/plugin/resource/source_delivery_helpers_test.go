package resource

import (
	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/viewdata"
)

// testViewWindows is the windows of a test host that is not under test for its delivery: every owner has one, and what it is told is given to the emitter one event at a time, under
// the id of the view that made it, as the events of a view were emitted when each had a topic of its own. A test that reads a view's events reads them there, and is not made to
// know where a batch begins and ends. The delivery tells at once, with no interval, so that an event is where a test looks for it when the view's worker has made it.
//
// The delivery itself, batches and windows included, is tested in backend/pkg/viewdata (delivery_test.go) with windows of its own.
type testViewWindows struct{ emitter EventEmitter }

func (w testViewWindows) WindowOf(string) (application.Window, error) {
	return &testViewWindow{Window: nil, emitter: w.emitter}, nil
}

type testViewWindow struct {
	application.Window
	emitter EventEmitter
}

func (w *testViewWindow) DispatchWailsEvent(event *application.CustomEvent) {
	batch, _ := event.Data.(viewdata.Batch)
	for _, view := range batch.Events {
		w.emitter.Emit(view.ViewID, view)
	}
}

// tellViewsTo makes the coordinator tell the events of its views to the emitter, as testViewWindows says. A window of it has no budget to keep to: what a test of a view makes of a
// snapshot is told as it is made. The budget is tested in backend/pkg/viewdata (budget_test.go).
func tellViewsTo(sc *sourceCoordinator, emitter EventEmitter) {
	sc.delivery = viewdata.NewDelivery(sc.resyncOwner, sc.announceOwner, viewdata.WithInterval(0), viewdata.WithBudget(1<<32, 1<<32))
	sc.delivery.SetWindows(testViewWindows{emitter: emitter})
}
