package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/checks/settings"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	"github.com/omniviewdev/plugin-sdk/pkg/check"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// Windows admits the window that makes a call. [invocation.AuthenticatedWindows] implements it.
type Windows interface {
	AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error)
	// HostWindow says the principal is of a window that the host made itself, which the page of a browser is not.
	HostWindow(principal invocation.Principal) bool
}

// Engine is what the service reads of the checks engine.
type Engine interface {
	Findings(query checks.Query) checks.Snapshot
	Checks() []checks.LoadedCheck
}

// Host is what the service asks about connections. [resource.CheckHost] implements it.
type Host interface {
	Watched() []resource.CheckWatched
	Lenders(pluginID, connection string) []string
	Coverage(pluginID, connection string) resource.CheckConnectionCoverage
	CheckSettings(pluginID, connection string, infos []checks.CheckInfo) []checks.CheckSettings
}

// Settings is what the service reads of the check settings. [settings.Store] implements it.
type Settings interface {
	For(pluginID, connection string) settings.Document
	Damaged(pluginID, connection string) bool
}

// Packs is what the service reads of the loading of check packs. The plugin manager implements it.
type Packs interface {
	CheckPackReport(pluginID string) plugin.CheckPackReport
}

// Config is what the service stands on. Every member is required.
type Config struct {
	Engine   Engine
	Host     Host
	Settings Settings
	Packs    Packs
	Windows  Windows
	// Events tells the windows that findings changed. The service stops it when it shuts down.
	Events *Events
	// Fixes offers and runs the fixes of findings.
	Fixes Fixes
	// Press follows a press that fixes several findings: its window is told how far it is, and may stop it.
	Press func(ctx context.Context, pluginID, token string) (context.Context, func(), error)
	// Snoozed says that a person has put a finding away: a fix of several leaves it out. Without it none is.
	Snoozed func(pluginID, connection, finding string) bool
	// Health says what the checks say of the rows of a list. Without it [Service.Marks] answers nothing.
	Health Health
}

// Service is the Wails service of checks. Each exported method is bound to the page.
type Service struct{ config Config }

// New returns the service over the ports of config.
// maxNotRun is the most checks and types that a window is told did not run.
const maxNotRun = 1024

func New(config Config) (*Service, error) {
	if config.Engine == nil || config.Host == nil || config.Settings == nil || config.Packs == nil || config.Windows == nil ||
		config.Events == nil || config.Fixes == nil || config.Press == nil {
		return nil, errors.New("checks: the window service needs an engine, its host, settings, packs, windows, fixes and what sends an event")
	}
	return &Service{config: config}, nil
}

// ServiceShutdown stops the events.
func (s *Service) ServiceShutdown() error {
	s.config.Events.close()
	return nil
}

