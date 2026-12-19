package plugin

// SetSafeStart makes the manager's Initialize load no plugin and start no dev server: the launch the person chose after a crash
// loop (plans/05 section 2.5). Installed plugins, their state and their enabled flags are left as they are, so the next launch
// starts them again. Call it before Initialize.
func SetSafeStart(manager Manager, on bool) {
	if pm, ok := manager.(*pluginManager); ok {
		pm.safeStart.Store(on)
	}
}
