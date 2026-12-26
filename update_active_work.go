package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/exec"
	pluginlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/networker"
)

// Kinds of ActiveWork.
const (
	activeWorkTerminal    = "terminal"
	activeWorkLogStream   = "log-stream"
	activeWorkPortForward = "port-forward"
	activeWorkTask        = "task"
	activeWorkUnknown     = "unknown"
)

// activeWorkLister lists work that a restart would end. A listing that fails
// becomes an "unknown" entry, so the restart still asks for confirmation.
func activeWorkLister(
	execController exec.Controller,
	logsController pluginlogs.Controller,
	networkerController networker.Controller,
	activityService *activity.Service,
	endings *actions.Endings,
) func() []ActiveWork {
	return func() []ActiveWork {
		work := []ActiveWork{}
		work = append(work, activeTerminals(execController)...)
		work = append(work, activeLogStreams(logsController)...)
		work = append(work, activePortForwards(networkerController)...)
		return append(work, activeTasks(activityService, endings)...)
	}
}

func unconfirmedWork(what string, err error) []ActiveWork {
	return []ActiveWork{{Kind: activeWorkUnknown, Description: fmt.Sprintf("Omniview could not confirm that no %s are running: %v", what, err)}}
}

func activeTerminals(controller exec.Controller) []ActiveWork {
	sessions, err := controller.ListSessions()
	if err != nil {
		return unconfirmedWork("terminals", err)
	}
	work := make([]ActiveWork, 0, len(sessions))
	for _, session := range sessions {
		description := "Terminal session " + session.ID
		if len(session.Command) > 0 {
			description = "Terminal: " + strings.Join(session.Command, " ")
		}
		work = append(work, ActiveWork{Kind: activeWorkTerminal, Description: description})
	}
	return work
}

func activeLogStreams(controller pluginlogs.Controller) []ActiveWork {
	sessions, err := controller.ListSessions()
	if err != nil {
		return unconfirmedWork("log streams", err)
	}
	work := make([]ActiveWork, 0, len(sessions))
	for _, session := range sessions {
		work = append(work, ActiveWork{Kind: activeWorkLogStream, Description: "Log stream: " + session.ResourceID})
	}
	return work
}

func activePortForwards(controller networker.Controller) []ActiveWork {
	sessions, err := controller.ListAllPortForwardSessions()
	if err != nil {
		return unconfirmedWork("port forwards", err)
	}
	work := make([]ActiveWork, 0, len(sessions))
	for _, session := range sessions {
		work = append(work, ActiveWork{Kind: activeWorkPortForward, Description: fmt.Sprintf("Port forward: localhost:%d → %d", session.LocalPort, session.RemotePort)})
	}
	return work
}

// endsWith counts what an end cuts off beside its operations and the unsaved changes: the terminals and port forwards of a connection, and
// for a quit, which names neither plugin nor connection, all of them and the questions that are open. quitAsks says whether this system's
// quit asks about those.
func endsWith(terminals, forwards interface{ CountSessions(string, string) int }, questions func() int, quitAsks bool) func(string, string) actions.AlsoEnds {
	return func(plugin, connection string) actions.AlsoEnds {
		quit := plugin == "" && connection == ""
		if quit && !quitAsks {
			return nil
		}
		ends := actions.AlsoEnds{
			{Noun: "terminal", Count: terminals.CountSessions(plugin, connection)},
			{Noun: "port forward", Count: forwards.CountSessions(plugin, connection)},
		}
		if quit {
			ends = append(ends, actions.AlsoEnd{Noun: "open question", Count: questions()})
		}
		return ends
	}
}

// activeTasks leaves out the operations that the host asks about itself before a restart (UpdateService.Restart).
func activeTasks(service *activity.Service, endings *actions.Endings) []ActiveWork {
	asked := make(map[string]bool)
	for _, op := range endings.Running(actions.EndScope{PluginID: "", ConnectionID: ""}) {
		asked[op.ID] = true
	}
	var work []ActiveWork
	for _, record := range service.Snapshot().Records {
		if record.Task == nil || asked[record.ID] {
			continue
		}
		switch record.Task.State {
		case "starting", "running", "paused":
			description := record.Presentation.Title
			if description == "" {
				description = record.ID
			}
			work = append(work, ActiveWork{Kind: activeWorkTask, Description: description})
		}
	}
	return work
}

// restartNamed is what the question of "Restart to update" has named of what ends: its list of active work holds the terminals and port
// forwards, and no open question.
func restartNamed(ends actions.AlsoEnds) actions.AlsoEnds {
	return slices.DeleteFunc(ends, func(kind actions.AlsoEnd) bool { return kind.Noun == "open question" })
}
