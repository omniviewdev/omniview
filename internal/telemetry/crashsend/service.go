package crashsend

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/crashcapture"
	"github.com/omniviewdev/omniview/internal/telemetry/hub/identity"
	"github.com/omniviewdev/omniview/internal/telemetry/sent"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/privacy"
)

// Client limits (plans/05 section 2.5).
const (
	// UploadSpacing is the least time between two uploads.
	UploadSpacing = time.Hour
	// MaxUploadsPerDay is the most uploads in any 24 hours.
	MaxUploadsPerDay = 5
	// CoalesceWindow is the time in which one fingerprint is sent once; later crashes with it are counted.
	CoalesceWindow = 24 * time.Hour
	// LoopCrashes crashes, each within LoopUptime of its start and all within LoopSpan, make a crash loop.
	LoopCrashes = 3
	LoopUptime  = 10 * time.Minute
	LoopSpan    = time.Hour
	// tokenMargin: a token that expires within this time is renewed before it is used.
	tokenMargin = time.Hour
)

// Identity is the part of the identity store the upload needs: the install id and its gateway token.
type Identity interface {
	InstallID() (string, error)
	Token() (string, time.Time)
	SetToken(token string, expiresAt time.Time) error
	SetLevel(l privacy.Level, src identity.LevelSource) (bool, error)
}

// Settings is what the person and the machine have chosen, read each time it is needed.
type Settings struct {
	// Level is the effective level.
	Level privacy.Level
	// Source is what decided Level.
	Source identity.LevelSource
	// AutoSend is telemetry.crash_auto_send.
	AutoSend bool
	// Never is the machine policy's crashAutoSend never: nothing is uploaded and the notice has no Send button.
	Never bool
}

// Options configures [New].
type Options struct {
	// CrashDir is the host's crash directory (<state>/telemetry/crashes).
	CrashDir string
	// Dir is the telemetry directory (<state>/telemetry), where the limit state and the safe-start flag live.
	Dir string
	// Session is this launch's session id, whose own files are not collected.
	Session string
	// Gateway is the ingest gateway's base address. Empty, or not an http(s) address: nothing is uploaded.
	Gateway string
	// Client sends the requests. Nil takes a client with a 20 s timeout.
	Client   *http.Client
	Identity Identity
	Settings func() Settings
	// Ledger returns the sent ledger every uploaded body is copied to; nil, or a nil answer, records nothing.
	Ledger func() *sent.Ledger
	// WebView is the omniview.webview.engine value of this machine.
	WebView string
	// Now is the clock. Nil takes time.Now.
	Now func() time.Time
	// Collect lists the reports of earlier sessions. Nil takes [crashcapture.Collect].
	Collect func(dir, currentSession string) ([]*crash.Report, error)
	// Remove deletes the files of one report. Nil takes [crash.Remove].
	Remove func(dir, id string) error
}

// Service runs the next-start crash flow of one host.
type Service struct {
	opts Options
	gw   *gateway
	st   *stateFile
	now  func() time.Time

	// flushMu orders uploads: the start-up flush and a Send from the notice may meet.
	flushMu sync.Mutex

	noticeMu sync.Mutex
	notice   Notice
	notify   atomic.Pointer[func(Notice)]
}

// New builds a Service. It reads the limit state; it does nothing else until [Service.Start].
func New(opts Options) *Service {
	s := &Service{
		opts: opts, gw: nil, st: openState(opts.Dir), now: opts.Now, flushMu: sync.Mutex{}, noticeMu: sync.Mutex{},
		notice: noEntry(), notify: atomic.Pointer[func(Notice)]{},
	}
	if s.now == nil {
		s.now = time.Now
	}
	if s.opts.Collect == nil {
		s.opts.Collect = crashcapture.Collect
	}
	if s.opts.Remove == nil {
		s.opts.Remove = crash.Remove
	}
	if gw := newGateway(opts.Gateway, opts.Client); opts.Gateway != "" && gw.valid() {
		s.gw = gw
	}
	return s
}

// noEntry is the notice that says there is none.
func noEntry() Notice { return Notice{Kind: "", Count: 0, IDs: nil} }

// SetNotifier sets who is told a notice when [Service.Start] decides one. Nil tells nobody; [Service.Pending] still answers.
func (s *Service) SetNotifier(fn func(Notice)) {
	if fn == nil {
		s.notify.Store(nil)
		return
	}
	s.notify.Store(&fn)
}

