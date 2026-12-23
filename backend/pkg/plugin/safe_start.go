package plugin

// SetSafeStart makes the manager's Initialize load no plugin and start no dev server: the launch the person chose after a crash
// loop (plans/05 section 2.5). Installed plugins, their state and their enabled flags are left as they are, so the next launch
// starts them again. Call it before Initialize.
func SetSafeStart(manager Manager, on bool) {
	if pm, ok := manager.(*pluginManager); ok {
		pm.safeStart.Store(on)
	}
}

// OnBuiltinBindingChange has changed told of the plugin each time a binding of a built-in's credential slot is saved or
// cleared, so that what was read with the credential before is not shown again. It must be called before plugin
// operations begin; the manager holds no lock of its own while it calls changed.
func OnBuiltinBindingChange(manager Manager, changed func(pluginID string)) {
	if pm, ok := manager.(*pluginManager); ok {
		pm.builtinBindingChanged = changed
	}
}
