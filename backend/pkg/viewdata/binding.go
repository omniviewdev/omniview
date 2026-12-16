package viewdata

import (
	"encoding/json"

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
	// SourceProblems is a name that the format reserves for the problems arm. A binding that uses it is refused as unsupported until the checks phase adds the arm.
	SourceProblems Source = "problems"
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

// First says whether a collection is given an early first page while its snapshot is read.
type First string

// The values of First. They are declared together, in one block of one file.
const (
	// FirstNone gives no early page: the rows come with the snapshot.
	FirstNone First = "none"
	// FirstPage gives one page read once for every reader, replaced by the snapshot when it ends.
	FirstPage First = "page"
)

// Binding is one decoded binding: a value of one of the arm types [ResourcesBinding], [ObjectBinding], [GraphBinding], [ReadBinding] and [SchemaBinding]. It is
// plain data, copied by value, and never changed after [Decode] returns it. Its JSON form is the wire form that the package doc describes: a value marshals to what
// [Decode] reads.
//
// The type is sealed. A switch over it lists every arm, and the checker of sum types holds a later arm to every switch that is written now.
//
//sumtype:decl
type Binding interface {
	// Source says which arm the binding is of.
	Source() Source
	json.Marshaler
	// validate refuses a value that [Decode] would refuse, with the field named. A value that [Decode] returned has passed it.
	validate() error
	// canonical writes the fields of the binding that name its upstream, and no field that a reader chooses for itself, as JSON with its keys sorted at every
	// level. [KeyOf] hashes it.
	canonical() ([]byte, error)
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
	// First says whether the collection is given an early first page. A reader chooses it for itself: it is not part of the key.
	First First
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
}

// GraphBinding is one read of the graph hub: a verb of the hub, and the request value that the hub defines for it.
type GraphBinding struct {
	// Read is the hub verb: a lower camel case word, such as neighbourhood. The arm holds the table of the verbs it reads, and refuses another as unsupported.
	Read string
	// Request is the hub's request value for the verb, exactly as the hub's package defines it, as JSON with its keys sorted at every level. The hub validates it
	// when the arm reads: the decoder only holds it to be one object.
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

// The wire forms. A field that a reader chooses for itself is a pointer, so that the key leaves it out and the value writes it. Each struct writes the members that the
// arm has, and the order of its fields is the order a value is written in: the key sorts them again.

type resourcesWire struct {
	Binding        string                `json:"binding"`
	Source         Source                `json:"source"`
	Plugin         string                `json:"plugin"`
	Connection     string                `json:"connection"`
	Type           string                `json:"type"`
	Scope          resourcev2.QueryScope `json:"scope,omitempty"`
	Representation string                `json:"representation,omitempty"`
	Updates        Updates               `json:"updates"`
	First          *First                `json:"first,omitempty"`
}

type objectWire struct {
	Binding        string             `json:"binding"`
	Source         Source             `json:"source"`
	Plugin         string             `json:"plugin"`
	Subject        resourcev2.Subject `json:"subject"`
	Representation string             `json:"representation,omitempty"`
}

type graphWire struct {
	Binding string          `json:"binding"`
	Source  Source          `json:"source"`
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

func (b ResourcesBinding) wire(first *First) resourcesWire {
	var w resourcesWire
	w.Binding, w.Source = BindingVersion, SourceResources
	w.Plugin, w.Connection, w.Type, w.Scope, w.Representation = b.Plugin, b.Connection, b.Type, b.Scope, b.Representation
	w.Updates, w.First = b.Updates, first
	return w
}

func (b ObjectBinding) wire() objectWire {
	var w objectWire
	w.Binding, w.Source = BindingVersion, SourceObject
	w.Plugin, w.Subject, w.Representation = b.Plugin, b.Subject, b.Representation
	return w
}

func (b GraphBinding) wire() graphWire {
	var w graphWire
	w.Binding, w.Source = BindingVersion, SourceGraph
	w.Read, w.Request = b.Read, b.Request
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

// paramsOrNull is the input of the action: the null value when the binding names none.
func (b ReadBinding) paramsOrNull() resourcev2.Value {
	if b.Params.Kind == "" {
		return nullValue()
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

// MarshalJSON writes the wire form of the binding, refusing a value that the decoder would refuse.
func (b ResourcesBinding) MarshalJSON() ([]byte, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(b.wire(&b.First))
}

// MarshalJSON writes the wire form of the binding, refusing a value that the decoder would refuse.
func (b ObjectBinding) MarshalJSON() ([]byte, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(b.wire())
}

// MarshalJSON writes the wire form of the binding, refusing a value that the decoder would refuse.
func (b GraphBinding) MarshalJSON() ([]byte, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(b.wire())
}

// MarshalJSON writes the wire form of the binding, refusing a value that the decoder would refuse.
func (b ReadBinding) MarshalJSON() ([]byte, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(b.wire())
}

// MarshalJSON writes the wire form of the binding, refusing a value that the decoder would refuse.
func (b SchemaBinding) MarshalJSON() ([]byte, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}
	return json.Marshal(b.wire())
}

func (b ResourcesBinding) canonical() ([]byte, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}
	return canonicalOf(b.wire(nil))
}

func (b ObjectBinding) canonical() ([]byte, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}
	return canonicalOf(b.wire())
}

func (b GraphBinding) canonical() ([]byte, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}
	return canonicalOf(b.wire())
}

func (b ReadBinding) canonical() ([]byte, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}
	return canonicalOf(b.wire())
}

func (b SchemaBinding) canonical() ([]byte, error) {
	if err := b.validate(); err != nil {
		return nil, err
	}
	return canonicalOf(b.wire())
}
