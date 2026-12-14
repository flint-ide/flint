//go:build !headless && !gio

package main

import (
	"fmt"

	"github.com/wailsapp/wails/v3/pkg/application"

	"flint/internal/features/database"
	"flint/internal/features/extensions"
	"flint/internal/features/projects"
	"flint/internal/features/todo"
	"flint/internal/features/update"
	"flint/internal/features/workflows"
)

// wailsServices binds the App's services (services.go) to Wails, in their
// order.
func wailsServices(values []any) ([]application.Service, error) {
	out := make([]application.Service, 0, len(values))
	for _, v := range values {
		s, err := wailsService(v)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

// wailsService wraps one service value. Every service type has its own case:
// application.NewService is generic, and the bindings generator (wails3
// generate bindings) finds the bound types only through calls to it with a
// concrete type, so a new API (or a feature module's) gets a line here.
// TestWailsServicesBindEveryService fails when one is missing.
func wailsService(v any) (application.Service, error) {
	switch s := v.(type) {
	case *WorkspaceAPI:
		return application.NewService(s), nil
	case *SearchAPI:
		return application.NewService(s), nil
	case *ScratchAPI:
		return application.NewService(s), nil
	case *TerminalAPI:
		return application.NewService(s), nil
	case *MachinesAPI:
		return application.NewService(s), nil
	case *RemoteWorkspaceAPI:
		return application.NewService(s), nil
	case *RunAPI:
		return application.NewService(s), nil
	case *DebugAPI:
		return application.NewService(s), nil
	case *ProfileAPI:
		return application.NewService(s), nil
	case *AppAPI:
		return application.NewService(s), nil
	case *SessionAPI:
		return application.NewService(s), nil
	case *GitAPI:
		return application.NewService(s), nil
	case *AgentAPI:
		return application.NewService(s), nil
	case *LSPAPI:
		return application.NewService(s), nil
	case *AgentChatAPI:
		return application.NewService(s), nil
	case *PromptsAPI:
		return application.NewService(s), nil
	case *AgentDefsAPI:
		return application.NewService(s), nil
	case *EditorContextAPI:
		return application.NewService(s), nil
	case *DiffAPI:
		return application.NewService(s), nil
	case *HTTPAPI:
		return application.NewService(s), nil
	case *PreviewAPI:
		return application.NewService(s), nil
	case *SettingsAPI:
		return application.NewService(s), nil
	case *GitHubAPI:
		return application.NewService(s), nil
	case *AccountsAPI:
		return application.NewService(s), nil
	case *TaskAPI:
		return application.NewService(s), nil
	case *UsageAPI:
		return application.NewService(s), nil
	case *ImportAPI:
		return application.NewService(s), nil
	case *AlertsAPI:
		return application.NewService(s), nil
	case *DiagnosticsAPI:
		return application.NewService(s), nil
	case *CompletionsAPI:
		return application.NewService(s), nil
	// The feature modules' (features.go).
	case *database.API:
		return application.NewService(s), nil
	case *todo.API:
		return application.NewService(s), nil
	case *update.API:
		return application.NewService(s), nil
	case *extensions.API:
		return application.NewService(s), nil
	case *projects.API:
		return application.NewService(s), nil
	case *workflows.API:
		return application.NewService(s), nil
	}
	return application.Service{}, fmt.Errorf("service %T has no case in wailsService", v)
}
