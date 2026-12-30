package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf16"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource"
	"github.com/omniviewdev/omniview/backend/pkg/problems"
	"github.com/omniviewdev/plugin-sdk/pkg/severity"
	"github.com/omniviewdev/plugin-sdk/pkg/types"
)

// ConnectionsSource is the name of the source in the list.
const ConnectionsSource = "connections"

const (
	// readLimit is how long one plugin has to say the states of its connections, and retryAfter and retryAtMost are the
	// pauses before one that did not is asked again, each twice the one before.
	readLimit   = 10 * time.Second
	retryAfter  = time.Second
	retryAtMost = time.Minute
	// maxGone bounds the plugins that stopped by themselves and are remembered.
	maxGone = 100
	// maxDoublings keeps the pause from running past what a duration holds.
	maxDoublings = 16

	// maxNameUnits and maxReasonUnits bound a connection's name and the line about its failure, as a window counts
	// them: in units of UTF-16.
	maxNameUnits   = 200
	maxReasonUnits = 200
	unnamed        = "Unnamed connection"
	noReason       = "No reason was given."
)

// class is what a person can do about a failed start: its word, how bad it is, and the line where the host gave none
// that is safe to show.
type class struct {
	word     string
	severity severity.Severity
	reason   string
}

//nolint:gochecknoglobals // Tables of words.
var (
	unauthorized = class{"Needs sign-in", severity.Warning, "The connection needs you to sign in."}
	forbidden    = class{"Access denied", severity.Error, "You do not have access to this connection."}
	certificate  = class{"Certificate problem", severity.Error, "The certificate of the server could not be verified."}
	unreachable  = class{"Not responding", severity.Error, "The server did not answer."}
	failed       = class{"Connection failed", severity.Error, "The connection did not start."}

	// refusals are the host's codes for a start refused on the connection's credential, and the line that says why.
	refusals = map[string]string{ //nolint:gosec // Sentences about credentials, and none of them.
		"CREDENTIAL_TARGET_MISMATCH":       "Its credential was approved for another server.",
		"CREDENTIAL_AUDIENCE_MISMATCH":     "Its credential is not valid for this server.",
		"CREDENTIAL_ISSUER_UNAVAILABLE":    "The plugin that issues its credential is not running.",
		"CREDENTIAL_RECORD_DAMAGED":        "A record of its credential is damaged.",
		"CREDENTIAL_UNUSABLE":              "Its credential can't be used now.",
		"CREDENTIAL_STORE_UNREADABLE":      "The credential store can't be read now.",
		"CREDENTIAL_REMOVAL_LIST_UNUSABLE": "Its credentials are unavailable for now.",
	}

	// ofAConnection is what is said of a connection for a sentence that the host has for any operation, as every window says it
	// (connectionSentence.ts, and a test there holds the two together).
	ofAConnection = map[string]string{
		"The operation conflicts with current state.":          "The login has not finished.",
		"The operation exceeded its deadline.":                 "The server took too long to answer.",
		"The source is unavailable.":                           "The server did not answer.",
		"The operation is not permitted.":                      "You do not have access to this connection.",
		"The requested resource was not found.":                "The connection was not found.",
		"The operation was cancelled.":                         "Connecting was cancelled.",
		"The provider could not complete the operation.":       noReason,
		"The operation could not be completed.":                noReason,
		"The request is invalid.":                              noReason,
		"This operation is not supported.":                     noReason,
		"The operation exceeds a host resource limit.":         noReason,
		"Restart the traversal.":                               noReason,
		"Restart the result.":                                  noReason,
		"The operation could not establish complete coverage.": noReason,
	}

	// notALine matches what is a page of output and not a line.
	notALine = regexp.MustCompile("[\r\n\u2028\u2029]|\\bgoroutine\\b|\\bat\\s+\\S+\\s+\\(.*:\\d+:\\d+\\)")
)

// classOf is the class of a failure by what the host's envelope says, never by the text a plugin wrote.
func classOf(e *apperror.AppError) class {
	switch {
	case e.Status == 401 || e.Code == "UNAUTHORIZED" || e.Type == apperror.TypeResourceUnauthorized:
		return unauthorized
	case e.Status == 403 || e.Code == "FORBIDDEN" || e.Type == apperror.TypeResourceForbidden:
		return forbidden
	case e.Code == "CERTIFICATE_ERROR":
		return certificate
	case e.Recovery == "reconnect" || e.Type == apperror.TypeConnectionFailed || e.Type == apperror.TypeResourceTimeout ||
		e.Status == 502 || e.Status == 503 || e.Status == 504:
		return unreachable
	}
	return failed
}

