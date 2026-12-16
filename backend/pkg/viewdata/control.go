package viewdata

// The two controls below put the budget of a window where the scenario of a test of its views begins: a view says that it is degraded when its window is over its budget, and a test of
// that, which runs real views on a delivery it can move, needs the window over it without sending it the bytes that would bring it there. The host never calls them.

// SetOverBudget puts the owner's window over its budget (its interval widened a step), or within it. It leaves the bytes the window has used as they are.
func (d *Delivery) SetOverBudget(owner string, over bool) {
	q := d.queueOf(owner)
	if over {
		q.level.Store(sourceOverBudget)
		return
	}
	q.level.Store(sourceWithinBudget)
}

// SpendBurst empties the budget of the owner's window: what it is told next waits for the budget to fill.
func (d *Delivery) SpendBurst(owner string) {
	q := d.queueOf(owner)
	q.mu.Lock()
	q.budget.take(q.budget.burst)
	q.mu.Unlock()
}