// List answers one page of the findings of the connections that are connected, in order from the most severe.
func (s *Service) List(ctx context.Context, request string) (*ListAnswer, error) {
	var in listRequest
	ctx, err := s.admit(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	watched := s.config.Host.Watched()
	query, limit := in.query(watched)
	if in.Cursor != "" {
		after, err := s.positionOf(in.Cursor, watched)
		if err != nil {
			return nil, err
		}
		query.After = after
	}
	answer := &ListAnswer{Findings: make([]Finding, 0), Next: ""}
	served := make(map[string]resource.CheckWatched, len(watched))
	for _, one := range watched {
		if (in.Plugin == "" || one.PluginID == in.Plugin) && (in.Connection == "" || one.Connection == in.Connection) {
			served[one.ID] = one
		}
	}
	if len(served) == 0 {
		return answer, nil
	}
	var last *checks.Finding
	size := 0
	for f := range s.config.Engine.Findings(query).All() {
		one, ok := served[f.Connection]
		if !ok || in.Address != nil && !in.Address.names(&f.Reference) {
			continue
		}
		size += len(f.Message) + len(f.Key) + len(f.Check) + len(f.Type)
		if len(answer.Findings) == limit || size > maxPageBytes && last != nil {
			from := served[last.Connection]
			answer.Next = cursorOf(from.PluginID, from.Connection, last)
			break
		}
		answer.Findings = append(answer.Findings, findingAnswer(one, f))
		last = f
	}
	if len(answer.Findings) != 0 {
		named := make([]*Finding, len(answer.Findings))
		for i := range answer.Findings {
			named[i] = &answer.Findings[i]
		}
		s.nameFixes(ctx, s.config.Engine.Checks(), named...)
	}
	return answer, nil
}

// Get answers one finding with its subject, its transitions and its evidence.
func (s *Service) Get(ctx context.Context, request string) (*Detail, error) {
	var in findingRequest
	ctx, err := s.admit(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	detail, _, _, err := s.detail(in)
	if err != nil {
		return nil, err
	}
	s.nameFixes(ctx, s.config.Engine.Checks(), &detail.Finding)
	return detail, nil
}

// Explain answers one finding and the check it came from.
func (s *Service) Explain(ctx context.Context, request string) (*Explanation, error) {
	var in findingRequest
	ctx, err := s.admit(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	detail, finding, of, err := s.detail(in)
	if err != nil {
		return nil, err
	}
	all := s.config.Engine.Checks()
	s.nameFixes(ctx, all, &detail.Finding)
	explanation := &Explanation{Detail: *detail, Check: nil}
	for _, loaded := range all {
		if loaded.Owner == finding.Plugin && loaded.Data.ID == finding.Check {
			explanation.Check = &s.checksOf(in.Plugin, in.Connection, of.Provider, []checks.LoadedCheck{loaded})[0]
			explanation.Check.Docs = s.config.Packs.CheckPackReport(finding.Plugin).Docs[finding.Check]
			break
		}
	}
	return explanation, nil
}

// Coverage answers what the checks of one connection covered and what they could not.
func (s *Service) Coverage(ctx context.Context, request string) (*CoverageAnswer, error) {
	var in connectionRequest
	ctx, err := s.admit(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	answer := coverageAnswer(s.config.Host.Coverage(in.Plugin, in.Connection))
	if browserPage(ctx) {
		// Nor which saved source it is, which a page may not list.
		for i := range answer.Sources {
			answer.Sources[i].Subjects, answer.Sources[i].Plugin, answer.Sources[i].Connection = 0, "", ""
		}
		for i := range answer.Rows {
			answer.Rows[i].Evaluated, answer.Rows[i].Fired = 0, 0
		}
	}
	return answer, nil
}

// browserPage says the caller is the page of a browser, which the audit gateway serves: it is told no value a person set
// and no count of what was found.
func browserPage(ctx context.Context) bool {
	window, _ := ctx.Value(application.WindowKey).(application.Window)
	return invocation.IsBrowserPage(window)
}

// ListChecks answers the loaded checks of a connection's plugin, as the connection runs them.
func (s *Service) ListChecks(ctx context.Context, request string) (*ChecksAnswer, error) {
	var in checksRequest
	ctx, err := s.admit(ctx, request, &in)
	if err != nil {
		return nil, err
	}
	var loaded []checks.LoadedCheck
	for _, one := range s.config.Engine.Checks() {
		if one.Owner == in.Plugin {
			loaded = append(loaded, one)
		}
	}
	provider := ""
	for _, one := range s.config.Host.Watched() {
		if one.PluginID == in.Plugin && one.Connection == in.Connection {
			provider = one.Provider
		}
	}
	// And the checks of the plugins that the connection's lends to, for its provider.
	lenders := s.config.Host.Lenders(in.Plugin, in.Connection)
	for _, one := range s.config.Engine.Checks() {
		if slices.Contains(lenders, one.Owner) && one.Data.Target.Provider == provider {
			loaded = append(loaded, one)
		}
	}
	report := s.config.Packs.CheckPackReport(in.Plugin)
	answer := &ChecksAnswer{
		Checks: s.checksOf(in.Plugin, in.Connection, provider, loaded), Unreadable: s.config.Settings.Damaged(in.Plugin, in.Connection),
		NotLoaded: make([]NotLoaded, len(report.Refusals)),
	}
	for i, refused := range report.Refusals {
		answer.NotLoaded[i] = NotLoaded{Check: refused.Check, Field: refused.Field, Message: refused.Message}
	}
	for i := range answer.Checks {
		if !in.WithoutDocs {
			from := report
			if by := answer.Checks[i].By; by != "" {
				from = s.config.Packs.CheckPackReport(by)
			}
			answer.Checks[i].Docs = from.Docs[answer.Checks[i].ID]
		}
	}
	if browserPage(ctx) {
		for i := range answer.Checks {
			answer.Checks[i].Params = nil
		}
	}
	return answer, nil
}

// detail finds a finding of a connection that is served, live or resolved.
func (s *Service) detail(in findingRequest) (*Detail, *checks.Finding, resource.CheckWatched, error) {
	for _, one := range s.config.Host.Watched() {
		if one.PluginID != in.Plugin || one.Connection != in.Connection {
			continue
		}
		var query checks.Query
		query.Connection, query.ID = one.ID, in.ID
		for _, state := range []checks.State{"", checks.StateResolved} {
			query.State = state
			if found := s.config.Engine.Findings(query); found.Len() != 0 {
				return detailAnswer(one, found.At(0)), found.At(0), one, nil
			}
		}
	}
	var none resource.CheckWatched
	return nil, nil, none, errNotFound()
}

// checksOf says what each of the checks is on a connection, reading the settings once. An empty provider is one that is
// not known.
func (s *Service) checksOf(pluginID, connection, provider string, loaded []checks.LoadedCheck) []Check {
	infos := make([]checks.CheckInfo, len(loaded))
	for i := range loaded {
		infos[i] = checks.CheckInfo{ID: loaded[i].Data.ID, Maturity: loaded[i].Data.Maturity}
	}
	chosen := s.config.Host.CheckSettings(pluginID, connection, infos)
	answers := make([]Check, len(loaded))
	for i := range loaded {
		answers[i] = checkAnswer(loaded[i], chosen[i], provider)
		answers[i].By = lentTo(pluginID, loaded[i].Owner)
	}
	return answers
}

func checkAnswer(loaded checks.LoadedCheck, chosen checks.CheckSettings, provider string) Check {
	data := loaded.Data
	var refusals []string
	if provider != "" && data.Target.Provider != provider {
		refusals = append(refusals, "provider")
	}
	if !loaded.Accepts(chosen.Params) {
		refusals = append(refusals, "params")
	}
	defaults := make(map[string]json.RawMessage, len(data.Params))
	for name, param := range data.Params {
		if len(param.Default) != 0 {
			defaults[name] = param.Default
		}
	}
	params := maps.Clone(defaults)
	maps.Copy(params, chosen.Params)
	effective := data.Severity
	if chosen.Severity != severity.Severity("") {
		effective = chosen.Severity
	}
	return Check{
		ID: data.ID, Version: data.Version, Title: data.Title, Description: data.Description, Category: string(data.Category),
		Class: data.Class, Maturity: string(data.Maturity), Enabled: chosen.Enabled, Severity: string(effective),
		DeclaredSeverity: string(data.Severity), Params: params, Defaults: defaults, Refusals: refusals,
		Type: data.Target.Type, Needs: needsOf(data), Clock: data.Clock, ParamsSchema: schemaOf(data),
	}
}

// needsOf is what a check reads beyond the facts of its object, ordered by name.
func needsOf(data check.Check) []string {
	needs := make([]string, 0, len(data.Needs)+len(data.Bind))
	for _, need := range data.Needs {
		needs = append(needs, string(need))
	}
	for _, binding := range data.Bind {
		if kind, ok := binding.Kind(); ok {
			needs = append(needs, string(kind))
		}
	}
	slices.Sort(needs)
	return slices.Compact(needs)
}

func schemaOf(data check.Check) json.RawMessage {
	if len(data.Params) == 0 {
		return nil
	}
	properties := make(map[string]sdkaction.SchemaProperty, len(data.Params))
	for name, param := range data.Params {
		properties[name] = param.Schema
	}
	// A loaded check holds admitted schemas, which always encode.
	//nolint:errchkjson,exhaustruct // See above, and an input of parameters declares no more than these.
	encoded, _ := json.Marshal(sdkaction.Schema{Properties: properties, AdditionalProperties: new(false)})
	return encoded
}

func detailAnswer(of resource.CheckWatched, f *checks.Finding) *Detail {
	detail := &Detail{
		Finding: findingAnswer(of, f),
		Subject: Subject{Route: routeOf(of), Reference: f.Reference, Part: f.Part},
		// Never null to a window.
		Transitions: make([]Transition, len(f.Transitions)),
		Evidence:    make([]Evidence, len(f.Evidence)),
	}
	for i, step := range f.Transitions {
		detail.Transitions[i] = Transition{Kind: string(step.Kind), At: step.At}
	}
	for i, item := range f.Evidence {
		detail.Evidence[i] = Evidence{Name: item.Name, Value: item.Value, Reason: string(item.Reason)}
	}
	return detail
}

func coverageAnswer(coverage resource.CheckConnectionCoverage) *CoverageAnswer {
	engine := coverage.Engine
	answer := &CoverageAnswer{
		Off: coverage.Off, Unread: string(coverage.Unread), Passes: engine.Passes, Stale: engine.Stale,
		Types:       make([]TypeCoverage, len(coverage.Types)),
		Skipped:     make([]SkippedType, len(coverage.Skipped)),
		TurnedOff:   append([]string{}, coverage.TurnedOff...),
		Absent:      append([]string{}, coverage.Absent...),
		Dimensions:  make([]TypeDimensions, len(coverage.Dimensions)),
		Rows:        make([]CoverageRow, len(engine.Rows)),
		Quarantines: make([]Quarantine, len(engine.Quarantines)),
		Sources:     make([]SourceCoverage, len(coverage.Sources)),
		NotRun:      make([]NotRun, min(len(coverage.NotRun), maxNotRun)),
	}
	for i, one := range coverage.NotRun[:len(answer.NotRun)] {
		answer.NotRun[i] = NotRun{Type: one.Type, Check: one.Check, Plugin: one.Plugin, Reason: string(one.Reason)}
	}
	for i := range coverage.Sources {
		source := &coverage.Sources[i]
		answer.Sources[i] = SourceCoverage{
			Check: source.Check, Binding: source.Binding, Kind: string(source.Kind), Reason: string(source.Reason),
			Subjects: source.Subjects, Since: source.Since, Plugin: source.Plugin, Connection: source.Connection,
		}
	}
	for i, typ := range coverage.Types {
		answer.Types[i] = TypeCoverage{Type: typ.Type, Reason: string(typ.Reason)}
	}
	for i, typ := range coverage.Dimensions {
		answer.Dimensions[i] = TypeDimensions{Type: typ.Type, Names: append([]string{}, typ.Names...)}
	}
	for i, skip := range coverage.Skipped {
		answer.Skipped[i] = SkippedType{Type: skip.Type, Checks: skip.Checks}
	}
	for i := range engine.Rows {
		row := &engine.Rows[i]
		unknown := make(map[string]uint64, len(row.Unknown))
		for reason, count := range row.Unknown {
			unknown[string(reason)] = count
		}
		answer.Rows[i] = CoverageRow{
			Type: row.Type, Check: row.Check, Evaluated: row.Evaluated, Fired: row.Fired, Cleared: row.Cleared,
			Unknown: unknown, Skipped: row.Skipped, EvidenceErrors: row.EvidenceErrors, Quarantined: row.Quarantined,
			Refused: slices.Clone(row.Refused), First: row.First,
		}
	}
	for i, held := range engine.Quarantines {
		answer.Quarantines[i] = Quarantine{Check: held.Check, Cause: string(held.Cause), At: held.At}
	}
	return answer
}
