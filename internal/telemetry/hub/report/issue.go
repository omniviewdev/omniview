package report

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/omniviewdev/omniview/internal/telemetry/hub/bundle"
	"github.com/omniviewdev/plugin-sdk/pkg/telemetry/crash"
)

// Issue address limits, in bytes. The browser and GitHub accept about 8 KiB of address.
const (
	// MaxBody is the longest issue text. It holds no logs.
	MaxBody = 6 << 10
	// MaxURL is the longest address the window opens.
	MaxURL = 8000
	// CoreRepo is the Omniview issue tracker.
	CoreRepo      = "https://github.com/omniviewdev/omniview"
	issueTemplate = "bug.yml"
	pluginLabel   = "plugin"

	maxIssueTitle  = 200
	maxDescription = 2500
	maxSteps       = 1000
	maxPluginLines = 25
	maxCrashFrames = 8
	maxPerfLines   = 8
	maxLineBytes   = 160
	escapeGrowth   = 3
	urlSlack       = 32
	cutNotice      = "\n\n_The text was cut to fit the issue address. Attach the saved bundle for the rest._"
)

// PluginLine is one installed plugin in the issue text.
type PluginLine struct {
	ID, Version string
}

// IssueInput is everything the issue text is made of. Every text in it is already redacted.
type IssueInput struct {
	// Tracker is the issues address, for example https://github.com/omniviewdev/omniview.
	Tracker string
	// Prefill is false when the tracker is not GitHub's: its address is opened as it is.
	Prefill bool
	// Template is the issue form name, for the core tracker only.
	Template string
	// Label is added when set.
	Label string

	Category, Title, Description, Steps string
	App, Commit, Channel, OS, WebView   string
	Level                               string
	Plugin                              string
	Plugins                             []PluginLine
	CrashFingerprint, CrashService      string
	CrashKind                           string
	CrashFrames                         []string
	Perf                                []string
	ReportID                            string
}

// IssueLink is the address to open and what went into it.
type IssueLink struct {
	URL string `json:"url"`
	// Destination is the tracker, as text.
	Destination string `json:"destination"`
	// Prefilled is false when the tracker is not GitHub's and the text is not in the address.
	Prefilled bool `json:"prefilled"`
	BodyBytes int  `json:"bodyBytes"`
	URLBytes  int  `json:"urlBytes"`
	// Truncated is true when text was cut to fit.
	Truncated bool `json:"truncated"`
	// Opened is true when the browser was asked to open the address.
	Opened bool `json:"opened"`
	// Body is the text the address carries, so that the window can show it.
	Body string `json:"body"`
}

func categoryTitle(category string) string {
	switch category {
	case "slow":
		return "Slowness"
	case "crash":
		return "Crash"
	case "plugin":
		return "Plugin problem"
	default:
		return "Bug"
	}
}

// BuildIssue makes the address of a new issue: the title and the body, at most MaxBody bytes of
// text and MaxURL bytes of address, cut at a line or character boundary and never in a
// percent escape.
func BuildIssue(in IssueInput) IssueLink {
	title := strings.TrimSpace(clip(strings.Join(strings.Fields(in.Title), " "), maxIssueTitle))
	if title == "" {
		title = categoryTitle(in.Category) + " report"
	}
	parts, truncated := issueParts(in)
	link := IssueLink{URL: "", Destination: displayTracker(in.Tracker), Prefilled: in.Prefill, BodyBytes: 0, URLBytes: 0, Truncated: false, Opened: false, Body: ""}
	if !in.Prefill {
		link.URL, link.URLBytes = in.Tracker, len(in.Tracker)
		return link
	}
	budget := len(bodyOf(parts))
	fitted := parts
	address := issueURL(in, title, fitted)
	// Escaped text is longer than its source: shrink until the address fits.
	for len(address) > MaxURL && budget > 0 {
		budget = max(budget-(len(address)-MaxURL)/escapeGrowth-urlSlack, 0)
		fitted, truncated = fitParts(parts, budget), true
		address = issueURL(in, title, fitted)
	}
	body := bodyOf(fitted)
	link.URL, link.URLBytes, link.BodyBytes, link.Truncated, link.Body = address, len(address), len(body), truncated, body
	return link
}

