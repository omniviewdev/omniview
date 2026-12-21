package mcprelay

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
)

// uriScheme starts every URI of the content the host serves to agents: omniview://<area>/….
const uriScheme = "omniview://"

// What the relay accepts of the client in a prompt or a completion, and what it answers.
const (
	maxPromptArguments  = 8
	maxArgumentBytes    = 1 << 10
	maxCompletionValues = 100
)

var (
	// ErrNotFound is what a provider answers for content it has none of. The client is told what it is told of a URI or
	// a name that nothing serves, so that content a person switched off cannot be told from content that does not exist.
	ErrNotFound = errors.New("mcprelay: content not found")
	// ErrUnavailable is what a provider answers for content it has but cannot give just now.
	ErrUnavailable = errors.New("mcprelay: content unavailable")
)

// mimeType is a MIME type with no parameters.
var mimeType = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]{0,126}/[A-Za-z0-9][A-Za-z0-9!#$&^_.+-]{0,126}$`)

// Area is the first part of the path of an omniview:// URI. The set of areas is closed and only host code claims one:
// a provider names it in the specs of its resources, and the relay refuses a URI that does not start with it. A plugin
// never chooses an area or a URI.
type Area string

// The areas of the URI space of the host.
const (
	AreaContext       Area = "context"
	AreaSkills        Area = "skills"
	AreaPlugins       Area = "plugins"
	AreaChecks        Area = "checks"
	AreaProblems      Area = "problems"
	AreaProblemGroups Area = "problem-groups"
)

func (a Area) known() bool {
	switch a {
	case AreaContext, AreaSkills, AreaPlugins, AreaChecks, AreaProblems, AreaProblemGroups:
		return true
	}
	return false
}

// ResourceSpec describes one resource, or one template of resources, that a provider serves.
//
// An entry whose Plugin is a plugin's id ([ident.CheckPluginID]) is the content of that plugin, which a person can keep from agents: it is listed and read only
// while the plugin is on, it is data of the plugin and the relay quotes it as such, and a fault in it never stops the host.
// One whose Plugin is [ident.HostPlugin] is the host's own. An entry has one or the other: an empty Plugin is a fault in the host's code. No URI of one plugin's entry may be stood for by an entry of another plugin
// or of the host: a template that overlaps another entry with a different Plugin is refused, so that no template serves what
// a person switched off. A provider that serves the content of a plugin through an entry of the host's asks
// [BoundRead.PluginContent] for that plugin itself.
type ResourceSpec struct {
	// Area is the area of the URI space the resource lives in.
	Area Area
	// Plugin is the plugin whose content this is, and [ident.HostPlugin] for the host's own.
	Plugin string
	// URI is a fixed URI of the area. Exactly one of URI and URITemplate is set.
	URI string
	// URITemplate is an RFC 6570 level 1 template of the area: literals and {name} expressions, where a name is letters,
	// digits and underscores.
	URITemplate string
	// Name is what a person calls the resource. It, Title and Description are cut, defused and have their credentials
	// removed by the relay (provider_text.go), whatever the provider did.
	Name        string
	Title       string
	Description string
	// MIMEType is a MIME type with no parameters, or empty.
	MIMEType string
}

// ResourceProvider serves resources to agents. The relay calls it from many goroutines and never with its own lock
// held. A provider that panics or does not answer in time is told to its clients as content that is unavailable.
type ResourceProvider interface {
	// Resources are the resources and the templates now. The relay asks again after the function given to Changed is
	// called. A provider claims an area by listing a resource in it, and two providers never claim one area.
	Resources() []ResourceSpec
	// Read answers a read of a URI that one of Resources matches. It reads host stores as the host
	// (invocation.HostContext) and the graph through its hub with call.Principal(); ctx is cancelled when the read is
	// no longer admitted or takes too long. The relay does not trust the text of the reply: it removes the credentials from
	// it and quotes the content of a plugin as data, whatever the provider did, and it refuses one over
	// [agentout.MaxResponseBytes].
	Read(ctx context.Context, call BoundRead, uri string) (agentout.Result, error)
	// Changed calls changed after Resources changed, and answers the function that stops it.
	Changed(changed func()) (cancel func())
}

// PromptArgument describes an argument of a prompt.
type PromptArgument struct {
	Name        string
	Description string
	Required    bool
}

// PromptSpec describes one prompt that a provider serves.
//
// The identity of a prompt is its Plugin and its Name. The relay makes the name a client sees from them ([ident.MCPName]: <plugin>_<name>, and omniview_<name> for the host's own), so
// that a plugin cannot choose a name that is another plugin's, and a fault in the prompt of a plugin never stops the host.
type PromptSpec struct {
	// Plugin is the plugin whose prompt this is, and [ident.HostPlugin] for the host's own. A plugin's prompt is listed and served only
	// while the person lets agents be told of that plugin.
	Plugin string
	// Name is the name of the prompt within its plugin ([ident.ValidContentName]). The host's own prompt has one too: a client sees it as omniview_<name>.
	Name string
	// Title and Description are cut, defused and have their credentials removed by the relay, whatever the provider did.
	Title       string
	Description string
	Arguments   []PromptArgument
}

// hostOwned says that a spec is the host's own: a fault in it is a fault in the host's code, and what it serves is not the content of a plugin.
func hostOwned(plugin string) bool { return plugin == ident.HostPlugin }

// checkPlugin says why the plugin of a spec cannot be served: it is the host or a plugin's id. A spec with no plugin is a fault in the host's code.
func checkPlugin(plugin, name string) *specError {
	if hostOwned(plugin) || ident.CheckPluginID(plugin) == nil {
		return nil
	}
	return specProblem("invalid plugin", name, plugin == "")
}

// PromptRef names a prompt of a provider by its identity.
type PromptRef struct {
	Plugin string
	Name   string
}

// CompletionRef says what a completion is for.
type CompletionRef struct {
	// Prompt is a prompt of the provider. The relay answers the completion of any other reference itself.
	Prompt PromptRef
}

// PromptProvider serves prompts to agents, under the same rules as a [ResourceProvider].
type PromptProvider interface {
	// Prompts are the prompts now. The relay asks again after the function given to Changed is called.
	Prompts() []PromptSpec
	// Get answers a prompt of Prompts with the arguments that the spec declares: the relay has checked their number,
	// their names, that the required ones are there and that none holds over 1 KiB. Its text is treated as that of
	// [ResourceProvider.Read].
	Get(ctx context.Context, call BoundRead, ref PromptRef, args map[string]string) (agentout.Result, error)
	// Complete lists the values that start with prefix for an argument that the prompt declares. The relay offers the
	// first 100 and says when there were more, and leaves out a value that it could not give as it is.
	Complete(ctx context.Context, call BoundRead, ref CompletionRef, argument, prefix string) ([]string, error)
	// Changed calls changed after Prompts changed, and answers the function that stops it.
	Changed(changed func()) (cancel func())
}

// specError says why an entry of a provider's list cannot be served. The wiring of providers panics with it when it is
// fatal, and a later change of a list logs its reason; the detail names the entry for whoever wires the provider and is
// never logged.
type specError struct {
	reason string
	detail string
	// fatal is a fault of the host's own code: an area that does not exist or that two providers claim, a fault in an
	// entry of the host's ([ident.HostPlugin]), or an entry with no plugin. A fault in the entry of a plugin is the plugin's, and never panics.
	fatal bool
}

func (e *specError) Error() string { return "mcprelay: providers: " + e.reason + ": " + e.detail }

func specProblem(reason, detail string, fatal bool) *specError {
	return &specError{reason: reason, detail: strconv.Quote(detail), fatal: fatal}
}

// check says why the spec cannot be served, or answers nil.
func (s ResourceSpec) check() *specError {
	if problem := checkPlugin(s.Plugin, s.Name); problem != nil {
		return problem
	}
	hostOwn := hostOwned(s.Plugin)
	switch {
	case !s.Area.known():
		return specProblem("unknown area", string(s.Area), true)
	case s.Name == "":
		return specProblem("resource without a name", s.URI+s.URITemplate, hostOwn)
	case (s.URI == "") == (s.URITemplate == ""):
		return specProblem("resource must set one of URI and URITemplate", s.Name, hostOwn)
	case s.MIMEType != "" && !mimeType.MatchString(s.MIMEType):
		return specProblem("invalid MIME type", s.MIMEType, hostOwn)
	case s.URI != "":
		return checkURI(s.Area, s.URI, false, hostOwn)
	}
	return checkURI(s.Area, s.URITemplate, true, hostOwn)
}

// checkURI holds a URI or a template to the area and to a character set that the SDK always accepts: it must never
// panic when a resource is added to a server.
func checkURI(area Area, uri string, template, fatal bool) *specError {
	prefix := uriScheme + string(area) + "/"
	if len(uri) <= len(prefix) || !strings.HasPrefix(uri, prefix) {
		return specProblem("URI outside its area", uri, fatal)
	}
	var variables []string
	for rest := uri[len(prefix):]; rest != ""; {
		switch c := rest[0]; {
		case c == '{' && template:
			end := strings.IndexByte(rest, '}')
			if end < 0 {
				return specProblem("unclosed URI template expression", uri, fatal)
			}
			name := rest[1:end]
			switch {
			case !validVariable(name):
				return specProblem("invalid URI template variable", uri, fatal)
			case slices.Contains(variables, name):
				return specProblem("URI template repeats a variable", uri, fatal)
			}
			variables = append(variables, name)
			rest = rest[end+1:]
		case c == '%':
			if len(rest) < 3 || !isHex(rest[1]) || !isHex(rest[2]) {
				return specProblem("character not allowed in a URI", uri, fatal)
			}
			rest = rest[3:]
		case uriByte(c):
			rest = rest[1:]
		default:
			return specProblem("character not allowed in a URI", uri, fatal)
		}
	}
	if template && len(variables) == 0 {
		return specProblem("URI template without a variable", uri, fatal)
	}
	return nil
}

func validVariable(name string) bool {
	return name != "" && !strings.ContainsFunc(name, func(r rune) bool {
		return r != '_' && (r < '0' || r > '9') && (r < 'A' || r > 'Z') && (r < 'a' || r > 'z')
	})
}

func isHex(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'A' && c <= 'F') || (c >= 'a' && c <= 'f')
}

