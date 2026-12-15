package resource

// endLingers closes every session that lingers, as the end of the linger would: a host that is torn down at the end of a test keeps none, and a test under a synctest bubble that
// ended with one would be a bubble with a goroutine that waits for a time that no longer moves. A test that asks whether a session closes once its last reader is gone, and is not
// about the linger, calls it where it waits; one that is about the linger moves the time of its bubble instead (source_linger_test.go).
func endLingers(ctrl *controller) {
	sc := ctrl.sources
	sc.mu.Lock()
	var closing []*sourceSession
	for _, s := range sc.sessions {
		if s.lingering != nil {
			closing = append(closing, s)
		}
	}
	for _, s := range closing {
		sc.removeSessionLocked(s)
	}
	sc.mu.Unlock()
	sc.closeSessions(closing)
}