// within cuts text to at most limit units of UTF-16.
func within(text string, limit int) (string, bool) {
	units := 0
	for i, r := range text {
		if units += utf16.RuneLen(r); units > limit {
			return text[:i], false
		}
	}
	return text, true
}

// failure is the class of a failed start and the line about it.
func failure(e *apperror.AppError) (class, string) {
	if e == nil {
		return failed, failed.word
	}
	if line, refused := refusals[e.Code]; refused {
		return failed, line
	}
	of := classOf(e)
	line := strings.TrimSpace(e.Detail)
	if said, ok := ofAConnection[line]; ok {
		line = said
	}
	if _, fits := within(line, maxReasonUnits); !fits || line == "" || line[0] == '{' || line[0] == '[' || notALine.MatchString(line) {
		line = of.reason
	}
	return of, clean(line)
}

// ConnectionsConfig is what the connections source needs.
type ConnectionsConfig struct {
	Registry Registry
	// Listed are the ids of the connections that the host lists of each plugin. It asks no plugin.
	Listed func() map[string][]string
	// SignIns says how the listed connections sign in, by plugin and connection. It asks no plugin, and may be nil.
	SignIns func() map[string]map[string]resource.SignInValues
	// States reads of one plugin what GetAllConnectionStates answers a window.
	States     func(ctx context.Context, plugin string) ([]resource.ConnectionState, error)
	PluginName func(plugin string) string
	// TurnedOff says that the person turned the plugin off, whose connections are then left off and not lost, or that it
	// is installed no more. It may be nil, and is asked with no lock held.
	TurnedOff func(plugin string) (off, uninstalled bool)
	// Read is told after each read that was published, so that what names connections can be worded again. It may be nil.
	Read func()
}

// Connections is the source of the connections that failed. Each plugin is read by itself, so that one that does not
// answer holds up no other.
type Connections struct {
	config ConnectionsConfig
	run    *runner

	// mu is held while what the plugins said is put together and published.
	mu      sync.Mutex
	listed  map[string][]string
	signIns map[string]map[string]resource.SignInValues
	// under are the records that the last publication linked to what they sign in with.
	under   headed
	plugins map[string]*readPlugin
	// gone are the connections of the plugins that stopped by themselves, which the person may still turn off.
	gone map[string][]string
}

// readPlugin is what was last read of one plugin, and where its next read stands.
type readPlugin struct {
	// busy is set while the plugin is asked, and again asks for one more read after it.
	busy, again bool
	// failures counts the reads in a row that had no answer, and retry asks for the next one.
	failures int
	retry    *time.Timer

	records []problems.Record
	// cooling are those that are well again or on their way, true for the ones that are well.
	cooling map[string]bool
	names   map[string]string
	// connected are those that the last read found connected.
	connected map[string]bool
}

// NewConnections reads the connections now and after each Changed.
func NewConnections(config ConnectionsConfig) *Connections {
	c := &Connections{config: config, run: newRunner(), plugins: map[string]*readPlugin{}, gone: map[string][]string{}} //nolint:exhaustruct // Nothing has been read yet.
	c.run.serve(c.read)
	return c
}

// Changed says that a connection may be in another state. It does not block.
func (c *Connections) Changed() { c.run.changed() }

// Close ends the source.
func (c *Connections) Close() {
	c.run.close()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, held := range c.plugins {
		held.stop()
	}
}

func (p *readPlugin) stop() {
	if p.retry != nil {
		p.retry.Stop()
		p.retry = nil
	}
}

// Name is what a connection that the host lists is called.
func (c *Connections) Name(plugin, connection string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	held := c.plugins[plugin]
	if held == nil || !slices.Contains(c.listed[plugin], connection) {
		return "", false
	}
	name, ok := held.names[connection]
	return name, ok
}

// idKey is a connection's two ids as one JSON text, so that ids that run together are still two.
func idKey(plugin, connection string) string {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	// A list of two texts always encodes.
	_ = encoder.Encode([]string{plugin, connection}) //nolint:errchkjson // See above.
	return strings.TrimSuffix(out.String(), "\n")
}

