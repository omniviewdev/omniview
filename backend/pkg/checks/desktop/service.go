package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"

	"github.com/omniviewdev/omniview/backend/pkg/checks"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
)

// Windows admits the window that makes a call. [invocation.AuthenticatedWindows] implements it.
type Windows interface {
	AdmitCaller(ctx context.Context) (invocation.WindowIdentity, *invocation.Scope, error)
}

// Engine is what the service reads of the checks engine.
type Engine interface {
	Findings(query checks.Query) checks.Snapshot
	Checks() []checks.LoadedCheck
}

// Host is what the service asks about connections. [resource.CheckHost] implements it.
type Host interface {
	Watched() []resource.CheckWatched
	Coverage(pluginID, connection string) resource.CheckConnectionCoverage
	CheckSettings(pluginID, connection string, info checks.CheckInfo) checks.CheckSettings
}

// Config is what the service stands on. Every member is required.
type Config struct {
	Engine  Engine
	Host    Host
	Windows Windows
	// Events tells the windows that findings changed. The service stops it when it shuts down.
	Events *Events
}

// Service is the Wails service of checks. Each exported method is bound to the page.
type Service struct{ config Config }

// New returns the service over the ports of config.
func New(config Config) (*Service, error) {
	if config.Engine == nil || config.Host == nil || config.Windows == nil || config.Events == nil {
		return nil, errors.New("checks: the window service needs an engine, its host, windows and what sends an event")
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
	if err := s.admit(ctx, request, &in); err != nil {
		return nil, err
	}
	watched := s.config.Host.Watched()
	query, limit, err := in.query(watched)
	if err != nil {
		return nil, err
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
	for f := range s.config.Engine.Findings(query).All() {
		one, ok := served[f.Connection]
		if !ok {
			continue
		}
		if len(answer.Findings) == limit {
			from := served[last.Connection]
			answer.Next = cursorOf(from.PluginID, from.Connection, last)
			break
		}
		answer.Findings = append(answer.Findings, findingAnswer(one, f))
		last = f
	}
	return answer, nil
}

// Get answers one finding with its subject, its transitions and its evidence.
func (s *Service) Get(ctx context.Context, request string) (*Detail, error) {
	var in findingRequest
	if err := s.admit(ctx, request, &in); err != nil {
		return nil, err
	}
	detail, _, err := s.detail(in)
	return detail, err
}

// Explain answers one finding and the check it came from.
func (s *Service) Explain(ctx context.Context, request string) (*Explanation, error) {
	var in findingRequest
	if err := s.admit(ctx, request, &in); err != nil {
		return nil, err
	}
	detail, finding, err := s.detail(in)
	if err != nil {
		return nil, err
	}
	explanation := &Explanation{Detail: *detail, Check: nil}
	for _, loaded := range s.config.Engine.Checks() {
		if loaded.Owner == finding.Plugin && loaded.Data.ID == finding.Check {
			check := s.check(in.Plugin, in.Connection, loaded)
			explanation.Check = &check
			break
		}
	}
	return explanation, nil
}

// Coverage answers what the checks of one connection covered and what they could not.
func (s *Service) Coverage(ctx context.Context, request string) (*CoverageAnswer, error) {
	var in connectionRequest
	if err := s.admit(ctx, request, &in); err != nil {
		return nil, err
	}
	return coverageAnswer(s.config.Host.Coverage(in.Plugin, in.Connection)), nil
}

// ListChecks answers the loaded checks of a connection's plugin, as the connection runs them.
func (s *Service) ListChecks(ctx context.Context, request string) (*ChecksAnswer, error) {
	var in connectionRequest
	if err := s.admit(ctx, request, &in); err != nil {
		return nil, err
	}
	answer := &ChecksAnswer{Checks: make([]Check, 0)}
	for _, loaded := range s.config.Engine.Checks() {
		if loaded.Owner == in.Plugin {
			answer.Checks = append(answer.Checks, s.check(in.Plugin, in.Connection, loaded))
		}
	}
	return answer, nil
}

// detail finds a finding of a connection that is served, live or resolved.
func (s *Service) detail(in findingRequest) (*Detail, *checks.Finding, error) {
	for _, one := range s.config.Host.Watched() {
		if one.PluginID != in.Plugin || one.Connection != in.Connection {
			continue
		}
		var query checks.Query
		query.Connection, query.ID = one.ID, in.ID
		for _, state := range []checks.State{"", checks.StateResolved} {
			query.State = state
			if found := s.config.Engine.Findings(query); found.Len() != 0 {
				return detailAnswer(one, found.At(0)), found.At(0), nil
			}
		}
	}
	return nil, nil, errNotFound()
}

func (s *Service) check(pluginID, connection string, loaded checks.LoadedCheck) Check {
	data := loaded.Data
	chosen := s.config.Host.CheckSettings(pluginID, connection, checks.CheckInfo{ID: data.ID, Maturity: data.Maturity})
	params := make(map[string]json.RawMessage, len(data.Params))
	for name, param := range data.Params {
		if len(param.Default) != 0 {
			params[name] = json.RawMessage(param.Default)
		}
	}
	maps.Copy(params, chosen.Params)
	effective := data.Severity
	if chosen.Severity != severity.Severity("") {
		effective = chosen.Severity
	}
	return Check{
		ID: data.ID, Version: data.Version, Title: data.Title, Description: data.Description, Category: string(data.Category),
		Class: data.Class, Maturity: string(data.Maturity), Enabled: chosen.Enabled, Severity: string(effective),
		DeclaredSeverity: string(data.Severity), Params: params,
	}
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
		Rows:        make([]CoverageRow, len(engine.Rows)),
		Quarantines: make([]Quarantine, len(engine.Quarantines)),
	}
	for i, typ := range coverage.Types {
		answer.Types[i] = TypeCoverage{Type: typ.Type, Reason: string(typ.Reason)}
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
			Refused: slices.Clone(row.Refused),
		}
	}
	for i, held := range engine.Quarantines {
		answer.Quarantines[i] = Quarantine{Check: held.Check, Cause: string(held.Cause), At: held.At}
	}
	return answer
}
