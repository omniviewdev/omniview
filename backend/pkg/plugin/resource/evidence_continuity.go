package resource

// SetEvidenceContinuityBarrier installs a native host listener, never a Wails
// method. The listener may retire evidence work but must not call back into
// the resource controller. It receives no provider data or claim of a restore.
func (c *controller) SetEvidenceContinuityBarrier(barrier func(pluginID, connection string)) {
	if barrier == nil {
		c.evidenceContinuityBarrier.Store(nil)
		return
	}
	c.evidenceContinuityBarrier.Store(&barrier)
}

// Caller holds pluginsMu. A configuration retirement is itself a gap for
// existing evidence views, regardless of whether the apparent identity repeats.
func (c *controller) recordEvidenceGapLocked(pluginID, connection string) {
	if barrier := c.evidenceContinuityBarrier.Load(); barrier != nil {
		(*barrier)(pluginID, connection)
	}
}

// Caller holds the source session lock. A retired stream cannot affect the
// replacement route, even if its terminal frame arrives late.
func (s *sourceSession) recordEvidenceGapLocked() {
	c := s.coordinator.ctrl
	barrier := c.evidenceContinuityBarrier.Load()
	if barrier == nil {
		return
	}
	c.pluginsMu.RLock()
	defer c.pluginsMu.RUnlock()
	if c.currentGenerationLocked(s.ctx, s.pluginID, s.pluginGeneration) == nil {
		(*barrier)(s.pluginID, s.target.Route.Connection)
	}
}