// uriByte says whether c is a byte of a URI that needs no escape: unreserved characters and the sub-delimiters that
// url.Parse takes in a path, but for the ones that start a query or a fragment.
func uriByte(c byte) bool {
	return (c >= '0' && c <= '9') || (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || strings.IndexByte("-._~/:@!$&'()*+,;=", c) >= 0
}

// check says why the spec cannot be served, or answers nil.
func (s PromptSpec) check() *specError {
	if problem := checkPlugin(s.Plugin, s.Name); problem != nil {
		return problem
	}
	hostOwn := hostOwned(s.Plugin)
	switch {
	case !ident.ValidContentName(s.Name):
		return specProblem("invalid prompt name", s.Name, hostOwn)
	case len(s.Arguments) > maxPromptArguments:
		return specProblem("too many prompt arguments", s.Name, hostOwn)
	}
	for i, argument := range s.Arguments {
		switch {
		case !ident.ValidMCPName(argument.Name):
			return specProblem("invalid prompt argument name", s.Name+" "+argument.Name, hostOwn)
		case slices.ContainsFunc(s.Arguments[:i], func(earlier PromptArgument) bool { return earlier.Name == argument.Name }):
			return specProblem("duplicate prompt argument", s.Name+" "+argument.Name, hostOwn)
		}
	}
	return nil
}

// argument is the declared argument called name.
func (s PromptSpec) argument(name string) (PromptArgument, bool) {
	for _, argument := range s.Arguments {
		if argument.Name == name {
			return argument, true
		}
	}
	return PromptArgument{Name: "", Description: "", Required: false}, false
}