// read takes the list of the host and has each plugin of it read, one read of a plugin at a time.
func (c *Connections) read(ctx context.Context) {
	listed := c.config.Listed()
	var signIns map[string]map[string]resource.SignInValues
	if c.config.SignIns != nil {
		signIns = c.config.SignIns()
	}
	// Asked once of each plugin that lists nothing now, and not under the lock.
	off, uninstalled := c.askTurnedOff(listed)
	c.mu.Lock()
	c.listed, c.signIns = listed, signIns
	for plugin, ids := range c.gone {
		switch {
		case len(listed[plugin]) != 0 || uninstalled[plugin]:
			delete(c.gone, plugin)
		case off[plugin]:
			for _, id := range ids {
				c.config.Registry.Watching(plugin, id, problems.PluginOff, now())
			}
			delete(c.gone, plugin)
		}
	}
	// A plugin with no connection listed, a stopped one among them, has no row.
	for plugin, held := range c.plugins {
		if len(listed[plugin]) == 0 {
			// A plugin that stopped says nothing of what a person did with its connections: not read, and no more.
			missing := problems.NotReadable
			switch {
			case off[plugin]:
				missing = problems.PluginOff
			case !uninstalled[plugin] && len(c.gone) < maxGone:
				c.gone[plugin] = slices.Collect(maps.Keys(held.names))
			}
			for id := range held.names {
				c.config.Registry.Watching(plugin, id, missing, now())
			}
			held.stop()
			delete(c.plugins, plugin)
		}
	}
	for plugin, ids := range listed {
		if len(ids) == 0 {
			continue
		}
		held := c.plugins[plugin]
		if held == nil {
			held = &readPlugin{} //nolint:exhaustruct // Nothing has been read of it.
			c.plugins[plugin] = held
		}
		if held.busy {
			held.again = true
			continue
		}
		c.ask(ctx, plugin, held)
	}
	c.publish()
	c.mu.Unlock()
	c.told()
}

// ask starts a read of one plugin. mu is held, and no read of it is under way.
func (c *Connections) ask(ctx context.Context, plugin string, held *readPlugin) {
	held.busy = true
	held.stop()
	go c.readPlugin(ctx, plugin, held)
}

// retry asks again the one plugin that did not answer.
func (c *Connections) retry(ctx context.Context, plugin string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if held := c.plugins[plugin]; held != nil && !held.busy && ctx.Err() == nil {
		c.ask(ctx, plugin, held)
	}
}

func (c *Connections) told() {
	if c.config.Read != nil {
		c.config.Read()
	}
}

