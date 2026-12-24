package telemetry

import (
	"math"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/startup"
	"github.com/omniviewdev/omniview/telemetry/gen/go/telemetrykeys"
)

// The page's startup record (plan 04 §2.8), sent once per window by ui-next/telemetry/startup.ts:
//
//	{"kind":"startup","name":"app.startup","timeOriginMs":t,"marks":{"js.main.start":a,"js.first.commit":b,"ui_interactive":c}}
//
// timeOriginMs is the page's performance.timeOrigin as epoch milliseconds (its navigation start);
// each mark is milliseconds after it. ui_interactive is required; the two script marks are not.
const (
	// frontendStartupKind is the record kind of the page's startup marks.
	frontendStartupKind = "startup"
	// pageMarkMainStart, pageMarkFirstCommit and pageMarkUIInteractive name the page's marks.
	pageMarkMainStart     = "js.main.start"
	pageMarkFirstCommit   = "js.first.commit"
	pageMarkUIInteractive = telemetrykeys.StartupPhaseUiInteractive
	// pageMarkNavigationStart names the page's time origin among the app.startup span's events.
	pageMarkNavigationStart = "js.navigation.start"
	// frontendStartupMaxOffset bounds a mark's distance from the page's time origin: a page that
	// takes longer than this to become interactive is not starting up any more.
	frontendStartupMaxOffset = 10 * time.Minute
	// frontendStartupSlack is how far the page's clock may stray from the host's at either end
	// of the launch: the navigation start before the launch's origin, or ui_interactive after now.
	frontendStartupSlack = time.Second
)

// pageStartup is a validated startup record, its marks on the wall clock.
type pageStartup struct {
	navigation  time.Time
	mainStart   time.Time // zero when the page did not send it
	firstCommit time.Time // zero when the page did not send it
	interactive time.Time
}

// startup validates the page's startup record. It is untrusted input: the name must be
// app.startup, it carries no attributes, its time origin must be a plausible recent wall-clock
// time, and its marks must be known, finite, within frontendStartupMaxOffset of the origin and
// in launch order. The record must also lie inside this launch, give or take
// frontendStartupSlack: the navigation start no earlier than the startup join's origin (in.launch,
// when a join runs and has one) and ui_interactive no later than now. The script marks lie
// between the two by launch order, so no instant outside the launch reaches the join. One startup
// record counts per envelope.
func (in *frontendBatch) startup(r *frontendRecord) string {
	if r.Name != telemetrykeys.SpanAppStartup {
		return rejectUndeclared
	}
	if in.pageStartup != nil || len(r.Attrs) > 0 || len(r.Local) > 0 || len(r.Marks) == 0 {
		return rejectRecord
	}
	offsets := map[string]float64{pageMarkMainStart: -1, pageMarkFirstCommit: -1, pageMarkUIInteractive: -1}
	maxOffset := float64(frontendStartupMaxOffset / time.Millisecond)
	for name, ms := range r.Marks {
		if _, known := offsets[name]; !known {
			return rejectRecord
		}
		if !finite(ms) || ms < 0 || ms > maxOffset {
			return rejectTime
		}
		offsets[name] = ms
	}
	mainStart, firstCommit, interactive := offsets[pageMarkMainStart], offsets[pageMarkFirstCommit], offsets[pageMarkUIInteractive]
	if interactive < 0 {
		return rejectRecord
	}
	// Launch order: the script starts, React commits, then the page is interactive.
	if (firstCommit >= 0 && firstCommit > interactive) || (mainStart >= 0 && mainStart > interactive) ||
		(mainStart >= 0 && firstCommit >= 0 && mainStart > firstCommit) {
		return rejectTime
	}
	origin, end, ok := in.window(r.TimeOriginMs, r.TimeOriginMs+interactive)
	if !ok {
		return rejectTime
	}
	if !in.insideLaunch(origin, end) {
		return rejectTime
	}
	at := func(offset float64) time.Time {
		if offset < 0 {
			return time.Time{}
		}
		return time.UnixMicro(int64(math.Round((r.TimeOriginMs + offset) * microsPerMilli)))
	}
	in.pageStartup = &pageStartup{navigation: origin, mainStart: at(mainStart), firstCommit: at(firstCommit), interactive: end}
	return ""
}

// insideLaunch reports whether a page's startup, from its navigation start to ui_interactive,
// lies inside this launch, give or take frontendStartupSlack: it starts no earlier than the
// startup join's origin, when there is one, and ends no later than now.
func (in *frontendBatch) insideLaunch(navigation, interactive time.Time) bool {
	if !in.launch.IsZero() && navigation.Before(in.launch.Add(-frontendStartupSlack)) {
		return false
	}
	return !interactive.After(in.now.Add(frontendStartupSlack))
}

// observePageStartup hands the page's marks to this launch's startup join: ui_interactive as
// its phase, the navigation start and the script marks as events of the app.startup span. The
// join keeps only the first of each, so a second window's record, or a reloaded page's, changes
// nothing.
func (s *Service) observePageStartup(p pageStartup) {
	join := s.startupJoin()
	if join == nil {
		return
	}
	join.Note(pageMarkNavigationStart, p.navigation)
	if !p.mainStart.IsZero() {
		join.Note(pageMarkMainStart, p.mainStart)
	}
	if !p.firstCommit.IsZero() {
		join.Note(pageMarkFirstCommit, p.firstCommit)
	}
	join.Observe(startup.UIInteractive, p.interactive)
}