// issueURL makes the address. The core tracker has an issue form, which ignores the body parameter and takes one
// parameter for each field, named by the field id in .github/ISSUE_TEMPLATE/bug.yml. Any other tracker takes the body.
func issueURL(in IssueInput, title string, parts []part) string {
	q := []string{}
	if in.Template != "" {
		q = append(q, "template="+escape(in.Template))
	}
	if in.Label != "" {
		q = append(q, "labels="+escape(in.Label))
	}
	q = append(q, "title="+escape(title))
	if in.Template != "" {
		for _, p := range parts {
			q = append(q, p.id+"="+escape(p.text))
		}
	} else {
		q = append(q, "body="+escape(bodyOf(parts)))
	}
	return strings.TrimRight(in.Tracker, "/") + "/issues/new?" + strings.Join(q, "&")
}

// part is one block of the issue text. The id is the field id in the issue form.
type part struct{ id, head, text string }

// Field ids of the issue form.
const (
	fieldDescription = "description"
	fieldSteps       = "steps"
	fieldDiagnostics = "diagnostics"
)

func bodyOf(parts []part) string {
	var b strings.Builder
	for i, p := range parts {
		if i > 0 {
			b.WriteString("\n\n")
		}
		b.WriteString(p.head + p.text)
	}
	return b.String() + "\n"
}

// fitParts keeps the parts in order within n bytes of body. The part that does not fit is cut; the parts after it go.
func fitParts(parts []part, n int) []part {
	if len(bodyOf(parts)) <= n {
		return parts
	}
	out := make([]part, 0, len(parts))
	room := n - 1
	for i, p := range parts {
		overhead := len(p.head)
		if i > 0 {
			overhead += 2
		}
		avail := room - overhead
		if avail <= 0 {
			break
		}
		if len(p.text) > avail {
			p.text = cutBody(p.text, avail)
			out = append(out, p)
			break
		}
		room -= overhead + len(p.text)
		out = append(out, p)
	}
	return out
}

func escape(s string) string { return strings.ReplaceAll(url.QueryEscape(s), "+", "%20") }

func displayTracker(tracker string) string {
	u, err := url.Parse(tracker)
	if err != nil {
		return tracker
	}
	return u.Host + strings.TrimSuffix(u.Path, "/")
}

// cutBody shortens s to at most n bytes, ending at a line when one ends near the cut, and says so.
func cutBody(s string, n int) string {
	if len(s) <= n {
		return s
	}
	room := n - len(cutNotice)
	if room <= 0 {
		return clip(s, n)
	}
	head := clip(s, room)
	if i := strings.LastIndexByte(head, '\n'); i > room*3/4 {
		head = head[:i]
	}
	return strings.TrimRight(head, " \n") + cutNotice
}

// issueBody lays out the text.
func issueBody(in IssueInput) (string, bool) {
	parts, truncated := issueParts(in)
	return bodyOf(parts), truncated
}

// issueParts lays out the text. When it is too long, the parts that matter least shrink first.
func issueParts(in IssueInput) ([]part, bool) {
	steps := []struct{ desc, steps, plugins, frames, perf int }{
		{maxDescription, maxSteps, maxPluginLines, maxCrashFrames, maxPerfLines},
		{maxDescription, maxSteps / 2, 10, maxCrashFrames, 0},
		{maxDescription, 300, 0, maxCrashFrames / 2, 0},
		{1500, 0, 0, maxCrashFrames / 2, 0},
	}
	var parts []part
	for _, l := range steps {
		parts = layout(in, l.desc, l.steps, l.plugins, l.frames, l.perf)
		if len(bodyOf(parts)) <= MaxBody {
			cutAny := len(in.Description) > l.desc || len(strings.TrimSpace(in.Steps)) > l.steps ||
				len(in.Plugins) > l.plugins || len(in.CrashFrames) > l.frames || len(in.Perf) > l.perf
			return parts, cutAny
		}
	}
	return fitParts(parts, MaxBody), true
}

