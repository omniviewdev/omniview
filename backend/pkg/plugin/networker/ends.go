package networker

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/telemetryutil"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/v1/networker"
)

// PortForwardSessionEnded is told once for a forward that ended and was not closed: its tunnel broke, or went with its connection. The payload is the session,
// with how it ended as its state. It stays listed until it is closed.
const PortForwardSessionEnded = "core/networker/portforward/ended"

// PortForwardSessionChanged is told when a forward that runs starts or stops to look for its tunnel, or says another reason for it. The payload is the session.
const PortForwardSessionChanged = "core/networker/portforward/changed"

//nolint:gochecknoinits // Wails discovers event types only from direct RegisterEvent calls, which it asks to be made in init functions.
func init() {
	application.RegisterEvent[*networker.PortForwardSession](PortForwardSessionEnded)
	application.RegisterEvent[*networker.PortForwardSession](PortForwardSessionChanged)
}

const (
	// endCheck is how often a plugin that holds forwards is asked for them. The networker service of a plugin answers and does not tell, so this is the one place that asks.
	endCheck = 2 * time.Second
	// endCheckTimeout bounds one answer.
	endCheckTimeout = 5 * time.Second
)

// held is what the host keeps of a forward it started.
type held struct {
	session networker.PortForwardSession
	options networker.PortForwardSessionOptions
	// admitted is the object that it forwards to, as it was admitted, for a start again.
	admitted resource.AdmittedReference
	// missing: the plugin did not list it when it was last asked. Its close may be on its way, so one answer is no end.
	missing bool
	ended   bool
	// gone: the process that had it is gone. It is the host's alone, until a person removes it or starts it again.
	gone bool
	// restart is the start again that is under way.
	restart *restart
}

// is says whether it is the forward that was created at created. A plugin may give an id again, so an id alone may be of a later forward than the one a caller means.
// 0, or a plugin that does not say when, leaves the id to tell. A window's time may be a millisecond later: the engine of macOS rounds a part of one that Go cuts.
func (h *held) is(created int64) bool {
	if created == 0 || h == nil || h.session.CreatedAt.IsZero() {
		return true
	}
	late := created - h.session.CreatedAt.UnixMilli()
	return late >= -1 && late <= 1
}

// restart is one start again. The controller's mu guards it.
type restart struct {
	// withdrawn: the forward was closed meanwhile, so what is being started is not wanted.
	withdrawn bool
	// started is the forward it came to, once that is filed.
	started string
}

func (c *controller) tell(event string, session *networker.PortForwardSession) {
	if c.told != nil {
		c.told(event, session)
	}
	if c.changed != nil {
		c.changed()
	}
	if c.app != nil {
		c.app.Event.Emit(event, session)
	}
}

// keepLocked files a forward that started, and has its plugin asked for as long as it holds one that runs. c.mu is held.
func (c *controller) keepLocked(pluginID string, session networker.PortForwardSession, options networker.PortForwardSessionOptions, admitted resource.AdmittedReference) {
	if c.held == nil {
		c.held = map[string]*held{}
		c.watching = map[string]bool{}
	}
	options.LocalPort = session.LocalPort
	c.held[session.ID] = &held{session: session, options: options, admitted: admitted, missing: false, ended: false, gone: false, restart: nil}
	if !c.watching[pluginID] {
		c.watching[pluginID] = true
		go c.watchEnds(pluginID)
	}
}

func (c *controller) watchEnds(pluginID string) {
	ticker := time.NewTicker(endCheck)
	defer ticker.Stop()
	for range ticker.C {
		provider, running := c.runningOf(pluginID)
		if len(running) == 0 {
			return
		}
		ctx, cancel := context.WithTimeout(invocation.HostContext(context.Background()), endCheckTimeout)
		sessions, err := provider.ListPortForwardSessions(sdktypes.NewPluginContextWithConnection(ctx, "networker", nil, nil, nil))
		cancel()
		if err != nil {
			// It says nothing of a forward. The plugin is asked again.
			c.logger.Debugw(ctx, "port forwards could not be listed", "pluginID", pluginID, "errorClass", telemetryutil.ErrorClass(err))
			continue
		}
		for _, session := range c.changedOf(running, sessions) {
			event := PortForwardSessionChanged
			if session.State != networker.SessionStateActive && session.State != networker.SessionStatePaused {
				event = PortForwardSessionEnded
			}
			c.tell(event, &session)
		}
	}
}

