package repolayout

// pluginModules are the modules of backend/pkg/plugin, whose root is pluginManager.
func pluginModules() moduleRules {
	return moduleRules{
		dir:   "backend/pkg/plugin",
		roots: []string{"pluginManager", "Manager"},
		modules: []moduleSize{
			{name: "pluginLocks", methods: 2, fields: 3},
			{name: "lifecycleSpans", methods: 4, fields: 1},
			{name: "pluginFolders", methods: 1, fields: 2},
			{name: "unfinishedChanges", methods: 13, fields: 2},
			{name: "pluginRecords", methods: 66, fields: 18},
		},
		anyAllowed: nil,
		interfaces: map[string]int{},
		// They read a sync.Map, or ask what the backend of a plugin can say of its process.
		assertions: map[string]int{
			"lifecycleSpans.lifecycleCtx":      1,
			"pluginRecords.DiagnosticsTargets": 1,
			"pluginRecords.getPluginProcesses": 2,
		},
		holders: []string{
			"CompiledThemeStore",
			"CredentialService",
			"DatasourceSignIns",
			"HealthChecker",
			"PluginRefAdapter",
			"PluginReloaderAdapter",
			"ServiceWrapper",
			"ThemeService",
			"UserThemeStore",
			"WindowGranter",
			"builtinCredentialPort",
			"installOperation",
			"pluginLookup",
			"recordedGrants",
			"registrySet",
			"sharedAccess",
		},
		takers: []string{
			"BorrowersOf",
			"ConfigureActivities",
			"ConfigureHostGraph",
			"CredentialService.boundTo",
			"CredentialService.toldOfSecrets",
			"GrantProfilingWindow",
			"LendingOf",
			"NewCompiledThemeStore",
			"NewCredentialService",
			"NewDatasourceSignIns",
			"NewHealthChecker",
			"NewManager",
			"NewRegistryService",
			"NewUserThemeStore",
			"OnBoundSecretChange",
			"SetSafeStart",
			"SetTelemetryLevel",
			"SetTelemetryProfilingCohort",
			"ShowsPages",
			"compiledThemeSource.key",
			"compiledThemeSource.matchesFile",
			"compiledThemeTicket.key",
			"compiledThemeTicket.matchesSource",
			"compiledThemeTicket.stillCurrent",
			"newRegistrySet",
			"newSharedAccess",
		},
		// Most of them ask a Manager, or a controller, for more than its interface has.
		casts: 20,
		// Not recordsMu yet: the manager still writes under it.
		writeLocks: map[string]string{},
	}
}