// readPlugin asks one plugin, within the limit. One that does not answer is said not to have been read, and is asked
// again after a pause; a call that outlasts the limit is waited for, so that no second one piles up behind it.
func (c *Connections) readPlugin(ctx context.Context, plugin string, held *readPlugin) {
	limited, cancel := context.WithTimeout(ctx, readLimit)
	defer cancel()
	type answer struct {
		states []resource.ConnectionState
		err    error
	}
	answered := make(chan answer, 1)
	asked := now()
	go func() {
		states, err := c.config.States(limited, plugin)
		answered <- answer{states, err}
	}()
	var got answer
	late := false
	select {
	case got = <-answered:
	case <-limited.Done():
		got.err, late = limited.Err(), true
	}
	off := got.err == nil && slices.ContainsFunc(got.states, func(state resource.ConnectionState) bool {
		return state.Readiness != types.ConnectionStatusConnected && !leftOff(state)
	}) && c.turnedOff(plugin)
	c.mu.Lock()
	current := c.plugins[plugin] == held
	if current {
		if got.err != nil {
			held.failures++
			for _, id := range c.listed[plugin] {
				c.config.Registry.Watching(plugin, id, problems.NotReadable, asked)
			}
		} else {
			held.failures = 0
			held.take(c.config.PluginName(plugin), plugin, got.states)
			c.watched(plugin, got.states, off, asked)
		}
		c.publish()
	}
	c.mu.Unlock()
	if current {
		c.told()
	}
	if late {
		select {
		case <-answered:
		case <-ctx.Done():
			return
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.plugins[plugin] != held || ctx.Err() != nil {
		return
	}
	held.busy = false
	switch {
	case held.again:
		held.again = false
		c.ask(ctx, plugin, held)
	case held.failures > 0:
		pause := min(retryAfter<<min(held.failures-1, maxDoublings), retryAtMost)
		held.retry = time.AfterFunc(pause, func() { c.retry(ctx, plugin) })
	}
}

// askTurnedOff asks of each plugin that was read, or stopped by itself, and lists no connection now.
func (c *Connections) askTurnedOff(listed map[string][]string) (map[string]bool, map[string]bool) {
	off, uninstalled := map[string]bool{}, map[string]bool{}
	if c.config.TurnedOff == nil {
		return off, uninstalled
	}
	c.mu.Lock()
	asked := slices.Concat(slices.Collect(maps.Keys(c.plugins)), slices.Collect(maps.Keys(c.gone)))
	c.mu.Unlock()
	for _, plugin := range asked {
		if len(listed[plugin]) == 0 {
			off[plugin], uninstalled[plugin] = c.config.TurnedOff(plugin)
		}
	}
	return off, uninstalled
}

// turnedOff says that the person turned off a plugin whose states were just read. No lock is held.
func (c *Connections) turnedOff(plugin string) bool {
	if c.config.TurnedOff == nil {
		return false
	}
	off, _ := c.config.TurnedOff(plugin)
	return off
}

// leftOff says that a person disconnected the connection, which is no loss. The host holds one so too where its plugin keeps stopping, and says
// that it failed: a disconnect leaves no failure.
func leftOff(state resource.ConnectionState) bool {
	return state.Held && state.Readiness != types.ConnectionStatusFailed
}

// watched tells the list which connections were read, before what was read of them is published. mu is held.
func (c *Connections) watched(plugin string, states []resource.ConnectionState, off bool, asked time.Time) {
	for i := range states {
		missing := problems.NotConnected
		switch {
		case states[i].Readiness == types.ConnectionStatusConnected:
			missing = problems.Watched
		case leftOff(states[i]):
			missing = problems.LeftOff
		case off:
			missing = problems.PluginOff
		case states[i].Readiness == types.ConnectionStatusPending:
			// While a start runs, what was chosen stands: how it ends says whether this is a loss.
			missing = problems.NotReadable
		}
		c.config.Registry.Watching(plugin, states[i].Connection.ID, missing, asked)
	}
}

// now is the wall clock, as the list reads it: a sleep of the machine moves it.
func now() time.Time { return time.Now().Round(0) }

// take words what a plugin answered.
func (p *readPlugin) take(pluginName, plugin string, states []resource.ConnectionState) {
	p.records, p.cooling, p.names, p.connected = nil, map[string]bool{}, map[string]string{}, map[string]bool{}
	for i := range states {
		state := &states[i]
		id := state.Connection.ID
		name, _ := within(strings.TrimSpace(clean(state.Connection.Name)), maxNameUnits)
		if name == "" {
			name = unnamed
		}
		p.names[id] = name
		key := keyOf("connection", idKey(plugin, id))
		// One that is well again or on its way cools down; one that was stopped is gone.
		switch state.Readiness { //nolint:exhaustive // Every other word is as a connection that is not connected.
		case types.ConnectionStatusConnected, types.ConnectionStatusPending:
			p.cooling[key] = state.Readiness == types.ConnectionStatusConnected
			p.connected[id] = p.cooling[key]
			continue
		case types.ConnectionStatusFailed:
		default:
			continue
		}
		of, line := failure(state.ReadinessError)
		// A sentence can differ at each try, a local port in it: a snooze holds the kind of the failure, and of a refusal
		// of the credential, which the host words, which one it is.
		kind := of.word
		if e := state.ReadinessError; e != nil && refusals[e.Code] != "" {
			kind += "\x00" + e.Code
		}
		p.records = append(p.records, problems.Record{ //nolint:exhaustruct // A connection has no resource, check or evidence.
			Key:      key,
			Subject:  problems.Subject{Kind: problems.SubjectConnection, Plugin: plugin, Connection: id}, //nolint:exhaustruct // Of a connection.
			Severity: of.severity, Label: of.word, Title: name + ": " + line,
			SourceName: pluginName, TargetName: name, ConnectionName: name,
			Tie: &problems.Tie{Timed: kind, Open: kind, Shown: ""},
		})
	}
}

// publish says what was read of every plugin, of the connections that are still listed. mu is held.
func (c *Connections) publish() {
	cooling := map[string]bool{}
	var records []problems.Record
	for plugin, held := range c.plugins {
		for _, record := range held.records {
			if slices.Contains(c.listed[plugin], record.Subject.Connection) {
				records = append(records, record)
			}
		}
		maps.Copy(cooling, held.cooling)
		if held.failures > 0 {
			records = append(records, c.unread(plugin))
		}
	}
	slices.SortFunc(records, func(a, b problems.Record) int { return strings.Compare(a.Key, b.Key) })
	c.run.publish(c.config.Registry, sourceOf(ConnectionsSource), records, func(key string) (bool, bool) {
		connected, cools := cooling[key]
		return cools, connected
	})
	c.linkSignIns(records)
}

// unread is the row of a plugin whose connections could not be read: what is not checked is said, and never reads as
// well.
func (c *Connections) unread(plugin string) problems.Record {
	name := c.config.PluginName(plugin)
	return problems.Record{ //nolint:exhaustruct // Of no resource, check or evidence.
		Key:      keyOf("unread", plugin),
		Subject:  problems.Subject{Kind: problems.SubjectPlugin, Plugin: plugin}, //nolint:exhaustruct // Of a plugin.
		Severity: severity.Info, Category: "coverage", Label: "Not checked", Unknown: true,
		Title: "Not checked: the connections of " + name + " could not be read.", SourceName: name, TargetName: name,
	}
}
