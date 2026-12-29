package update

import (
	"fmt"

	"github.com/omniviewdev/omniview/backend/pkg/actions"
	"github.com/omniviewdev/omniview/backend/pkg/activity"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/exec"
	pluginlogs "github.com/omniviewdev/omniview/backend/pkg/plugin/logs"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/networker"
	"github.com/omniviewdev/omniview/backend/pkg/terminal"
	networkersdk "github.com/omniviewdev/plugin-sdk/pkg/v1/networker"
)

// Kinds of ActiveWork.
const (
	activeWorkTerminal    = "terminal"
	activeWorkLogStream   = "log-stream"
	activeWorkPortForward = "port-forward"
	activeWorkTask        = "task"
	activeWorkUnknown     = "unknown"
)

// ActiveWorkLister lists work that a restart would end. A listing that fails
// becomes an "unknown" entry, so the restart still asks for confirmation.
// onlyRunning is that of EndsWith: a restart is a quit, and asks of the same terminals.
func ActiveWorkLister(
	execController exec.Controller,
	logsController pluginlogs.Controller,
	networkerController networker.Controller,
	activityService *activity.Service,
	endings *actions.Endings,
	onlyRunning bool,
) func() []ActiveWork {
	return func() []ActiveWork {
		work := []ActiveWork{}
		work = append(work, activeTerminals(execController, onlyRunning)...)
		work = append(work, activeLogStreams(logsController)...)
		work = append(work, activePortForwards(networkerController)...)
		return append(work, activeTasks(activityService, endings)...)
	}
}

func unconfirmedWork(what string, err error) []ActiveWork {
	return []ActiveWork{{Kind: activeWorkUnknown, Description: fmt.Sprintf("Omniview could not confirm that no %s are running: %v", what, err)}}
}

func activeTerminals(controller interface{ RunningTerminals() []terminal.Named }, onlyRunning bool) []ActiveWork {
	terminals := controller.RunningTerminals()
	work := make([]ActiveWork, 0, len(terminals))
	for _, running := range terminals {
		if onlyRunning && running.AtPrompt {
			continue
		}
		work = append(work, ActiveWork{Kind: activeWorkTerminal, Description: "Terminal: " + running.Name, id: running.ID})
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

func activePortForwards(controller interface {
	RunningPortForwardSessions() ([]*networkersdk.PortForwardSession, error)
}) []ActiveWork {
	sessions, err := controller.RunningPortForwardSessions()
	if err != nil {
		return unconfirmedWork("port forwards", err)
	}
	work := make([]ActiveWork, 0, len(sessions))
	for _, session := range sessions {
		work = append(work, ActiveWork{Kind: activeWorkPortForward, Description: fmt.Sprintf("Port forward: localhost:%d → %d", session.LocalPort, session.RemotePort), id: session.ID})
	}
	return work
}

// EndsWith counts what an end cuts off beside its operations and the unsaved changes: the terminals and port forwards of a connection, those
// of a plugin where no connection is named, and for a quit, which names neither plugin nor connection, all of them and the questions that are
// open. onlyRunning says that this system's quit asks only where something runs, as macOS does: a shell at its prompt and an open question are
// no reason to.
func EndsWith(
	terminals interface {
		CountSessions(string, string) int
		CountBusySessions() int
	},
	forwards interface{ CountSessions(string, string) int }, questions func() int, onlyRunning bool,
) func(string, string) actions.AlsoEnds {
	return func(plugin, connection string) actions.AlsoEnds {
		quit := plugin == "" && connection == ""
		var shells int
		if quit && onlyRunning {
			shells = terminals.CountBusySessions()
		} else {
			shells = terminals.CountSessions(plugin, connection)
		}
		ends := actions.AlsoEnds{
			{Noun: "terminal", Count: shells},
			{Noun: "port forward", Count: forwards.CountSessions(plugin, connection)},
		}
		if quit && !onlyRunning {
			ends = append(ends, actions.AlsoEnd{Noun: "open question", Count: questions()})
		}
		return ends
	}
}

// activeTasks leaves out the operations that the host asks about itself before a restart (UpdateService.Restart).
func activeTasks(service *activity.Service, endings *actions.Endings) []ActiveWork {
	asked := make(map[string]bool)
	for _, op := range endings.Running(actions.EndScope{PluginID: "", ConnectionID: "", Removes: false}) {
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

// moreWork says whether there is work that a list did not name: a terminal or port forward that was not on it, or more of another kind.
func moreWork(listed, now []ActiveWork) bool {
	named := make(map[[2]string]int)
	for _, work := range listed {
		named[[2]string{work.Kind, work.id}]++
	}
	for _, work := range now {
		which := [2]string{work.Kind, work.id}
		if named[which]--; named[which] < 0 {
			return true
		}
	}
	return false
}

// namedIn is what a list of active work names of what a quit ends beside its operations: the terminals and port forwards.
func namedIn(work []ActiveWork) actions.AlsoEnds {
	var terminals, forwards int
	for _, running := range work {
		switch running.Kind {
		case activeWorkTerminal:
			terminals++
		case activeWorkPortForward:
			forwards++
		}
	}
	return actions.AlsoEnds{{Noun: "terminal", Count: terminals}, {Noun: "port forward", Count: forwards}}
}
