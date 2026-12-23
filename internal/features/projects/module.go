// Package projects is the Projects feature (docs/design/projects.md):
// projects, folders of planned work items (Markdown files with a status: the
// project's backlog) for one or more repositories, and Delegate, which turns
// an item into agent tasks whose progress moves the item's status. The file format, loading, status
// rewriting and URL matching are pure and tested without Flint; the agent
// tasks come through feature.Host. The frontend half is
// frontend/src/features/projects.
//
// A project is only such a folder. The folders open in the window are
// workspace folders (roots), and the one the user works in is the active
// folder.
//
// Nothing in a project runs by itself: opening one reads files, and only the
// user's Delegate starts agents, never in a folder in Restricted Mode. The
// one start without a click at that moment is a waiting start the user asked
// for with Start When Ready, which Flint makes with every check of Delegate.
// The one thing written without a click is an item in todo for an issue with
// a label the user asked to be proposed (issuewatch.go).
package projects

import (
	"context"

	"github.com/wailsapp/wails/v3/pkg/application"

	"flint/internal/feature"
	"flint/internal/settings"
)

// ID is the feature's id, also its key under settings.json's features.enabled.
const ID = "projects"

// Module declares the feature (listed in package main's features.go).
var Module = feature.Module{
	ID:       ID,
	Optional: true,
	State:    []string{stateProjects, stateCheckouts, stateTasks, stateWaiting, stateReported, stateIssueWatches},
	// projectIssues: Report to Issue… and the size of an import.
	Settings: []settings.AnySection{IssuesSection},
	New: func(h feature.Host) feature.Instance {
		api := newAPI(h)
		return feature.Instance{
			Services:   []application.Service{application.NewService(api)},
			AgentTools: api.agentTools,
			// flint project … (cli.go).
			CLI:          api.cliCommands(),
			TasksChanged: api.tasksChanged,
			// The project context every item's agent gets, when its chat starts.
			TaskContext: api.taskContext,
			// The projects a coordinator's folder is in, and their items'
			// agent tasks, whose workflow runs it may then reach.
			FolderProjects: api.folderProjects,
			// A waiting start that failed for a checkout's trust or a
			// missing workspace folder may go now, and a project's labels are
			// looked at again.
			RootsChanged: func() {
				api.kickStarter()
				api.kickProposer()
			},
			Start: func(ctx context.Context) {
				api.tasksChanged() // tasks may have moved on while Flint was closed
				go api.watch(ctx)
				go api.starter(ctx)
				go api.proposer(ctx)
			},
			SettingsChanged: func(prev, next settings.Settings) {
				if IssuesSection.Get(prev).WatchMinutes != IssuesSection.Get(next).WatchMinutes {
					api.kickProposer()
				}
			},
			Close: api.clones.closeAll,
		}
	},
}