// Result counts the reports one send handled.
type Result struct {
	// Sent reports left in an upload.
	Sent int `json:"sent"`
	// Coalesced reports were counted into an earlier upload of their fingerprint, and removed.
	Coalesced int `json:"coalesced"`
	// Deferred reports wait for a limit; they stay on disk.
	Deferred int `json:"deferred"`
	// Failed reports stay on disk after an upload that failed.
	Failed int `json:"failed"`
}

// Done reports whether any report was handled for good.
func (r Result) Done() bool { return r.Sent+r.Coalesced > 0 }

func (s *Service) canUpload(set Settings) bool {
	return s.gw != nil && !set.Never && set.Level.AtLeast(privacy.LevelCrash)
}

// Start finds the reports earlier launches left, uploads or announces them as the level says (plans/05 section 2.5). It runs
// once per launch, after the hub is up and [crashcapture.Process] has recorded the reports. The error is the first problem met;
// the flow goes on past it.
func (s *Service) Start(ctx context.Context) error {
	set := s.opts.Settings()
	reports, err := s.collect()
	if err != nil && len(reports) == 0 {
		return err
	}
	var notified []string
	s.st.view(func(p *persisted) { notified = slices.Clone(p.Notified) })
	var fresh []*crash.Report
	for _, r := range reports {
		if !slices.Contains(notified, r.SessionID) {
			fresh = append(fresh, r)
		}
	}
	loop, recErr := s.recordFresh(fresh)
	err = errors.Join(err, recErr)
	auto := s.canUpload(set) && set.AutoSend
	if auto {
		_, flushErr := s.flush(ctx, reports, set)
		err = errors.Join(err, flushErr)
	}
	ids := s.onDisk(fresh)
	if len(fresh) > 0 {
		freshIDs := ids
		err = errors.Join(err, s.markNotified(fresh))
		kind := ""
		switch {
		case loop:
			kind = NoticeLoop
		case auto:
		case s.canUpload(set):
			kind = NoticeAsk
		default:
			kind = NoticeQuit
		}
		if kind != "" && (len(freshIDs) > 0 || kind == NoticeLoop) {
			s.publish(Notice{Kind: kind, Count: max(len(freshIDs), 1), IDs: freshIDs})
		}
	}
	return err
}

// collect returns the host's reports, newest first.
func (s *Service) collect() ([]*crash.Report, error) {
	reports, err := s.opts.Collect(s.opts.CrashDir, s.opts.Session)
	reports = slices.DeleteFunc(reports, func(r *crash.Report) bool { return r == nil })
	sort.SliceStable(reports, func(i, j int) bool { return reports[i].EndTime.After(reports[j].EndTime) })
	return reports, err
}

// onDisk returns the ids of the reports in rs that still have files, newest first.
func (s *Service) onDisk(rs []*crash.Report) []string {
	if len(rs) == 0 {
		return nil
	}
	now, err := s.collect()
	if err != nil && len(now) == 0 {
		return nil
	}
	var ids []string
	for _, r := range now {
		if slices.ContainsFunc(rs, func(x *crash.Report) bool { return x.SessionID == r.SessionID }) {
			ids = append(ids, r.SessionID)
		}
	}
	return ids
}

// recordFresh adds the crashes to the history and says whether the last LoopCrashes make a crash loop. A loop empties the
// history, so that the next loop needs LoopCrashes new crashes.
func (s *Service) recordFresh(fresh []*crash.Report) (bool, error) {
	if len(fresh) == 0 {
		return false, nil
	}
	loop := false
	err := s.st.update(s.now(), func(p *persisted) {
		for _, r := range fresh {
			if slices.ContainsFunc(p.History, func(c crashRecord) bool { return c.ID == r.SessionID }) {
				continue
			}
			p.History = append(p.History, crashRecord{ID: r.SessionID, End: r.EndTime, Uptime: int64(r.EndTime.Sub(r.StartTime) / time.Second)})
		}
		sort.SliceStable(p.History, func(i, j int) bool { return p.History[i].End.Before(p.History[j].End) })
		if isLoop(p.History) {
			loop = true
			p.History = nil
		}
	})
	return loop && err == nil, err
}

// isLoop: the last LoopCrashes crashes each came within LoopUptime of the start of their session, and the span between the
// first and the last end is at most LoopSpan.
func isLoop(history []crashRecord) bool {
	if len(history) < LoopCrashes {
		return false
	}
	last := history[len(history)-LoopCrashes:]
	for _, c := range last {
		if c.Uptime <= 0 || time.Duration(c.Uptime)*time.Second > LoopUptime {
			return false
		}
	}
	return last[len(last)-1].End.Sub(last[0].End) <= LoopSpan
}