func layout(in IssueInput, desc, steps, plugins, frames, perf int) []part {
	parts := []part{{fieldDescription, "### Description\n\n", clipMark(in.Description, desc)}}
	if s := strings.TrimSpace(in.Steps); s != "" && steps > 0 {
		parts = append(parts, part{fieldSteps, "### Steps to reproduce\n\n", clipMark(s, steps)})
	}
	var b strings.Builder
	section := func(title string) { fmt.Fprintf(&b, "### %s\n\n", title) }
	section("Environment")
	writeEnvironment(&b, in)
	if plugins > 0 && len(in.Plugins) > 0 {
		section("Installed plugins")
		writePlugins(&b, in.Plugins, plugins)
	}
	if in.CrashFingerprint != "" {
		section("Crash")
		writeCrash(&b, in, frames)
	}
	if perf > 0 && len(in.Perf) > 0 {
		section("Performance")
		for i, l := range in.Perf {
			if i == perf {
				break
			}
			fmt.Fprintf(&b, "- %s\n", clip(l, maxLineBytes))
		}
		b.WriteString("\n")
	}
	if in.ReportID != "" {
		fmt.Fprintf(&b, "Report id: `%s`. The diagnostics bundle is not attached; it can be added by hand.\n", in.ReportID)
	}
	return append(parts, part{fieldDiagnostics, "", strings.TrimRight(b.String(), "\n")})
}

func writeEnvironment(b *strings.Builder, in IssueInput) {
	fmt.Fprintf(b, "- Category: %s\n", categoryTitle(in.Category))
	fmt.Fprintf(b, "- Omniview: %s\n", join(in.App, tag("commit", in.Commit), tag("channel", in.Channel)))
	for _, line := range [][2]string{{"OS", in.OS}, {"WebView", in.WebView}, {"Telemetry level", in.Level}, {"Plugin", in.Plugin}} {
		if line[1] != "" {
			fmt.Fprintf(b, "- %s: %s\n", line[0], line[1])
		}
	}
	b.WriteString("\n")
}

func writePlugins(b *strings.Builder, list []PluginLine, limit int) {
	for i, p := range list {
		if i == limit {
			fmt.Fprintf(b, "- and %d more\n", len(list)-i)
			break
		}
		fmt.Fprintf(b, "- %s\n", clip(strings.TrimSpace(p.ID+" "+p.Version), maxLineBytes))
	}
	b.WriteString("\n")
}

func writeCrash(b *strings.Builder, in IssueInput, frames int) {
	fmt.Fprintf(b, "- Fingerprint: `%s`\n- Service: %s (%s)\n", clip(in.CrashFingerprint, maxLineBytes), clip(in.CrashService, maxLineBytes), clip(in.CrashKind, maxLineBytes))
	if frames > 0 && len(in.CrashFrames) > 0 {
		b.WriteString("\nTop frames:\n\n```\n")
		for i, f := range in.CrashFrames {
			if i == frames {
				break
			}
			b.WriteString(strings.ReplaceAll(clip(f, maxLineBytes), "```", "'''") + "\n")
		}
		b.WriteString("```\n")
	}
	b.WriteString("\n")
}

// clipMark cuts s to n bytes and marks the cut.
func clipMark(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.TrimRight(clip(s, n), " \n") + " …"
}

func tag(k, v string) string {
	if v == "" {
		return ""
	}
	return k + " " + v
}

// join writes first, then the rest in brackets, skipping empty parts.
func join(first string, rest ...string) string {
	var parts []string
	for _, r := range rest {
		if r != "" {
			parts = append(parts, r)
		}
	}
	if first == "" {
		first = "unknown version"
	}
	if len(parts) == 0 {
		return first
	}
	return first + " (" + strings.Join(parts, ", ") + ")"
}

// tracker is where a report goes.
type tracker struct {
	address string
	display string
	prefill bool
	core    bool
	label   string
}

// target chooses the tracker: the machine policy's when it sets one; else the plugin's own for a plugin report that has
// one; else the core repository, with a plugin label for a plugin report.
func (s *Service) target(cat bundle.Category, plugin string) tracker {
	if s.cfg.IssueURL != "" {
		return policyTracker(s.cfg.IssueURL)
	}
	core := tracker{address: s.cfg.CoreRepo, display: displayTracker(s.cfg.CoreRepo), prefill: true, core: true, label: ""}
	if cat != bundle.CategoryPlugin || plugin == "" {
		return core
	}
	if addr, ok := pluginIssues(s.cfg.StateDir, plugin); ok {
		return tracker{address: addr, display: displayTracker(addr), prefill: isGitHub(addr), core: false, label: ""}
	}
	core.label = pluginLabel
	return core
}

