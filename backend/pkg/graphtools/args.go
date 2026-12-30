package graphtools

import (
	"bytes"
	"encoding/json"
	"strconv"
	"time"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The schemas of the arguments are closed: every object names its members, and a member that a tool does not name is refused. The numbers of arguments carry no bounds here: the hub holds each to
// its own, and says which in its sentence, where a schema would only say that the arguments do not match.

func property(kind sdkaction.SchemaType, description string) sdkaction.SchemaProperty {
	return sdkaction.SchemaProperty{
		Type: kind, Description: description, Enum: nil, Minimum: nil, Maximum: nil, MinLength: nil, Properties: nil, Required: nil, AdditionalProperties: nil, Items: nil,
	}
}

// text is a string that may be empty.
func text(description string) sdkaction.SchemaProperty {
	return property(sdkaction.SchemaString, description)
}

// name is a string of at least one character.
func name(description string) sdkaction.SchemaProperty {
	p := property(sdkaction.SchemaString, description)
	p.MinLength = new(uint64(1))
	return p
}

func integer(description string) sdkaction.SchemaProperty {
	return property(sdkaction.SchemaInteger, description)
}

func flag(description string) sdkaction.SchemaProperty {
	return property(sdkaction.SchemaBoolean, description)
}

func choice(description string, values ...string) sdkaction.SchemaProperty {
	p := property(sdkaction.SchemaString, description)
	p.Enum = values
	return p
}

func list(description string, items sdkaction.SchemaProperty) sdkaction.SchemaProperty {
	p := property(sdkaction.SchemaArray, description)
	p.Items = &items
	return p
}

// object is a closed object: it has the members it names and no other.
func object(description string, members map[string]sdkaction.SchemaProperty, required ...string) sdkaction.SchemaProperty {
	p := property(sdkaction.SchemaObject, description)
	p.Properties, p.Required, p.AdditionalProperties = members, required, new(false)
	return p
}

// closed is the root schema of the arguments of a tool: a closed object.
func closed(members map[string]sdkaction.SchemaProperty, required ...string) sdkaction.Schema {
	return sdkaction.Schema{Properties: members, Required: required, Description: "", AdditionalProperties: new(false)}
}

func instantSchema(description string) sdkaction.SchemaProperty {
	return text(description + " An RFC 3339 time, such as 2026-12-16T10:00:00Z.")
}

func connectionSchema() sdkaction.SchemaProperty {
	return object("A connection of a plugin.", map[string]sdkaction.SchemaProperty{
		"plugin":        name("The id of the plugin."),
		"connection_id": name("The id of the connection."),
	}, "plugin", "connection_id")
}

func connectionsSchema(description string) sdkaction.SchemaProperty {
	return list(description, connectionSchema())
}

func referenceSchema() sdkaction.SchemaProperty {
	entry := object("One identity dimension of the resource.", map[string]sdkaction.SchemaProperty{
		"dimension": name("The name of the dimension."),
		argValue:    text("Its value."),
	}, "dimension", "value")
	address := object("What identifies the resource.", map[string]sdkaction.SchemaProperty{
		"provider":  name("The provider."),
		"authority": name("The authority."),
		"type":      name("The resource type."),
		"scope":     list("The identity dimensions of the type, each once. Empty when it has none.", entry),
		"id":        name("The identifier of the resource."),
	}, "provider", "authority", "type", "scope", "id")
	return object("The reference of a resource, as a node of an answer or a resource tool gives it.", map[string]sdkaction.SchemaProperty{
		"address":     address,
		"incarnation": text("The incarnation of the object. When given, it must be the recorded one."),
	}, "address")
}

func targetSchema(description string) sdkaction.SchemaProperty {
	return object(description, map[string]sdkaction.SchemaProperty{
		"plugin":        name("The id of the plugin."),
		"connection_id": name("The id of the connection."),
		"reference":     referenceSchema(),
	}, "plugin", "connection_id", "reference")
}

func relationshipsSchema() sdkaction.SchemaProperty {
	return list("Follow only these relationships, by name, at most "+strconv.Itoa(graphquery.MaxRelationshipFilters)+" of them. Omit to follow every one.", text("A relationship."))
}

const invalidArguments = "The arguments are not the ones this tool takes."

// decode reads the arguments of a call into a request, and refuses a member the request does not have. The schema refused it already: this is what holds when a family is called without
// the relay in front of it.
func decode(arguments json.RawMessage, into any) error {
	decoder := json.NewDecoder(bytes.NewReader(arguments))
	decoder.DisallowUnknownFields()
	if decoder.Decode(into) != nil {
		return invalid(invalidArguments)
	}
	return nil
}

// connectionArg is a connection an argument names.
type connectionArg struct {
	Plugin       string `json:"plugin"`
	ConnectionID string `json:"connection_id"`
}

// connections are the connections a call names. The first is the one the call is about: a session that may not read it is refused. The others are read as far as the session may read them, and the
// answer says which it did not read.
type connections []connectionArg

// check refuses a call that names none when it needs one, and one that names more than a read may reach.
func (c connections) check(needed bool) error {
	if needed && len(c) == 0 {
		return invalid("Name at least one connection.")
	}
	if len(c) > access.MaxConnections {
		return invalid("Name at most " + strconv.Itoa(access.MaxConnections) + " connections.")
	}
	return nil
}

// hub is the connection the read is about, and the others it reads with it.
func (c connections) hub() (graphquery.Target, []graphquery.Option) {
	var target graphquery.Target
	if len(c) == 0 {
		return target, nil
	}
	target = graphquery.Target{PluginID: c[0].Plugin, Route: resourcev2.AccessRoute{Connection: c[0].ConnectionID}, Reference: nil}
	extra := make([]invocation.Target, 0, len(c)-1)
	for _, other := range c[1:] {
		extra = append(extra, invocation.Target{Provider: other.Plugin, Connection: other.ConnectionID, ResourceType: "", Object: "", Action: "", Scope: nil})
	}
	if len(extra) == 0 {
		return target, nil
	}
	return target, []graphquery.Option{graphquery.WithTargets(extra...)}
}

// admissions are what the boundary admits first: the connection the call is about, and none when it names none.
func (c connections) admissions() []invocation.Target {
	if len(c) == 0 {
		return nil
	}
	return []invocation.Target{{Provider: c[0].Plugin, Connection: c[0].ConnectionID, ResourceType: "", Object: "", Action: "", Scope: nil}}
}

// targetArg is a resource an argument names: its plugin, its connection and its reference.
type targetArg struct {
	Plugin       string                       `json:"plugin"`
	ConnectionID string                       `json:"connection_id"`
	Reference    resourcev2.ResourceReference `json:"reference"`
}

// check refuses a reference that is not one: the hub reads a resource it is not given the means to find, and no more than the address names.
func (t targetArg) check() error {
	if resourcev2.ValidateAddress(t.Reference.Address) != nil || (t.Reference.Incarnation != nil && !graphquery.ValidText(*t.Reference.Incarnation)) {
		return invalid("The reference is not a valid resource reference.")
	}
	return nil
}

// hub is the target of a read of the hub. The reference is the hub's own copy.
func (t targetArg) hub() graphquery.Target {
	reference := t.Reference
	return graphquery.Target{PluginID: t.Plugin, Route: resourcev2.AccessRoute{Connection: t.ConnectionID}, Reference: &reference}
}

// admission is what the boundary admits for the resource.
func (t targetArg) admission() invocation.Target {
	return invocation.ResourceTarget(t.Plugin, t.ConnectionID, t.Reference.Address)
}

// instantOf reads an instant of an argument: an RFC 3339 time, after the epoch, and none when the argument is empty.
func instantOf(argument string) (graphquery.Instant, error) {
	if argument == "" {
		return "", nil
	}
	at, err := time.Parse(time.RFC3339Nano, argument)
	if err != nil || at.UnixMicro() <= 0 {
		return "", invalid("An instant is an RFC 3339 time after 1970, such as 2026-12-16T10:00:00Z.")
	}
	return graphquery.Instant(strconv.FormatInt(at.UnixMicro(), 10)), nil
}

// instantsOf reads the two ends of a window.
func instantsOf(from, to string) (graphquery.Instant, graphquery.Instant, error) {
	start, err := instantOf(from)
	if err != nil {
		return "", "", err
	}
	end, err := instantOf(to)
	return start, end, err
}

// orDefault is the number an argument gave, or the one a tool takes when it gave none.
func orDefault(given *int, otherwise int) int {
	if given == nil {
		return otherwise
	}
	return *given
}
