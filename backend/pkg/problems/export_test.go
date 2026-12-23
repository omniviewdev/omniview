package problems

// waits says that the timer is armed.
func (r *Registry) waits() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.timer != nil
}

// histories is how many records have clears that still count.
func (r *Registry) histories() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.history)
}
