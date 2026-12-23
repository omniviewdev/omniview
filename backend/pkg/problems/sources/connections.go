package sources

import (
	"bytes"
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"
	"sync"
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
	// maxNameUnits and maxReasonUnits bound a connection's name and the line about its failure, as a window counts
	// them: in units of UTF-16.
	maxNameUnits   = 200
	maxReasonUnits = 200
	unnamed        = "Unnamed connection"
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
	if _, fits := within(line, maxReasonUnits); !fits || line == "" || line[0] == '{' || line[0] == '[' || notALine.MatchString(line) {
		line = of.reason
	}
	return of, clean(line)
}

// ConnectionsConfig is what the connections source needs.
type ConnectionsConfig struct {
	Registry Registry
	// States reads what GetAllConnectionStates answers a window.
	States     func(ctx context.Context) (map[string][]resource.ConnectionState, error)
	PluginName func(plugin string) string
	// Read is told after each read that was published, so that what names connections can be worded again. It may be nil.
	Read func()
}

// Connections is the source of the connections that failed.
type Connections struct {
	config ConnectionsConfig
	run    *runner

	mu    sync.Mutex
	names map[[2]string]string
}

// NewConnections reads the connections now and after each Changed.
func NewConnections(config ConnectionsConfig) *Connections {
	c := &Connections{config: config, run: newRunner()} //nolint:exhaustruct // Nothing has been read yet.
	c.run.serve(c.read)
	return c
}

// Changed says that a connection may be in another state. It does not block.
func (c *Connections) Changed() { c.run.changed() }

// Close ends the source.
func (c *Connections) Close() { c.run.close() }

// Name is what a connection that the host lists is called.
func (c *Connections) Name(plugin, connection string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	name, ok := c.names[[2]string{plugin, connection}]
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

func (c *Connections) read(ctx context.Context) {
	states, err := c.config.States(ctx)
	// A list that could not be read says nothing new: what was said stays.
	if err != nil {
		return
	}
	names := map[[2]string]string{}
	cooling := map[string]bool{}
	var records []problems.Record
	for plugin, listed := range states {
		for i := range listed {
			state := &listed[i]
			id := state.Connection.ID
			name, _ := within(strings.TrimSpace(clean(state.Connection.Name)), maxNameUnits)
			if name == "" {
				name = unnamed
			}
			names[[2]string{plugin, id}] = name
			key := keyOf("connection", idKey(plugin, id))
			// One that is well again or on its way cools down; one that was stopped is gone.
			switch state.Readiness { //nolint:exhaustive // Every other word is as a connection that is not connected.
			case types.ConnectionStatusConnected, types.ConnectionStatusPending:
				cooling[key] = true
				continue
			case types.ConnectionStatusFailed:
			default:
				continue
			}
			of, line := failure(state.ReadinessError)
			records = append(records, problems.Record{ //nolint:exhaustruct // A connection has no resource, check or evidence.
				Key:      key,
				Subject:  problems.Subject{Kind: problems.SubjectConnection, Plugin: plugin, Connection: id}, //nolint:exhaustruct // Of a connection.
				Severity: of.severity, Label: of.word, Title: name + ": " + line,
				SourceName: c.config.PluginName(plugin), TargetName: name, ConnectionName: name,
			})
		}
	}
	slices.SortFunc(records, func(a, b problems.Record) int { return strings.Compare(a.Key, b.Key) })
	c.mu.Lock()
	c.names = names
	c.mu.Unlock()
	c.run.publish(c.config.Registry, sourceOf(ConnectionsSource), records, func(key string) bool { return cooling[key] })
	if c.config.Read != nil {
		c.config.Read()
	}
}