func (s *Service) markNotified(rs []*crash.Report) error {
	return s.st.update(s.now(), func(p *persisted) {
		for _, r := range rs {
			if !slices.Contains(p.Notified, r.SessionID) {
				p.Notified = append(p.Notified, r.SessionID)
			}
		}
	})
}

func (s *Service) unnotify(ids []string) {
	_ = s.st.update(s.now(), func(p *persisted) {
		p.Notified = slices.DeleteFunc(p.Notified, func(id string) bool { return slices.Contains(ids, id) })
	})
}

func (s *Service) publish(n Notice) {
	s.noticeMu.Lock()
	s.notice = n
	s.noticeMu.Unlock()
	if fn := s.notify.Load(); fn != nil {
		(*fn)(n)
	}
}

// Pending is the notice the last [Service.Start] decided, until the person answers it; the zero Notice when there is none.
func (s *Service) Pending() Notice {
	s.noticeMu.Lock()
	defer s.noticeMu.Unlock()
	return s.notice
}

// answer clears the pending notice when ids are the ones it names, and returns the ids it names that ids list.
func (s *Service) answer(ids []string) ([]string, error) {
	s.noticeMu.Lock()
	defer s.noticeMu.Unlock()
	if s.notice.Kind == "" {
		return nil, errors.New("crashsend: no crash notice is open")
	}
	var own []string
	for _, id := range ids {
		if slices.Contains(s.notice.IDs, id) && !slices.Contains(own, id) {
			own = append(own, id)
		}
	}
	return own, nil
}

func (s *Service) clearNotice() {
	s.noticeMu.Lock()
	s.notice = noEntry()
	s.noticeMu.Unlock()
}

// Send uploads the summaries of the reports the pending notice names and ids lists. The crash text never goes: only the
// summary does. The limits apply; a report that waits for one stays, and the notice comes again at the next start.
func (s *Service) Send(ctx context.Context, ids []string) (Result, error) {
	set := s.opts.Settings()
	if !s.canUpload(set) {
		return Result{}, errors.New("crashsend: crash reports are not shared at this level")
	}
	own, err := s.answer(ids)
	if err != nil {
		return Result{}, err
	}
	all, err := s.collect()
	if err != nil && len(all) == 0 {
		return Result{}, err
	}
	var chosen []*crash.Report
	for _, r := range all {
		if slices.Contains(own, r.SessionID) {
			chosen = append(chosen, r)
		}
	}
	res, err := s.flush(ctx, chosen, set)
	if res.Failed+res.Deferred > 0 {
		var left []string
		for _, r := range chosen {
			left = append(left, r.SessionID)
		}
		s.unnotify(left)
	}
	s.clearNotice()
	return res, err
}

// Dismiss removes the reports the pending notice names and ids lists: the person chose not to send them.
func (s *Service) Dismiss(ids []string) error {
	own, err := s.answer(ids)
	if err != nil {
		return err
	}
	var errs []error
	for _, id := range own {
		errs = append(errs, s.opts.Remove(s.opts.CrashDir, id))
	}
	s.clearNotice()
	return errors.Join(errs...)
}

// Acknowledge closes the pending notice and keeps its reports on disk.
func (s *Service) Acknowledge() { s.clearNotice() }

// group is the reports of one fingerprint, newest first.
type group struct {
	fingerprint string
	reports     []*crash.Report
}

func groupByFingerprint(rs []*crash.Report) []group {
	sorted := slices.Clone(rs)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].EndTime.After(sorted[j].EndTime) })
	var out []group
	for _, r := range sorted {
		at := slices.IndexFunc(out, func(g group) bool { return g.fingerprint == r.Fingerprint })
		if at < 0 {
			out = append(out, group{fingerprint: r.Fingerprint, reports: nil})
			at = len(out) - 1
		}
		out[at].reports = append(out[at].reports, r)
	}
	return out
}