// runningOf is the plugin's provider and its forwards that are not known to have ended. With none, or with the plugin gone, the plugin is no longer watched.
func (c *controller) runningOf(pluginID string) (Provider, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	provider, ok := c.clients[pluginID]
	var running []string
	for id, index := range c.sessionIndex {
		if kept := c.held[id]; ok && index.pluginID == pluginID && kept != nil && !kept.ended {
			running = append(running, id)
		}
	}
	if len(running) == 0 {
		delete(c.watching, pluginID)
	}
	return provider, running
}

// changedOf is which of the forwards that were asked about have ended or stand otherwise than before, by what the plugin listed. An end is answered once.
func (c *controller) changedOf(asked []string, listed []*networker.PortForwardSession) []networker.PortForwardSession {
	now := make(map[string]*networker.PortForwardSession, len(listed))
	for _, session := range listed {
		if session != nil {
			now[session.ID] = session
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	var changed []networker.PortForwardSession
	for _, id := range asked {
		kept := c.held[id]
		if kept == nil || kept.ended {
			continue
		}
		answer := kept.session
		if session := now[id]; session != nil {
			answer.State, answer.Reconnecting, answer.Reason = session.State, session.Reconnecting, session.Reason
		} else if !kept.missing {
			kept.missing = true
			continue
		} else {
			answer.State, answer.Reconnecting = networker.SessionStateStopped, false
		}
		kept.missing = false
		kept.ended = answer.State == networker.SessionStateFailed || answer.State == networker.SessionStateStopped
		if !kept.ended && answer.Reconnecting == kept.session.Reconnecting && answer.Reason == kept.session.Reason {
			continue
		}
		kept.session = answer
		changed = append(changed, answer)
	}
	return changed
}

// ReasonPluginStopped is the host's own reason, beside those of the SDK: the forward ended with the process of its plugin.
const ReasonPluginStopped networker.Reason = "PLUGIN_STOPPED"

// endAllLocked ends the forwards of a plugin whose process is gone, and answers those that ran. They stay listed, by what the host keeps of them. c.mu is held.
func (c *controller) endAllLocked(pluginID string) []networker.PortForwardSession {
	var ended []networker.PortForwardSession
	for id, index := range c.sessionIndex {
		if index.pluginID != pluginID {
			continue
		}
		kept := c.held[id]
		if kept == nil {
			delete(c.sessionIndex, id)
			continue
		}
		kept.gone = true
		if kept.ended {
			continue
		}
		kept.ended = true
		kept.session.State, kept.session.Reconnecting, kept.session.Reason = networker.SessionStateFailed, false, ReasonPluginStopped
		ended = append(ended, kept.session)
	}
	return ended
}

// retire takes the provider of a plugin whose process is gone, tells of the forwards that ended with it, and answers the provider, or nil.
func (c *controller) retire(pluginID string) Provider {
	c.mu.Lock()
	provider := c.clients[pluginID]
	delete(c.clients, pluginID)
	ended := c.endAllLocked(pluginID)
	c.mu.Unlock()
	for _, session := range ended {
		c.tell(PortForwardSessionEnded, &session)
	}
	return provider
}

// OnPluginLost is told of a plugin whose process crashed or is not served any more, before anything stops it: that can take a while, or never come.
func (c *controller) OnPluginLost(pluginID string) {
	if provider := c.retire(pluginID); provider != nil {
		// A process that still runs still listens on its ports. One that does not answer keeps nobody waiting.
		go provider.StopAll()
	}
}

// OnPluginUninstalled forgets the forwards that ended with a plugin. One of the same id that is installed later is another, and may reach other systems.
func (c *controller) OnPluginUninstalled(pluginID string) error {
	for _, session := range c.listKept(func(of sessionIndex, kept *held) bool { return of.pluginID == pluginID && kept.gone }) {
		c.mu.RLock()
		kept := c.held[session.ID]
		c.mu.RUnlock()
		c.removeGone(session.ID, kept)
	}
	return nil
}

// listKept is what the host keeps of the forwards that which picks.
func (c *controller) listKept(which func(of sessionIndex, kept *held) bool) []*networker.PortForwardSession {
	c.mu.RLock()
	defer c.mu.RUnlock()
	var all []*networker.PortForwardSession
	for id, of := range c.sessionIndex {
		if kept := c.held[id]; kept != nil && which(of, kept) {
			session := kept.session
			all = append(all, &session)
		}
	}
	return all
}

// removeGone takes a forward whose process is gone off the list, tells of it, and answers it; nil for any other, which its plugin has to close.
func (c *controller) removeGone(sessionID string, meant *held) *networker.PortForwardSession {
	c.mu.Lock()
	if meant == nil || !meant.gone || c.held[sessionID] != meant {
		c.mu.Unlock()
		return nil
	}
	delete(c.sessionIndex, sessionID)
	delete(c.held, sessionID)
	session := meant.session
	c.mu.Unlock()
	c.tell(PortForwardSessionClosed, &session)
	return &session
}

// withdraw ends the start again of a forward that is under way: the plugin's answer is closed when it comes. One that is filed already is the answer.
func (c *controller) withdraw(sessionID string, created int64) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if kept := c.held[sessionID]; kept != nil && kept.restart != nil && kept.is(created) {
		kept.restart.withdrawn = true
		return kept.restart.started
	}
	return ""
}

func conflict(title, detail string) error {
	return apperror.New(apperror.TypeResourceConflict, http.StatusConflict, title, detail)
}

// inHostWords is a refusal of the plugin for the row of a forward: its class, in the host's words. The error of the plugin is not kept behind it, because its sentence would
// be read there again; its text belongs in the plugin's own log. A reason that the plugin states is the code of it: a window has words for each, and those of the class for the rest.
func inHostWords(refusal error) error {
	told := apperror.ForResource(resourcev2.NewError(apperror.ForResource(refusal, "").Code, ""), "")
	if reason := reasonOf(refusal); reason != networker.ReasonUnspecified {
		told.Code = string(reason)
	}
	return told
}

// reasonOf is why the plugin says it refused, and none where it does not.
func reasonOf(refusal error) networker.Reason {
	var end *networker.EndError
	if errors.As(refusal, &end) {
		return end.Reason
	}
	return networker.ReasonUnspecified
}

// RestartPortForwardSession starts a forward that ended again, on the port it had, and takes the ended one off the list. A forward that runs is not started twice,
// and closing the ended one meanwhile ends the start.
func (c *controller) RestartPortForwardSession(ctx context.Context, sessionID string, created int64) (*networker.PortForwardSession, error) {
	attempt := &restart{withdrawn: false, started: ""}
	c.mu.Lock()
	index, ok := c.sessionIndex[sessionID]
	kept := c.held[sessionID]
	if !ok || kept == nil || !kept.is(created) {
		c.mu.Unlock()
		return nil, apperror.SessionNotFound(sessionID)
	}
	if kept.restart != nil {
		c.mu.Unlock()
		return nil, conflict("Forward is starting", "The forward is being started again.")
	}
	kept.restart = attempt
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		kept.restart = nil
	}()
	session, err := c.GetPortForwardSession(sessionID)
	if err != nil {
		return nil, err
	}
	if session.State != networker.SessionStateFailed && session.State != networker.SessionStateStopped {
		return nil, conflict("Forward is running", "The forward has not ended.")
	}
	started, err := c.startForward(resource.RenewReference(ctx, kept.admitted), index.pluginID, index.connectionID, kept.options, attempt)
	if err != nil {
		return nil, err
	}
	if started.ID == sessionID {
		// The plugin gave the id again: the ended one is gone, and a close would be of the new one.
		return started, nil
	}
	if _, closeErr := c.closeForward(sessionID, created); closeErr != nil && c.holds(sessionID) {
		c.logger.Warnw(ctx, "an ended port forward stays listed beside the one that replaced it", "pluginID", index.pluginID,
			"sessionID", sessionID, "errorClass", telemetryutil.ErrorClass(closeErr))
	}
	return started, nil
}
