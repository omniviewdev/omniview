package main

import (
	"fmt"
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

// endsWithConnection words the terminals and port forwards that the end of a connection ends.
func endsWithConnection(terminals, forwards interface{ CountSessions(string, string) int }) func(string, string) string {
	return func(plugin, connection string) string {
		var ends []string
		for _, kind := range []struct {
			count int
			noun  string
		}{{terminals.CountSessions(plugin, connection), "terminal"}, {forwards.CountSessions(plugin, connection), "port forward"}} {
			switch kind.count {
			case 0:
			case 1:
				ends = append(ends, "1 "+kind.noun)
			default:
				ends = append(ends, fmt.Sprintf("%d %ss", kind.count, kind.noun))
			}
		}
		return strings.Join(ends, ", ")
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
