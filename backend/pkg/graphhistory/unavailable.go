package graphhistory

import "context"

// NewUnavailable returns a backend that serves nothing and says why. Its Info answers with Available false and the
// reason, every read and every maintenance call returns an error that matches [ErrUnavailable], and its sink
// discards what it is given and returns the same error. The host uses it when a history cannot be opened, so that every
// caller meets one typed answer and none meets a nil.
func NewUnavailable(reason Reason) Backend { return unavailable{reason: reason} }

type unavailable struct{ reason Reason }

var _ Backend = unavailable{reason: ""}

func (u unavailable) err() error { return Unavailable(u.reason) }

func (u unavailable) Info(context.Context) (Info, error) {
	var info Info
	info.Reason = u.reason
	info.Horizons = []Horizon{}
	info.Environments = []EnvironmentUsage{}
	info.Settings = []Setting{}
	return info, nil
}

func (u unavailable) History(context.Context, HistoryQuery) (HistoryResult, error) {
	return HistoryResult{}, u.err()
}

func (u unavailable) ActionRuns(context.Context, ActionRunsQuery) (ActionRunsResult, error) {
	return ActionRunsResult{}, u.err()
}

func (u unavailable) PopulationActionRuns(context.Context, PopulationActionRunsQuery) (PopulationActionRunsResult, error) {
	return PopulationActionRunsResult{}, u.err()
}

func (u unavailable) Neighbourhood(context.Context, NeighbourhoodQuery) (NeighbourhoodResult, error) {
	return NeighbourhoodResult{}, u.err()
}

func (u unavailable) Path(context.Context, PathQuery) (PathResult, error) {
	return PathResult{}, u.err()
}

func (u unavailable) Find(context.Context, FindQuery) (FindResult, error) {
	return FindResult{}, u.err()
}

func (u unavailable) Count(context.Context, CountQuery) (CountResult, error) {
	return CountResult{}, u.err()
}

func (u unavailable) Tally(context.Context, TallyQuery) (TallyResult, error) {
	return TallyResult{}, u.err()
}

func (u unavailable) Linked(context.Context, LinkedQuery) (LinkedResult, error) {
	return LinkedResult{}, u.err()
}

func (u unavailable) Changes(context.Context, ChangesQuery) (ChangesResult, error) {
	return ChangesResult{}, u.err()
}

func (u unavailable) Diff(context.Context, DiffQuery) (DiffResult, error) {
	return DiffResult{}, u.err()
}

func (u unavailable) PopulationChanges(context.Context, PopulationChangesQuery) (ChangesResult, error) {
	return ChangesResult{}, u.err()
}

func (u unavailable) KeyChanges(context.Context, KeyChangesQuery) (KeyChangesResult, error) {
	return KeyChangesResult{}, u.err()
}

func (u unavailable) Coverage(context.Context, CoverageQuery) (CoverageResult, error) {
	return CoverageResult{}, u.err()
}

func (u unavailable) Statement(context.Context, StatementQuery) (StatementResult, error) {
	return StatementResult{}, u.err()
}

func (u unavailable) Catalog(context.Context, CatalogQuery) (CatalogResult, error) {
	return CatalogResult{}, u.err()
}

func (u unavailable) EnsureEnvironment(context.Context, EnvironmentSpec) (Environment, error) {
	return "", u.err()
}

func (u unavailable) SetKeyLinkRules(context.Context, []KeyLinkRule) error { return u.err() }

func (u unavailable) RecordActionRun(context.Context, ActionRun) error { return u.err() }

func (u unavailable) BeginSnapshot(Population) error              { return u.err() }
func (u unavailable) SnapshotPart(Population, []Upsert) error     { return u.err() }
func (u unavailable) EndSnapshot(Population, bool) error          { return u.err() }
func (u unavailable) Update(Population, []Upsert, []Remove) error { return u.err() }
func (u unavailable) Reset(Population, ResetReason) error         { return u.err() }
func (u unavailable) Flush(context.Context) error                 { return nil }
func (u unavailable) Resume(context.Context) error                { return nil }
func (u unavailable) Close(context.Context) error                 { return nil }
func (u unavailable) SetEventHandler(func(Event))                 {}
func (u unavailable) SetPromptness(Promptness) error              { return u.err() }
func (u unavailable) Clock() Instant                              { return "" }

func (u unavailable) Usage(context.Context) (Usage, error) { return Usage{}, u.err() }
func (u unavailable) Expire(context.Context, ExpireRequest) (ExpireResult, error) {
	return ExpireResult{}, u.err()
}
func (u unavailable) Redact(context.Context, RedactRequest) (RedactResult, error) {
	return RedactResult{}, u.err()
}
func (u unavailable) Clear(context.Context, ClearRequest) (ClearResult, error) {
	return ClearResult{}, u.err()
}
func (u unavailable) SetCap(context.Context, CapRequest) error { return u.err() }
func (u unavailable) Compact(context.Context) error            { return u.err() }
