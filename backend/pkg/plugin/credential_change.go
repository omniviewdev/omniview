package plugin

// The hook of the changes of the credential records. Every write of them is made while one of their gates is held: the write
// is noted where it is made (noteChange), and the hook runs when the last gate is left, so that it never runs under a lock of
// the records.

// OnCredentialChange installs the hook of resource.CredentialFactsSource. It is set before plugin operations begin, and a
// manager with no credential records has nothing that changes.
func (pm *pluginManager) OnCredentialChange(hook func()) {
	if stored := pm.credentialBinds.stored; stored != nil {
		stored.records.onChange(hook)
	}
}

// credentialDeclarationsChanged tells the hook that a plugin's declarations were bound or unbound. It is called with no lock held.
func (pm *pluginManager) credentialDeclarationsChanged() {
	if stored := pm.credentialBinds.stored; stored != nil {
		stored.records.noteChange()
		stored.records.announceChange()
	}
}

func (c *CredentialRecords) onChange(hook func()) {
	c.changed = hook
	c.mu.left, c.writes.left = c.announceChange, c.announceChange
}

// noteChange notes that the records may have changed. It is called for a write whatever the store answered: a write that
// failed may have been made in part.
func (c *CredentialRecords) noteChange() { c.dirty.Store(true) }

// announceChange runs the hook when a change was noted and no gate of the records is held: whoever leaves the last one
// finds it.
func (c *CredentialRecords) announceChange() {
	if c.changed == nil || c.mu.held() || c.writes.held() {
		return
	}
	if c.dirty.CompareAndSwap(true, false) {
		c.changed()
	}
}
