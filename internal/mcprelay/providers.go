package mcprelay

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/agentout"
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
type ResourceSpec struct {
	// Area is the area of the URI space the resource lives in.
	Area Area
	// Plugin is the plugin whose content this is, and empty for the host's own. The resource is listed and read only
	// while the person lets agents be told of that plugin.
	Plugin string
	// URI is a fixed URI of the area. Exactly one of URI and URITemplate is set.
	URI string
	// URITemplate is an RFC 6570 level 1 template of the area: literals and {name} expressions, where a name is letters,
	// digits and underscores.
	URITemplate string
	Name        string
	Title       string
	Description string
	MIMEType    string
}

// ResourceProvider serves resources to agents. The relay calls it from many goroutines and never with its own lock
// held. What an agent is shown goes through package agentout: a reply is an [agentout.Result] the provider made.
type ResourceProvider interface {
	// Resources are the resources and the templates now. The relay asks again after the function given to Changed is
	// called. A provider claims an area by listing a resource in it, and two providers never claim one area.
	Resources() []ResourceSpec
	// Read answers a read of a URI that one of Resources matches. It reads host stores as the host
	// (invocation.HostContext) and the graph through its hub with call.Principal(); ctx is cancelled when the read is
	// no longer admitted.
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
type PromptSpec struct {
	// Plugin is the plugin whose prompt this is, and empty for the host's own. A plugin's prompt is named
	// <plugin>_<name>, and is listed and served only while the person lets agents be told of that plugin.
	Plugin      string
	Name        string
	Title       string
	Description string
	Arguments   []PromptArgument
}

// CompletionRef says what a completion is for.
type CompletionRef struct {
	// Prompt is the name of a prompt of the provider. The relay answers the completion of any other reference itself.
	Prompt string
}

// PromptProvider serves prompts to agents, under the same rules as a [ResourceProvider].
type PromptProvider interface {
	// Prompts are the prompts now. The relay asks again after the function given to Changed is called.
	Prompts() []PromptSpec
	// Get answers a prompt of Prompts with the arguments that the spec declares: the relay has checked their number,
	// their names, that the required ones are there and that none holds over 1 KiB.
	Get(ctx context.Context, call BoundRead, name string, args map[string]string) (agentout.Result, error)
	// Complete lists the values that start with prefix for an argument that the prompt declares. The relay answers
	// the first 100 and says when there were more.
	Complete(ctx context.Context, call BoundRead, ref CompletionRef, argument, prefix string) ([]string, error)
	// Changed calls changed after Prompts changed, and answers the function that stops it.
	Changed(changed func()) (cancel func())
}

// specError says why an entry of a provider's list cannot be served. The wiring of providers panics with it and a
// later change of a list logs its reason; the detail names the entry for whoever wires the provider and is never logged.
type specError struct {
	reason string
	detail string
}

func (e *specError) Error() string { return "mcprelay: providers: " + e.reason + ": " + e.detail }

func specProblem(reason, detail string) *specError {
	return &specError{reason: reason, detail: strconv.Quote(detail)}
}

// check says why the spec cannot be served, or answers nil.
func (s ResourceSpec) check() *specError {
	switch {
	case !s.Area.known():
		return specProblem("unknown area", string(s.Area))
	case s.Name == "":
		return specProblem("resource without a name", s.URI+s.URITemplate)
	case (s.URI == "") == (s.URITemplate == ""):
		return specProblem("resource must set one of URI and URITemplate", s.Name)
	case s.URI != "":
		return checkURI(s.Area, s.URI, false)
	}
	return checkURI(s.Area, s.URITemplate, true)
}

// checkURI holds a URI or a template to the area and to a character set that the SDK always accepts: it must never
// panic when a resource is added to a server.
func checkURI(area Area, uri string, template bool) *specError {
	prefix := uriScheme + string(area) + "/"
	if len(uri) <= len(prefix) || !strings.HasPrefix(uri, prefix) {
		return specProblem("URI outside its area", uri)
	}
	var variables []string
	for rest := uri[len(prefix):]; rest != ""; {
		switch c := rest[0]; {
		case c == '{' && template:
			end := strings.IndexByte(rest, '}')
			if end < 0 {
				return specProblem("unclosed URI template expression", uri)
			}
			name := rest[1:end]
			switch {
			case !validVariable(name):
				return specProblem("invalid URI template variable", uri)
			case slices.Contains(variables, name):
				return specProblem("URI template repeats a variable", uri)
			}
			variables = append(variables, name)
			rest = rest[end+1:]
		case c == '%':
			if len(rest) < 3 || !isHex(rest[1]) || !isHex(rest[2]) {
				return specProblem("character not allowed in a URI", uri)
			}
			rest = rest[3:]
		case uriByte(c):
			rest = rest[1:]
		default:
			return specProblem("character not allowed in a URI", uri)
		}
	}
	if template && len(variables) == 0 {
		return specProblem("URI template without a variable", uri)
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
	switch {
	case !mcpToolNamePattern.MatchString(s.Name):
		return specProblem("invalid prompt name", s.Name)
	case s.Plugin != "" && !strings.HasPrefix(s.Name, s.Plugin+"_"):
		return specProblem("prompt name outside the prefix of its plugin", s.Name)
	case len(s.Arguments) > maxPromptArguments:
		return specProblem("too many prompt arguments", s.Name)
	}
	for i, argument := range s.Arguments {
		switch {
		case !mcpToolNamePattern.MatchString(argument.Name):
			return specProblem("invalid prompt argument name", s.Name+" "+argument.Name)
		case slices.ContainsFunc(s.Arguments[:i], func(earlier PromptArgument) bool { return earlier.Name == argument.Name }):
			return specProblem("duplicate prompt argument", s.Name+" "+argument.Name)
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
