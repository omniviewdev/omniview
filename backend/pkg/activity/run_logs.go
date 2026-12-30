package activity

import sdk "github.com/omniviewdev/plugin-sdk/pkg/activity"

// runLog is what the host knows of the log of a run beside its lines. It is held in memory only, as the lines are.
type runLog struct {
	// lender is the plugin and the connection that the run borrowed, which its record names in its title alone.
	lender sdk.Source
	// ended says that no line is taken any more.
	ended bool
}

// LendOwnedTask says that a task runs on a connection of another plugin, so that its log ends with that one too. It is called before the
// run is dispatched, which a connection that ended before this call refuses.
func (s *Service) LendOwnedTask(owner, id, lender, connectionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.ownedLocked(owner, id); err == nil {
		s.setRunLogLocked(id, runLog{lender: sdk.Source{PluginID: lender, ConnectionID: connectionID, Resource: nil}, ended: false})
		// The windows heard of the run as it began, before this was said of it.
		held := s.state.Records[id]
		s.publishWithdrawnLocked(&held)
	}
}

func (s *Service) lenderLocked(id string) *sdk.Source {
	if lender := s.runLogs[id].lender; lender.PluginID != "" {
		return &lender
	}
	return nil
}

// EndRunLogs drops the log lines of the runs of a connection that ended, of every run of a plugin when it names no connection, and of all
// runs when it names no plugin. The rest of a run stays, and the windows are told. A run that goes on gets no line any more, also when its
// connection is started again. It is the callback of [resource.Controller.OnCatalogRetired].
func (s *Service) EndRunLogs(pluginID, connectionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var changed []*storedRecord
	of := func(source sdk.Source) bool {
		return pluginID == "" || source.PluginID == pluginID && (connectionID == "" || source.ConnectionID == connectionID)
	}
	for id, v := range s.state.Records {
		log := s.runLogs[id]
		if v.Record.Task == nil || !of(v.Record.Source) && !of(log.lender) {
			continue
		}
		if active(v.Record) {
			if pluginID != "" && connectionID == "" && v.Record.Source.PluginID == pluginID && producer(v.Owner) != v.Owner {
				continue // The start of a plugin is told as its end is, and this is a task of the process that runs: see RetireProducer.
			}
			log.ended = true
			s.setRunLogLocked(id, log)
		}
		if s.dropRunLogLocked(id) {
			changed = append(changed, &v)
		}
	}
	s.publishWithdrawnLocked(changed...)
}

// endProducerLogs drops the lines of what a process of a plugin reported, which has ended.
func (s *Service) endProducerLogs(owner string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var changed []*storedRecord
	for id, v := range s.state.Records {
		if v.Owner == owner && s.dropRunLogLocked(id) {
			changed = append(changed, &v)
		}
	}
	s.publishWithdrawnLocked(changed...)
}

func (s *Service) setRunLogLocked(id string, log runLog) {
	if s.runLogs == nil {
		s.runLogs = make(map[string]runLog)
	}
	s.runLogs[id] = log
}

// dropRunLogLocked takes the lines out of a run and says whether it had any. The run gets a new revision, which has its page read it again.
func (s *Service) dropRunLogLocked(id string) bool {
	held, ok := s.runs[id]
	if !ok || len(held.run.Log) == 0 {
		return false
	}
	run := *held.run
	run.Log = nil
	s.holdRunLocked(id, s.state.Records[id].Owner, &run)
	return true
}
