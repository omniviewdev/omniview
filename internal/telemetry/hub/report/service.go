// Package report is the host side of the Report a problem window (plan 05 section 2.8). It
// holds one draft diagnostics bundle for the window, lets the person look at every item, switch
// items off, hide more text and fill in the form, and then saves the bundle or sends it privately.
// The bundle itself comes from internal/telemetry/hub/bundle, which redacts every item before
// anything here sees it.
//
// Nothing is sent until Submit runs a prepared revision. The transport is the host's Config.Send.
package report

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
)

// Limits of the form, in bytes.
const (
	maxTitleBytes       = 300
	maxDescriptionBytes = 8192
	maxStepsBytes       = 4096
	maxLiterals         = 50
	maxLiteralLen       = 200
)

// Launch is what the window was opened for. It is the page's launch context.
type Launch struct {
	// Category is bug, slow, crash or plugin. Empty is bug.
	Category string `json:"category"`
	// Plugin is the plugin the report is about, when it was opened from a plugin surface.
	Plugin string `json:"plugin"`
	// CrashID selects the crash fingerprint. Empty selects the newest crash.
	CrashID string `json:"crashId"`
}

// Form is what the person typed.
type Form struct {
	Category    string `json:"category"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Steps       string `json:"steps"`
	Plugin      string `json:"plugin"`
}

// RebuildRequest asks for the bundle to be collected again.
type RebuildRequest struct {
	Category string `json:"category"`
	Plugin   string `json:"plugin"`
	// HideMore are the texts the person asked to hide.
	HideMore []string `json:"hideMore"`
	// CrashID selects the crash fingerprint; empty keeps the one chosen before.
	CrashID string `json:"crashId"`
}

// FileView is one file of an item.
type FileView struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
}

// ItemView is one row of the include list.
type ItemView struct {
	ID       string     `json:"id"`
	Title    string     `json:"title"`
	Size     int64      `json:"size"`
	Records  int        `json:"records"`
	Replaced int        `json:"replaced"`
	On       bool       `json:"on"`
	Empty    bool       `json:"empty"`
	Note     string     `json:"note"`
	Files    []FileView `json:"files"`
}

// PluginChoice is a plugin the report can be about.
type PluginChoice struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	Version string `json:"version"`
}

// CrashChoice is a crash the user can identify in a follow-up.
type CrashChoice struct {
	ID          string `json:"id"`
	Service     string `json:"service"`
	Kind        string `json:"kind"`
	Fingerprint string `json:"fingerprint"`
	When        string `json:"when"`
}

// Draft is what the window draws: the include list, its total size and the choices.
type Draft struct {
	Environment string         `json:"environment"`
	ReportID    string         `json:"reportId"`
	Category    string         `json:"category"`
	Plugin      string         `json:"plugin"`
	Items       []ItemView     `json:"items"`
	TotalBytes  int64          `json:"totalBytes"`
	Replaced    int            `json:"replaced"`
	HideMore    []string       `json:"hideMore"`
	Plugins     []PluginChoice `json:"plugins"`
	Crashes     []CrashChoice  `json:"crashes"`
	CrashID     string         `json:"crashId"`
	// Unavailable is why the report cannot be sent privately, or empty when it can. The bundle can still be saved.
	Unavailable string `json:"unavailable"`
}

// SaveResult is the answer of SaveBundle.
type SaveResult struct {
	// Saved is false when the person closed the dialog.
	Saved bool   `json:"saved"`
	Path  string `json:"path"`
	Bytes int64  `json:"bytes"`
}

// Config is what the host gives the service.
type Config struct {
	// StateDir is the state root the bundle reads.
	StateDir string
	App      bundle.AppInfo
	// Settings gives the settings summary its declarations and values. Optional.
	Settings *bundle.SettingsSource
	// CurrentCrashSession is the live host's crash session, which is never reported.
	CurrentCrashSession string
	// LiteralSource gives the texts running plugins have seen, to hide as well. The person never sees them. Optional.
	LiteralSource func(ctx context.Context) []string
	// SaveDialog asks the person where to save. It returns "" when the dialog is closed.
	SaveDialog func(defaultName string) (string, error)
	// Unavailable returns why a private send is not allowed now (policy, no endpoint, intake disabled), or "" when it is.
	// It is asked when the draft is described, at Prepare and at Submit. Optional: nil never blocks.
	Unavailable func() string
	// Send delivers one prepared archive and returns the report id the service acknowledged. The parent owns the
	// transport and the window authentication. Nil means this build cannot send.
	Send func(ctx context.Context, up Upload) (string, error)
	// Capture returns the latest slowness capture (package capture), which the build holds as the perf,
	// profiles and flight items. Optional: nil or a nil answer builds without one.
	Capture func() *bundle.Capture
	// ReportCreated records that a bundle was saved or opened as an issue (report.created). Optional.
	ReportCreated func(ctx context.Context, b *bundle.Bundle)
	// Now is the clock. Default time.Now.
	Now func() time.Time
}

// Service is the window's binding. It holds one draft at a time: a new Begin replaces it.
type Service struct {
	cfg Config

	mu    sync.Mutex
	draft *draft
	// created is the id of the last report that ReportCreated was told of: a report is told once, however many ways it leaves.
	created string
	// prepared is the frozen revision Submit sends; any change of the draft drops it.
	prepared *prepared
	// gen counts changes of the draft; a Prepare that froze an older one is stale.
	gen uint64
}

type draft struct {
	category bundle.Category
	plugin   string
	hide     []string
	crashID  string
	// form is the text as the person typed it, kept so that a rebuild redacts it again with the new literals.
	form    bundle.Report
	enabled map[bundle.ItemID]bool
	b       *bundle.Bundle
}

func newDraft(cat bundle.Category, plugin string, hide []string, crashID string, form bundle.Report, enabled map[bundle.ItemID]bool, b *bundle.Bundle) *draft {
	return &draft{category: cat, plugin: plugin, hide: hide, crashID: crashID, form: form, enabled: enabled, b: b}
}

// New makes the service.
func New(cfg Config) *Service {
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	return &Service{cfg: cfg, mu: sync.Mutex{}, draft: nil, created: "", prepared: nil, gen: 0}
}

// windowItems are the items the include list offers. The sent ledger is not one of them.
func windowItems() []bundle.ItemID {
	return slices.DeleteFunc(bundle.AllItems(), func(id bundle.ItemID) bool { return id == bundle.ItemSent })
}

//nolint:exhaustruct // the options the CLI leaves unset stay unset here: the default windows, this process's session and the host policy
func (s *Service) build(ctx context.Context, cat bundle.Category, plugin string, hide []string, form bundle.Report) (*bundle.Bundle, error) {
	form.Plugin = plugin
	var capture *bundle.Capture
	if s.cfg.Capture != nil {
		capture = s.cfg.Capture()
	}
	return bundle.Build(ctx, bundle.Options{
		Capture:             capture,
		StateDir:            s.cfg.StateDir,
		Category:            cat,
		Report:              form,
		Include:             windowItems(),
		ExtraLiterals:       hide,
		LiteralSource:       s.cfg.LiteralSource,
		App:                 s.cfg.App,
		Settings:            s.cfg.Settings,
		CurrentCrashSession: s.cfg.CurrentCrashSession,
		Now:                 s.cfg.Now,
	})
}

// Begin collects a new draft for the launch and returns it. It replaces any draft held before.
func (s *Service) Begin(ctx context.Context, launch Launch) (Draft, error) {
	cat, err := bundle.ParseCategory(launch.Category)
	if err != nil {
		return Draft{}, err
	}
	plugin := cleanPlugin(launch.Plugin)
	b, err := s.build(ctx, cat, plugin, nil, bundle.Report{Title: "", Description: "", Steps: "", Plugin: ""})
	if err != nil {
		return Draft{}, fmt.Errorf("cannot collect the diagnostics: %w", err)
	}
	d := newDraft(cat, plugin, nil, strings.TrimSpace(launch.CrashID), bundle.Report{Title: "", Description: "", Steps: "", Plugin: ""}, defaults(b, cat), b)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dropPrepared()
	s.draft = d
	return s.view(d), nil
}

// Rebuild collects the bundle again, with another category, plugin or more hidden text. The
// switches the person set stay, unless the category changed: a new category starts from its
// default items.
func (s *Service) Rebuild(ctx context.Context, req RebuildRequest) (Draft, error) {
	cat, err := bundle.ParseCategory(req.Category)
	if err != nil {
		return Draft{}, err
	}
	hide, err := cleanLiterals(req.HideMore)
	if err != nil {
		return Draft{}, err
	}
	s.mu.Lock()
	old := s.draft
	s.mu.Unlock()
	if old == nil {
		return Draft{}, errNoDraft
	}
	plugin := cleanPlugin(req.Plugin)
	b, err := s.build(ctx, cat, plugin, hide, old.form)
	if err != nil {
		return Draft{}, fmt.Errorf("cannot collect the diagnostics: %w", err)
	}
	d := newDraft(cat, plugin, hide, strings.TrimSpace(req.CrashID), old.form, defaults(b, cat), b)
	if cat == old.category && plugin == old.plugin {
		fresh := captureID(b) != captureID(old.b)
		for id, on := range old.enabled {
			if fresh && isCaptureItem(id) {
				continue // a new capture starts from the defaults: the person has not seen its items yet
			}
			if it := b.Item(id); it != nil {
				d.enabled[id] = on && len(it.Files) > 0
			}
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.draft != old {
		return Draft{}, errNoDraft // another Begin replaced the draft while this one was collected
	}
	s.dropPrepared()
	s.draft = d
	return s.view(d), nil
}

// SetItem switches an item on or off.
func (s *Service) SetItem(id string, on bool) (Draft, error) {
	item, err := bundle.ParseItemID(id)
	if err != nil {
		return Draft{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.draft
	if d == nil {
		return Draft{}, errNoDraft
	}
	it := d.b.Item(item)
	if it == nil {
		return Draft{}, fmt.Errorf("the draft has no item %q", id)
	}
	s.dropPrepared()
	d.enabled[item] = on && len(it.Files) > 0
	return s.view(d), nil
}

// Preview returns what an item holds, as the person will send it.
func (s *Service) Preview(id string) (Preview, error) {
	item, err := bundle.ParseItemID(id)
	if err != nil {
		return Preview{}, err
	}
	s.mu.Lock()
	d := s.draft
	var (
		it        *bundle.Item
		namesLeft bool
	)
	if d != nil {
		it, namesLeft = d.b.Item(item), d.b.NamesMayBeLeft
	}
	s.mu.Unlock()
	switch {
	case d == nil:
		return Preview{}, errNoDraft
	case it == nil:
		return Preview{}, fmt.Errorf("the draft has no item %q", id)
	}
	preview := previewOf(it)
	preview.NamesMayBeLeft = namesLeft
	return preview, nil
}

// SaveBundle asks where to save, then writes the zip of the items that are on, with the form and the extra answers.
// The zip holds no contact address. The person closing the dialog is not an error.
func (s *Service) SaveBundle(form Form, extra Support) (SaveResult, error) {
	b, err := s.snapshot(form, extra)
	if err != nil {
		return SaveResult{}, err
	}
	if b, err = b.WithoutContact(); err != nil {
		return SaveResult{}, err
	}
	if s.cfg.SaveDialog == nil {
		return SaveResult{}, errors.New("this build cannot ask where to save")
	}
	path, err := s.cfg.SaveDialog("omniview-bundle-" + b.CreatedAt.Format("20060102-150405") + ".zip")
	if err != nil {
		return SaveResult{}, fmt.Errorf("cannot ask where to save: %w", err)
	}
	if path == "" {
		return SaveResult{Saved: false, Path: "", Bytes: 0}, nil
	}
	n, err := writeZip(b, path)
	if err != nil {
		return SaveResult{}, fmt.Errorf("cannot write the bundle: %w", err)
	}
	s.reportCreated(b)
	return SaveResult{Saved: true, Path: path, Bytes: n}, nil
}

func captureID(b *bundle.Bundle) string {
	if b.Capture == nil {
		return ""
	}
	return b.Capture.ID
}

func isCaptureItem(id bundle.ItemID) bool {
	return id == bundle.ItemPerf || id == bundle.ItemProfiles || id == bundle.ItemFlight
}

// reportCreated tells the capture service about a bundle that left the window, once per report id. A preview or a rebuild
// never calls it.
func (s *Service) reportCreated(b *bundle.Bundle) {
	if s.cfg.ReportCreated == nil {
		return
	}
	s.mu.Lock()
	again := s.created == b.ReportID
	s.created = b.ReportID
	s.mu.Unlock()
	if !again {
		s.cfg.ReportCreated(context.Background(), b)
	}
}

// snapshot returns the bundle to write: the items that are on, the form as it is now and the extra answers.
func (s *Service) snapshot(form Form, extra Support) (*bundle.Bundle, error) {
	f, err := s.freeze(form, extra)
	return f.b, err
}

// frozen is the draft as one Prepare or save saw it, under the lock.
type frozen struct {
	b           *bundle.Bundle
	d           *draft
	gen         uint64
	plugin      string
	fingerprint string
}

func (s *Service) freeze(form Form, extra Support) (frozen, error) {
	if err := validateForm(form); err != nil {
		return frozen{}, err
	}
	ex, err := extra.bundleExtra()
	if err != nil {
		return frozen{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.draft
	if d == nil {
		return frozen{}, errNoDraft
	}
	d.form = bundle.Report{Title: form.Title, Description: form.Description, Steps: form.Steps, Plugin: d.plugin}
	d.b.SetReport(d.form)
	if err = d.b.SetExtra(ex); err != nil {
		return frozen{}, err
	}
	f := frozen{b: d.b.Subset(func(id bundle.ItemID) bool { return d.enabled[id] }), d: d, gen: s.gen, plugin: d.plugin, fingerprint: ""}
	if d.enabled[bundle.ItemCrashes] {
		choices := crashChoices(d.b)
		for _, c := range choices {
			if c.ID == chosenCrash(d, choices) {
				f.fingerprint = c.Fingerprint
			}
		}
	}
	return f, nil
}

// Discard drops the draft, so that the collected text is not kept after the window closes.
func (s *Service) Discard() {
	s.mu.Lock()
	s.dropPrepared()
	s.draft = nil
	s.mu.Unlock()
}

var errNoDescription = errors.New("describe the problem first: the description is required")

var errNoDraft = errors.New("there is no draft: open the report window again")

func defaults(b *bundle.Bundle, cat bundle.Category) map[bundle.ItemID]bool {
	on := make(map[bundle.ItemID]bool, len(b.Items))
	for _, it := range b.Items {
		on[it.ID] = cat == bundle.CategorySlow && it.ID == bundle.ItemPerf && len(it.Files) > 0
	}
	return on
}

func cleanPlugin(id string) string {
	id = strings.TrimSpace(id)
	if len(id) > maxLiteralLen || strings.ContainsAny(id, "/\\\x00") {
		return ""
	}
	return id
}

func cleanLiterals(in []string) ([]string, error) {
	if len(in) > maxLiterals {
		return nil, fmt.Errorf("at most %d texts can be hidden", maxLiterals)
	}
	var out []string
	for _, lit := range in {
		lit = strings.TrimSpace(lit)
		if lit == "" {
			continue
		}
		if len(lit) > maxLiteralLen {
			return nil, fmt.Errorf("a hidden text can have at most %d bytes", maxLiteralLen)
		}
		if !slices.Contains(out, lit) {
			out = append(out, lit)
		}
	}
	return out, nil
}

// writeZip writes the bundle next to path and renames it, so a failed write leaves no half file.
func writeZip(b *bundle.Bundle, path string) (int64, error) {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".omniview-bundle-*.tmp")
	if err != nil {
		return 0, err
	}
	name := tmp.Name()
	fail := func(err error) (int64, error) {
		_ = tmp.Close()
		_ = os.Remove(name)
		return 0, err
	}
	if err = b.WriteZip(tmp); err != nil {
		return fail(err)
	}
	info, err := tmp.Stat()
	if err != nil {
		return fail(err)
	}
	if err = tmp.Close(); err != nil {
		_ = os.Remove(name)
		return 0, err
	}
	if err = os.Chmod(name, 0o600); err != nil {
		_ = os.Remove(name)
		return 0, err
	}
	if err = os.Rename(name, path); err != nil {
		_ = os.Remove(name)
		return 0, err
	}
	return info.Size(), nil
}