// flush uploads rs within the limits, newest fingerprint first. It stops at the first failed upload: the rest wait for the
// next flush.
func (s *Service) flush(ctx context.Context, rs []*crash.Report, set Settings) (Result, error) {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	var res Result
	var errs []error
	failed := false
	for _, g := range groupByFingerprint(rs) {
		n := len(g.reports)
		if failed {
			res.Deferred += n
			continue
		}
		now := s.now()
		var last fingerprintState
		var seen, throttled bool
		s.st.view(func(p *persisted) {
			last, seen = p.Fingerprints[g.fingerprint]
			throttled = limited(p.Uploads, now)
		})
		if seen && now.Sub(last.SentAt) < CoalesceWindow {
			// Sent within a day: this crash is a count, not another upload.
			if err := s.st.update(now, func(p *persisted) {
				st := p.Fingerprints[g.fingerprint]
				st.Coalesced += n
				p.Fingerprints[g.fingerprint] = st
			}); err != nil {
				errs = append(errs, err)
				res.Deferred += n
				continue
			}
			errs = append(errs, s.removeAll(g.reports))
			res.Coalesced += n
			continue
		}
		if throttled {
			res.Deferred += n
			continue
		}
		if err := s.upload(ctx, g, last.Coalesced, set, now); err != nil {
			errs = append(errs, err)
			res.Failed += n
			failed = true
			continue
		}
		errs = append(errs, s.removeAll(g.reports))
		res.Sent += n
	}
	return res, errors.Join(errs...)
}

// limited reports whether another upload at now would break a limit.
func limited(uploads []time.Time, now time.Time) bool {
	day := 0
	var latest time.Time
	for _, t := range uploads {
		if now.Sub(t) < 24*time.Hour {
			day++
		}
		if t.After(latest) {
			latest = t
		}
	}
	return day >= MaxUploadsPerDay || (!latest.IsZero() && now.Sub(latest) < UploadSpacing)
}

func (s *Service) removeAll(rs []*crash.Report) error {
	var errs []error
	for _, r := range rs {
		errs = append(errs, s.opts.Remove(s.opts.CrashDir, r.SessionID))
	}
	return errors.Join(errs...)
}

// upload sends the newest report of g with the count of the crashes it stands for, and records the upload.
func (s *Service) upload(ctx context.Context, g group, coalesced int, set Settings, now time.Time) error {
	rep := g.reports[0]
	m, ok := buildMeta(rep)
	if !ok {
		return fmt.Errorf("crashsend: report %s has no sendable metadata", rep.SessionID)
	}
	if _, err := s.opts.Identity.SetLevel(set.Level, set.Source); err != nil {
		return err
	}
	installID, err := s.opts.Identity.InstallID()
	if err != nil {
		return err
	}
	body, err := requestBody(m, buildSummary(rep, installID, s.opts.WebView, len(g.reports)+coalesced))
	if err != nil {
		return err
	}
	if err = s.post(ctx, installID, body); err != nil {
		return err
	}
	if l := s.ledger(); l != nil {
		// A ledger that cannot write never fails an upload that went.
		_ = l.Append(sent.SignalCrash, now, body)
	}
	return s.st.update(now, func(p *persisted) {
		p.Uploads = append(p.Uploads, now)
		p.Fingerprints[g.fingerprint] = fingerprintState{SentAt: now, Coalesced: 0}
	})
}

func (s *Service) ledger() *sent.Ledger {
	if s.opts.Ledger == nil {
		return nil
	}
	return s.opts.Ledger()
}

// post sends body with the install's token, renewing the token once when the gateway refuses it.
func (s *Service) post(ctx context.Context, installID string, body []byte) error {
	token, err := s.token(ctx, installID, false)
	if err != nil {
		return err
	}
	err = s.gw.postCrash(ctx, token, body)
	if !errors.Is(err, errUnauthorized) {
		return err
	}
	if token, err = s.token(ctx, installID, true); err != nil {
		return err
	}
	return s.gw.postCrash(ctx, token, body)
}

func (s *Service) token(ctx context.Context, installID string, renew bool) (string, error) {
	token, expires := s.opts.Identity.Token()
	if !renew && token != "" && expires.After(s.now().Add(tokenMargin)) {
		return token, nil
	}
	reg, err := s.gw.register(ctx, installID)
	if err != nil {
		return "", err
	}
	if err = s.opts.Identity.SetToken(reg.Token, reg.ExpiresAt); err != nil {
		return "", err
	}
	return reg.Token, nil
}

// safeStartFile is the one-launch flag of the safe start.
const safeStartFile = "safe-start"

// RequestSafeStart asks that the next launch start without plugins.
func RequestSafeStart(dir string) error {
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, safeStartFile), nil, fileMode)
}

// ConsumeSafeStart reports whether the last run asked for a safe start, and clears the request: it holds for one launch.
func ConsumeSafeStart(dir string) bool {
	return os.Remove(filepath.Join(dir, safeStartFile)) == nil
}

// StartWithoutPlugins asks that the next launch start without plugins.
func (s *Service) StartWithoutPlugins() error { return RequestSafeStart(s.opts.Dir) }
