package viewdata

// retainedControl refuses retention of data from a retired revision, even
// when the producer marks it as a denial or labels it a reset.
func (item *Item) retainedControl() bool {
	return (item.Retained || item.Event.Kind == KindReset) && !item.Event.carriesData()
}

// A status can disclose a population even without rows. Only a control with
// no such information may bypass admission or survive its view's retirement.
func (e *Event) carriesData() bool {
	if e.HasRows() {
		return true
	}
	// Even a failed first run reveals the result of an action. Only the arm's bare
	// membership denial may outlive the reader without another admission.
	if state := e.State; state != nil && (state.Coverage != CoverageUnknown || state.Truncated != TruncationNone ||
		!state.AsOf.IsZero() || state.Phase == PhaseNotFound || state.Phase == PhaseReplaced ||
		state.Source.Owner == OwnerActions && state.Phase != PhaseDenied) {
		return true
	}
	// Source denials explicitly say the population is unknown.
	status := e.Status
	return status != nil && (status.Coverage != nil || status.Count.Value != nil || status.Count.Kind != "" && status.Count.Kind != "unknown")
}
