package main

// services are the APIs the UI calls, Flint's own and then the feature
// modules' (features.go), as plain values: pointers to the structs whose
// exported methods the frontend calls through frontend/bindings. A UI host
// binds them (wailsServices for the window), in this order; it starts the App
// itself first (App.startup), as the Wails lifecycle service does.
func (a *App) services() []any {
	gitAPI := &GitAPI{app: a}
	lspAPI := &LSPAPI{app: a}
	lspAPI.wire()
	return append([]any{
		&WorkspaceAPI{app: a},
		&SearchAPI{app: a},
		&ScratchAPI{app: a},
		&TerminalAPI{app: a},
		&MachinesAPI{app: a},
		&RemoteWorkspaceAPI{app: a},
		&RunAPI{app: a},
		&DebugAPI{app: a},
		&ProfileAPI{app: a},
		&AppAPI{app: a},
		&SessionAPI{app: a},
		gitAPI,
		&AgentAPI{app: a, git: gitAPI},
		lspAPI,
		&AgentChatAPI{app: a},
		&PromptsAPI{app: a, git: gitAPI},
		&AgentDefsAPI{app: a},
		&EditorContextAPI{app: a},
		&DiffAPI{},
		&HTTPAPI{app: a},
		&PreviewAPI{app: a},
		&SettingsAPI{app: a},
		&GitHubAPI{app: a, git: gitAPI, gh: a.github},
		&AccountsAPI{app: a},
		&TaskAPI{app: a, git: gitAPI, pr: a.github},
		&UsageAPI{app: a},
		&ImportAPI{app: a},
		newAlertsAPI(a),
		&DiagnosticsAPI{app: a},
		newCompletionsAPI(a),
	}, a.features.Services()...)
}
