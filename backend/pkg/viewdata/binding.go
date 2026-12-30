package viewdata

import (
	"cmp"
	"encoding/json"
	"slices"

	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// BindingVersion is the value of the binding member of every binding: the version of the format that the package doc describes.
const BindingVersion = "omniview.binding/v1"

// Source names the arm that a binding is read through, and so the owner that answers it. It is the source member of a binding.
type Source string

// The sources of a binding. They are declared together, in one block of one file, because the binding generator orders the members of an enum by where they are
// declared.
const (
	// SourceResources is a collection of resources of one type, read from a source session.
	SourceResources Source = "resources"
	// SourceObject is one resource, read from a source session, or from the collection that already holds it.
	SourceObject Source = "object"
	// SourceGraph is one read of the graph hub, kept current by a watch of the hub.
	SourceGraph Source = "graph"
	// SourceRead is the result of a read action, run again when what it follows changes.
	SourceRead Source = "read"
	// SourceSchema is the schema of a type, or of a field of it, from the resource catalog.
	SourceSchema Source = "schema"
	// SourceCounts is how many resources a connection has of some types, from the source sessions that hold them.
	SourceCounts Source = "counts"
	// SourceProblems is the rows of the list of problems that a search answers.
	SourceProblems Source = "problems"
	// SourceOrganization is what a person organized their connections into: a part of what Home shows.
	SourceOrganization Source = "organization"
	// SourceUnion is a collection of resources of one type in several connections of one plugin, read from their source sessions.
	SourceUnion Source = "union"
	// SourceTelemetry is a name that the format reserves for the telemetry arm. A binding that uses it is refused as unsupported until the signals phase adds the arm.
	SourceTelemetry Source = "telemetry"
)

// Updates says whether a collection follows its source after its snapshot.
type Updates string

// The values of Updates. They are declared together, in one block of one file.
const (
	// UpdatesIfSupported follows the source when the plugin supports updates for the type, and reads one snapshot when it does not.
	UpdatesIfSupported Updates = "ifSupported"
	// UpdatesNone reads one snapshot and follows nothing.
	UpdatesNone Updates = "none"
)

// Binding is one decoded binding: a value of one of the arm types [ResourcesBinding], [ObjectBinding], [GraphBinding], [ReadBinding], [SchemaBinding], [CountsBinding], [ProblemsBinding], [OrganizationBinding] and [UnionBinding]. It is
// plain data, copied by value, and never changed after [Decode] returns it. MarshalJSON writes the canonical wire form, including reader choices. Use it directly
// or use encoding/json/v2: encoding/json.Marshal adds HTML escaping that can take a binding over its byte cap.
//
// The type is sealed. A switch over it lists every arm, and the checker of sum types holds a later arm to every switch that is written now.
//
//sumtype:decl
type Binding interface {
	// Source says which arm the binding is of.
	Source() Source
	json.Marshaler
	// checked returns the validated binding and its full canonical wire form. Decode, MarshalJSON and KeyOf use the same admission path.
	checked() (Binding, []byte, error)
}

// ResourcesBinding is a collection of resources of one type of one connection, read from a source session of the plugin.
type ResourcesBinding struct {
	// Plugin is the plugin whose connection holds the type.
	Plugin string
	// Connection is the connection the collection is read through.
	Connection string
	// Type is the resource type of the plugin's catalog.
	Type string
	// Scope selects query dimensions of the type, as the scope of a read target does. It may leave a dimension out: the arm reads a missing dimension as any value
	// of it. The value is in the canonical order of [resourcev2.QueryScope]: entries by dimension, and each selection's values sorted.
	Scope resourcev2.QueryScope
	// Representation is the body format of the records. Empty asks for the plugin's catalog default.
	Representation string
	// Updates says whether the collection follows its source. It is part of the upstream's key: a collection that follows and one that does not read different sessions.
	Updates Updates
}

// ObjectBinding is one resource, named by the subject that the host names every resource by.
type ObjectBinding struct {
	// Plugin is the plugin that holds the resource.
	Plugin string
	// Subject is the route, the reference (with the incarnation, when the reader names one) and the part that the binding is about. It names a resource: its
	// reference is never nil.
	Subject resourcev2.Subject
	// Representation is the body format of the record. Empty asks for the plugin's catalog default.
	Representation string
	// Require is what the type must be for the binding to read, as the host's catalog says at every open. Empty asks for nothing.
	Require ObjectRequire
}

// ObjectRequire is a condition on the type of the object a binding reads.
type ObjectRequire string

// RequirePointNotSensitive reads only by a point read of a type that declares no sensitive history. A type whose object would be read through its collection,
// and a sensitive one, are refused: before the open, and at every later one.
const RequirePointNotSensitive ObjectRequire = "pointNotSensitive"

// GraphBinding is one read of the graph hub: a verb of the hub, and the request value that the hub defines for it.
type GraphBinding struct {
	// Plugin is set by the page of a plugin and by nothing else: it makes the binding page-shaped, which the arm narrows to the reads of that plugin's own connections (no links, no stubs, trimmed
	// detail, the neighbourhood, find, coverage, info, history and changes verbs only) and keeps in an upstream of its own. It is an attribution, not a proof: a page shares the JS realm of its window and so has the reach of
	// the window until the host can tell pages apart. The host's own sections leave it empty.
	Plugin string
	// Read is the hub verb: a lower camel case word, such as neighbourhood. The arm holds the table of the verbs it reads, and refuses another as unsupported.
	Read string
	// Request is the hub's request object. Decode checks the shape of known requests, normalizes their bounds and sorts object keys at every level.
	// The graph arm decides which verbs it supports and the hub admits the read.
	Request json.RawMessage
}

// ReadBinding is the result of one read action. The arm runs only an action whose effect is read, that is not streaming and that asks no confirmation, and refuses
// another as unsupported.
type ReadBinding struct {
	// Plugin is the plugin that declares the action.
	Plugin string
	// Action is the id of the action.
	Action string
	// Target is what the action runs on.
	Target ActionTarget
	// Params is the input of the action, as the tagged resource value that every action input is. The zero value stands for the null value.
	Params resourcev2.Value
}

// SchemaBinding is the schema of a type of a connection, or of one field of it.
type SchemaBinding struct {
	// Plugin is the plugin whose catalog holds the type.
	Plugin string
	// Connection is the connection whose catalog is read.
	Connection string
	// Type is the resource type.
	Type string
	// Path is an RFC 6901 pointer into the body of a record of the type. Empty asks for the whole type.
	Path string
}

// CountsBinding is how many resources a connection has of each of some types, within a scope.
type CountsBinding struct {
	// Plugin is the plugin whose connection holds the types.
	Plugin string
	// Connection is the connection the resources are counted in.
	Connection string
	// Types are the resource types to count, sorted and each once.
	Types []string
	// Scope selects by the dimensions that say where a resource lives, as the scope of a collection does. It narrows the types that have the dimension, and the count of a type that does
	// not have it is of all its resources: one binding counts the kinds that live in a namespace and the kinds that live in none.
	Scope resourcev2.QueryScope
}

// ProblemsBinding is the first rows of a search of the list of problems, each problem a row of its own, in the order of the list.
type ProblemsBinding struct {
	// Plugin is set by the page or document of a plugin and by nothing else: the rows are then those about that plugin and no other. It is an attribution, not a
	// proof, as the plugin of a graph binding is.
	Plugin string
	// Filter is a search of the list, in its grammar (docs/problems/SEARCH.md). Empty asks for all of it.
	Filter string
	// Limit is the most rows, at most [MaxProblemRows]. Zero asks for [DefaultProblemRows].
	Limit int
}

// OrganizationBinding is one page of Home, the card of one connection, or that of one folder: what the host says of the connections as a person organized them. Only a window of the host reads it.
type OrganizationBinding struct {
	// Read names what is read: [ReadHome], [ReadCard] or [ReadFolder].
	Read string
	// Plugin and Connection name the connection of a card, and are empty for Home.
	Plugin, Connection string
	// Folder is the id of a folder of the host's own, and empty for the others.
	Folder string
	// Page is counted from zero. The answer says how many there are.
	Page int
}

// UnionBinding is a collection of resources of one type in several connections of one plugin. Only a window of the host reads it.
type UnionBinding struct {
	// Plugin is the plugin of the connections, and Type the type of its catalog that is read in each.
	Plugin, Type string
	// Connections are those that were chosen, in the order in which they were: where there is no room for all, the last ones give way. Folder is the key of a folder of Home
	// instead: the list has those of its connections, and of the folders in it, that are of the plugin, and follows it.
	Connections []string
	Folder      string
	// Scope and Representation are as in a [ResourcesBinding], and the same for every connection.
	Scope          resourcev2.QueryScope
	Representation string
}

const (
	// ReadHome is what the first page of the app shows.
	ReadHome = "home"
	// ReadCard is what the person said of one connection.
	ReadCard = "card"
	// ReadFolder is what the person said of one folder.
	ReadFolder = "folder"
)

// ActionTarget is what a read action runs on. It carries the members of an action request's target and no other, so the scope of the action says which are present:
// an instance action has a route and a reference, a type action a route and a type target, a connection action only a route, and a plugin action nothing.
type ActionTarget struct {
	// Route is the connection of an instance, type or connection action. It is the zero value for a plugin action.
	Route resourcev2.AccessRoute `json:"route,omitzero"`
	// Reference names the resource of an instance action. It is nil for the others.
	Reference *resourcev2.ResourceReference `json:"reference,omitempty"`
	// TypeTarget names the type of a type action. It is nil for the others.
	TypeTarget *resourcev2.TypeActionTarget `json:"typeTarget,omitempty"`
}

// Scope says which scope of action the target is for, as the scope of an action request does. A target that names both a type and a resource reports type: the
// binding that holds it is refused.
func (t ActionTarget) Scope() sdkaction.Scope {
	switch {
	case t.TypeTarget != nil:
		return sdkaction.ScopeType
	case t.Reference != nil:
		return sdkaction.ScopeInstance
	case t.Route.Connection != "":
		return sdkaction.ScopeConnection
	default:
		return sdkaction.ScopePlugin
	}
}

// Source reports [SourceResources].
func (ResourcesBinding) Source() Source { return SourceResources }

// Source reports [SourceObject].
func (ObjectBinding) Source() Source { return SourceObject }

// Source reports [SourceGraph].
func (GraphBinding) Source() Source { return SourceGraph }

// Source reports [SourceRead].
func (ReadBinding) Source() Source { return SourceRead }

// Source reports [SourceSchema].
func (SchemaBinding) Source() Source { return SourceSchema }

// Source reports [SourceCounts].
func (CountsBinding) Source() Source { return SourceCounts }

// Source reports [SourceProblems].
func (ProblemsBinding) Source() Source { return SourceProblems }

// Source reports [SourceOrganization].
func (OrganizationBinding) Source() Source { return SourceOrganization }

// Source reports [SourceUnion].
func (UnionBinding) Source() Source { return SourceUnion }

// The wire forms. A field that a reader chooses for itself is a pointer, so that the key leaves it out and the value writes it.

type resourcesWire struct {
	Binding        string                `json:"binding"`
	Source         Source                `json:"source"`
	Plugin         string                `json:"plugin"`
	Connection     string                `json:"connection"`
	Type           string                `json:"type"`
	Scope          resourcev2.QueryScope `json:"scope,omitempty"`
	Representation string                `json:"representation,omitempty"`
	Updates        Updates               `json:"updates"`
}

type objectWire struct {
	Binding        string             `json:"binding"`
	Source         Source             `json:"source"`
	Plugin         string             `json:"plugin"`
	Subject        resourcev2.Subject `json:"subject"`
	Representation string             `json:"representation,omitempty"`
	Require        ObjectRequire      `json:"require,omitempty"`
}

type graphWire struct {
	Binding string          `json:"binding"`
	Source  Source          `json:"source"`
	Plugin  string          `json:"plugin,omitempty"`
	Read    string          `json:"read"`
	Request json.RawMessage `json:"request"`
}

type readWire struct {
	Binding string           `json:"binding"`
	Source  Source           `json:"source"`
	Plugin  string           `json:"plugin"`
	Action  string           `json:"action"`
	Target  ActionTarget     `json:"target"`
	Params  resourcev2.Value `json:"params"`
}

type schemaWire struct {
	Binding    string `json:"binding"`
	Source     Source `json:"source"`
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	Type       string `json:"type"`
	Path       string `json:"path,omitempty"`
}

type countsWire struct {
	Binding    string                `json:"binding"`
	Source     Source                `json:"source"`
	Plugin     string                `json:"plugin"`
	Connection string                `json:"connection"`
	Types      []string              `json:"types"`
	Scope      resourcev2.QueryScope `json:"scope,omitempty"`
}

type problemsWire struct {
	Binding string `json:"binding"`
	Source  Source `json:"source"`
	Plugin  string `json:"plugin,omitempty"`
	Filter  string `json:"filter,omitempty"`
	Limit   int    `json:"limit"`
}

func (b ProblemsBinding) wire() problemsWire {
	return problemsWire{Binding: BindingVersion, Source: SourceProblems, Plugin: b.Plugin, Filter: b.Filter, Limit: b.Limit}
}

type organizationWire struct {
	Binding string `json:"binding"`
	Source  Source `json:"source"`
	Read    string `json:"read"`

	Plugin     string `json:"plugin,omitempty"`
	Connection string `json:"connection,omitempty"`
	Folder     string `json:"folder,omitempty"`
	Page       int    `json:"page,omitzero"`
}

func (b OrganizationBinding) wire() organizationWire {
	return organizationWire{Binding: BindingVersion, Source: SourceOrganization, Read: b.Read, Plugin: b.Plugin, Connection: b.Connection, Folder: b.Folder, Page: b.Page}
}

type unionWire struct {
	Binding        string                `json:"binding"`
	Source         Source                `json:"source"`
	Plugin         string                `json:"plugin"`
	Type           string                `json:"type"`
	Connections    []string              `json:"connections,omitempty"`
	Folder         string                `json:"folder,omitempty"`
	Scope          resourcev2.QueryScope `json:"scope,omitempty"`
	Representation string                `json:"representation,omitempty"`
}

func (b UnionBinding) wire() unionWire {
	return unionWire{
		Binding: BindingVersion, Source: SourceUnion, Plugin: b.Plugin, Type: b.Type, Connections: b.Connections, Folder: b.Folder, Scope: b.Scope, Representation: b.Representation,
	}
}

func (b ResourcesBinding) wire() resourcesWire {
	var w resourcesWire
	w.Binding, w.Source = BindingVersion, SourceResources
	w.Plugin, w.Connection, w.Type, w.Scope, w.Representation = b.Plugin, b.Connection, b.Type, b.Scope, b.Representation
	w.Updates = b.Updates
	return w
}

func (b ObjectBinding) wire() objectWire {
	var w objectWire
	w.Binding, w.Source = BindingVersion, SourceObject
	w.Plugin, w.Subject, w.Representation, w.Require = b.Plugin, b.Subject, b.Representation, b.Require
	return w
}

func (b GraphBinding) wire() graphWire {
	var w graphWire
	w.Binding, w.Source = BindingVersion, SourceGraph
	w.Plugin, w.Read, w.Request = b.Plugin, b.Read, b.Request
	return w
}

func (b ReadBinding) wire() readWire {
	var w readWire
	w.Binding, w.Source = BindingVersion, SourceRead
	w.Plugin, w.Action, w.Target, w.Params = b.Plugin, b.Action, b.Target, b.paramsOrNull()
	return w
}

func (b SchemaBinding) wire() schemaWire {
	var w schemaWire
	w.Binding, w.Source = BindingVersion, SourceSchema
	w.Plugin, w.Connection, w.Type, w.Path = b.Plugin, b.Connection, b.Type, b.Path
	return w
}

func (b CountsBinding) wire() countsWire {
	var w countsWire
	w.Binding, w.Source = BindingVersion, SourceCounts
	w.Plugin, w.Connection, w.Types, w.Scope = b.Plugin, b.Connection, b.Types, b.Scope
	return w
}

// paramsOrNull is the input of the action: the null value when the binding names none.
func (b ReadBinding) paramsOrNull() resourcev2.Value {
	if b.Params.Kind == "" {
		// Keep every payload: the SDK must reject a nonzero value without a kind.
		b.Params.Kind = nullKind
	}
	return b.Params
}

// nullKind is the kind of the null resource value.
const nullKind = "null"

func nullValue() resourcev2.Value {
	var null resourcev2.Value
	null.Kind = nullKind
	return null
}

// MarshalJSON writes the canonical wire form, refusing a value that the decoder would refuse.
func (b ResourcesBinding) MarshalJSON() ([]byte, error) { return marshalBinding(b) }

// MarshalJSON writes the canonical wire form, refusing a value that the decoder would refuse.
func (b ObjectBinding) MarshalJSON() ([]byte, error) { return marshalBinding(b) }

// MarshalJSON writes the canonical wire form, refusing a value that the decoder would refuse.
func (b GraphBinding) MarshalJSON() ([]byte, error) { return marshalBinding(b) }

// MarshalJSON writes the canonical wire form, refusing a value that the decoder would refuse.
func (b ReadBinding) MarshalJSON() ([]byte, error) { return marshalBinding(b) }

// MarshalJSON writes the canonical wire form, refusing a value that the decoder would refuse.
func (b SchemaBinding) MarshalJSON() ([]byte, error) { return marshalBinding(b) }

// MarshalJSON writes the canonical wire form, refusing a value that the decoder would refuse.
func (b CountsBinding) MarshalJSON() ([]byte, error) { return marshalBinding(b) }

// MarshalJSON writes the canonical wire form, refusing a value that the decoder would refuse.
func (b ProblemsBinding) MarshalJSON() ([]byte, error) { return marshalBinding(b) }

// MarshalJSON writes the canonical wire form of the binding.
func (b OrganizationBinding) MarshalJSON() ([]byte, error) { return marshalBinding(b) }

// MarshalJSON writes the canonical wire form of the binding.
func (b UnionBinding) MarshalJSON() ([]byte, error) { return marshalBinding(b) }

func marshalBinding(b Binding) ([]byte, error) {
	_, data, err := b.checked()
	return data, err
}

func (b ResourcesBinding) checked() (Binding, []byte, error) {
	if err := b.validate(); err != nil {
		return nil, nil, err
	}
	return checkedWire(b, b.wire())
}

func (b ObjectBinding) checked() (Binding, []byte, error) {
	if err := b.validate(); err != nil {
		return nil, nil, err
	}
	return checkedWire(b, b.wire())
}

func (b GraphBinding) checked() (Binding, []byte, error) {
	if err := b.validate(); err != nil {
		return nil, nil, err
	}
	request, err := graphRequest(b.Read, b.Request)
	if err != nil {
		return nil, nil, refuse("request", reasonInvalid)
	}
	b.Request = request
	return checkedWire(b, b.wire())
}

func (b ReadBinding) checked() (Binding, []byte, error) {
	if err := b.validate(); err != nil {
		return nil, nil, err
	}
	return checkedWire(b, b.wire())
}

func (b SchemaBinding) checked() (Binding, []byte, error) {
	if err := b.validate(); err != nil {
		return nil, nil, err
	}
	return checkedWire(b, b.wire())
}

// checked puts the types in one order, each once, and drops the constraints that select every value: two readers that ask for the same counts share one upstream however they wrote them.
func (b CountsBinding) checked() (Binding, []byte, error) {
	if err := b.validate(); err != nil {
		return nil, nil, err
	}
	b.Types = slices.Compact(slices.Sorted(slices.Values(b.Types)))
	b.Scope = slices.DeleteFunc(slices.Clone(b.Scope), func(c resourcev2.ScopeConstraint) bool { return c.Match == resourcev2.ScopeAny })
	if len(b.Scope) == 0 {
		b.Scope = nil
	}
	return checkedWire(b, b.wire())
}

// checked says the limit that no number asks for, so that both ways of asking for it share one upstream.
func (b ProblemsBinding) checked() (Binding, []byte, error) {
	if err := b.validate(); err != nil {
		return nil, nil, err
	}
	b.Limit = cmp.Or(b.Limit, DefaultProblemRows)
	return checkedWire(b, b.wire())
}

func (b OrganizationBinding) checked() (Binding, []byte, error) {
	if err := b.validate(); err != nil {
		return nil, nil, err
	}
	return checkedWire(b, b.wire())
}

func (b UnionBinding) checked() (Binding, []byte, error) {
	if err := b.validate(); err != nil {
		return nil, nil, err
	}
	return checkedWire(b, b.wire())
}

// checkedWire charges the complete encoding, before the key drops any fields. Count the depth of the enclosing binding too, not just the depth of its params or request.
func checkedWire(b Binding, wire any) (Binding, []byte, error) {
	data, err := canonicalOf(wire)
	if err != nil {
		return nil, nil, err
	}
	if err = checkBudget(data); err != nil {
		return nil, nil, err
	}
	return b, data, nil
}
