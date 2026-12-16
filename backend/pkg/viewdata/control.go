package viewdata

// retainedControl refuses retention of data from a retired revision, even
// when the producer marks it as a denial or labels it a reset.
func (item *Item) retainedControl() bool {
	if !item.Retained && item.Event.Kind != KindReset || item.Event.HasRows() {
		return false
	}
	status := item.Event.Status
	if status == nil {
		return true
	}
	// Source denials explicitly say the population is unknown.
	return status.Coverage == nil && status.Count.Value == nil && (status.Count.Kind == "" || status.Count.Kind == "unknown")
}