// policyTracker is the tracker the machine policy names. A GitHub address gets the prefilled form, as the core repository
// does, from its repository base. Any other tracker is opened at the address as given, which is its new-issue page, because
// the form of its query is not known.
func policyTracker(address string) tracker {
	if isGitHub(address) {
		base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimRight(address, "/"), "/new"), "/issues")
		return tracker{address: base, display: displayTracker(base), prefill: true, core: false, label: ""}
	}
	return tracker{address: address, display: displayTracker(address), prefill: false, core: false, label: ""}
}

func isGitHub(address string) bool {
	u, err := url.Parse(address)
	return err == nil && strings.EqualFold(u.Hostname(), "github.com")
}

// pluginIssues reads support.issues from the plugin's manifest. Only an http or https address
// with no user information counts. A repository or issues address gives the tracker's base.
func pluginIssues(stateDir, id string) (string, bool) {
	if id == "" || strings.ContainsAny(id, `/\`) || id == "." || id == ".." {
		return "", false
	}
	raw, err := os.ReadFile(filepath.Join(stateDir, "plugins", id, "plugin.yaml"))
	if err != nil {
		return "", false
	}
	var m struct {
		Support struct {
			Issues string `yaml:"issues"`
		} `yaml:"support"`
	}
	if yaml.Unmarshal(raw, &m) != nil {
		return "", false
	}
	u, err := url.Parse(strings.TrimSpace(m.Support.Issues))
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.User != nil {
		return "", false
	}
	u.RawQuery, u.Fragment = "", ""
	u.Path = strings.TrimSuffix(strings.TrimSuffix(strings.TrimRight(u.Path, "/"), "/new"), "/issues")
	return u.String(), true
}

// IssueURL builds the issue address from the draft and the form, without opening it.
func (s *Service) IssueURL(form Form) (IssueLink, error) {
	in, err := s.issueInput(form)
	if err != nil {
		return IssueLink{}, err
	}
	return BuildIssue(in), nil
}

// OpenIssue builds the issue address and opens it in the browser. The address carries no logs;
// the saved bundle can be attached by hand.
func (s *Service) OpenIssue(form Form) (IssueLink, error) {
	link, err := s.IssueURL(form)
	if err != nil {
		return link, err
	}
	if s.cfg.OpenURL == nil {
		return link, errors.New("this build cannot open the browser")
	}
	if err = s.cfg.OpenURL(link.URL, MaxURL); err != nil {
		return link, err
	}
	link.Opened = true
	s.reportDraftCreated()
	return link, nil
}

//nolint:exhaustruct // the input is filled in by what the draft holds; the rest stays empty
func (s *Service) issueInput(form Form) (IssueInput, error) {
	b, err := s.snapshot(form)
	if err != nil {
		return IssueInput{}, err
	}
	s.mu.Lock()
	d := s.draft
	cat, plugin, hasDraft := bundle.Category(""), "", d != nil
	if hasDraft {
		cat, plugin = d.category, d.plugin
	}
	s.mu.Unlock()
	if !hasDraft {
		return IssueInput{}, errNoDraft
	}
	t := s.target(cat, plugin)
	in := IssueInput{
		Tracker: t.address, Prefill: t.prefill, Label: t.label, Category: string(cat),
		Title: b.Report.Title, Description: b.Report.Description, Steps: b.Report.Steps, Plugin: b.Report.Plugin,
		App: s.cfg.App.Version, Commit: shortCommit(s.cfg.App.Commit), Channel: s.cfg.App.Channel, ReportID: b.ReportID,
	}
	if t.core {
		in.Template = issueTemplate
	}
	if it := b.Item(bundle.ItemSystem); it != nil {
		fillSystem(&in, it)
	}
	if it := b.Item(bundle.ItemPlugins); it != nil {
		for _, p := range pluginChoices(b) {
			in.Plugins = append(in.Plugins, PluginLine{ID: p.ID, Version: p.Version})
		}
	}
	if it := b.Item(bundle.ItemMetrics); it != nil {
		in.Perf = perfSummary(it)
	}
	s.mu.Lock()
	id := chosenCrash(d, crashChoices(d.b))
	s.mu.Unlock()
	if id != "" && b.Item(bundle.ItemCrashes) != nil {
		for _, r := range crashReports(b) {
			if r.SessionID == id {
				in.CrashFingerprint, in.CrashService, in.CrashKind = r.Fingerprint, r.Service, r.Kind
				in.CrashFrames = topFrames(r)
				break
			}
		}
	}
	return in, nil
}

func shortCommit(c string) string {
	const short = 9
	if len(c) > short {
		return c[:short]
	}
	return c
}

func fillSystem(in *IssueInput, it *bundle.Item) {
	for _, f := range it.Files {
		var doc struct {
			OS struct {
				Name    string `json:"name"`
				Arch    string `json:"arch"`
				Version string `json:"version"`
			} `json:"os"`
			WebView string `json:"webview_engine"`
			Level   string `json:"telemetry_level"`
		}
		if json.Unmarshal(f.Data, &doc) != nil {
			continue
		}
		in.OS = strings.TrimSpace(fmt.Sprintf("%s/%s %s", doc.OS.Name, doc.OS.Arch, doc.OS.Version))
		in.WebView, in.Level = doc.WebView, doc.Level
	}
}

// topFrames lists the first frames of the crashed goroutine, in the order the report keeps them.
func topFrames(r crash.Report) []string {
	if r.Crashed == nil {
		return nil
	}
	var out []string
	for _, f := range r.Crashed.Frames {
		loc := f.Function
		if f.File != "" {
			loc += " " + f.File + ":" + strconv.Itoa(f.Line)
		}
		out = append(out, loc)
	}
	return out
}

// perfAcc adds up the data points of one metric.
type perfAcc struct {
	count, sum, last float64
	hist             bool
}

// add reads the data points of a metric of the OTLP/JSON metrics item.
func (a *perfAcc) add(m map[string]any) {
	for _, kind := range []string{"histogram", "exponentialHistogram", "gauge", "sum"} {
		for _, dp := range list(obj(m[kind]), "dataPoints") {
			p := obj(dp)
			if kind == "gauge" || kind == "sum" {
				a.last = number(p["asDouble"], p["asInt"])
				continue
			}
			a.hist = true
			a.count += number(p["count"])
			a.sum += number(p["sum"])
		}
	}
}

// perfSummary gives a few numbers from the metrics item: the mean of each duration or latency
// histogram and the last value of each gauge, by name.
func perfSummary(it *bundle.Item) []string {
	got := map[string]*perfAcc{}
	for _, f := range it.Files {
		lines(f.Data, func(line []byte) bool {
			var req map[string]any
			if decode(line, &req) {
				collectPerf(got, req)
			}
			return true
		})
	}
	names := make([]string, 0, len(got))
	for n := range got {
		names = append(names, n)
	}
	sort.Strings(names)
	var out []string
	for _, n := range names {
		a := got[n]
		switch {
		case a.hist && a.count > 0:
			out = append(out, fmt.Sprintf("%s: mean %.4g over %.0f samples", n, a.sum/a.count, a.count))
		case !a.hist:
			out = append(out, fmt.Sprintf("%s: last %.4g", n, a.last))
		}
	}
	return out
}

func collectPerf(got map[string]*perfAcc, req map[string]any) {
	for _, rm := range list(req, "resourceMetrics") {
		for _, sm := range list(obj(rm), "scopeMetrics") {
			for _, mv := range list(obj(sm), "metrics") {
				m := obj(mv)
				name := text(m["name"])
				if !perfName(name) {
					continue
				}
				if got[name] == nil {
					got[name] = new(perfAcc)
				}
				got[name].add(m)
			}
		}
	}
}

func perfName(n string) bool {
	for _, w := range []string{"duration", "frame", "latency", "rtt", "rss"} {
		if strings.Contains(n, w) {
			return true
		}
	}
	return false
}

func number(vs ...any) float64 {
	for _, v := range vs {
		if f, err := json.Number(text(v)).Float64(); err == nil {
			return f
		}
	}
	return 0
}
