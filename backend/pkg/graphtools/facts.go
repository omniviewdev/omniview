package graphtools

import (
	"bytes"
	"encoding/json"
	"strconv"

	"github.com/omniviewdev/omniview/backend/pkg/graphquery"
	sdkaction "github.com/omniviewdev/plugin-sdk/pkg/action"
)

// The recorded facts of resources, and the counts that the hub makes of them. A fact is a value that a plugin recorded of a resource, such as the phase of a pod: the request names which it wants, and
// the hub holds each answer to the names that were asked. What a fact says comes from a cluster, as a name does, so an agent reads it as it reads any text of an answer: made plain, then redacted.

// attributesSchema is the argument that names the recorded facts to return, in the words of the tool that takes it.
func attributesSchema(what string) sdkaction.SchemaProperty {
	return list("The recorded facts to return on "+what+", by name, at most "+strconv.Itoa(graphquery.MaxAttributeNames)+" of them. A resource holds only the facts it has. Omit for none.",
		name("The name of a recorded fact, as the plugin declares it."))
}

// value reads one JSON value of an answer that a plugin recorded and makes it safe for an agent: every string in it, and every name of an object, is plain and redacted. It says nothing for a value
// that is not JSON, which the answer is held back for: it is told that entries were withheld. A value that is a number, a flag or null is kept as it was written.
func (m *mapper) value(raw json.RawMessage) json.RawMessage {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	var read any
	if decoder.Decode(&read) != nil || decoder.More() {
		m.withheld = true
		return nil
	}
	encoded, err := json.Marshal(m.fact(read))
	if err != nil {
		m.withheld = true
		return nil
	}
	return encoded
}

// fact makes a decoded JSON value safe. Numbers keep their digits as they were written.
func (m *mapper) fact(value any) any {
	switch v := value.(type) {
	case string:
		return m.text(v)
	case map[string]any:
		clean := make(map[string]any, len(v))
		for key, member := range v {
			clean[m.text(key)] = m.fact(member)
		}
		return clean
	case []any:
		clean := make([]any, len(v))
		for i := range v {
			clean[i] = m.fact(v[i])
		}
		return clean
	}
	return value
}

// facts reads the recorded facts of one resource: the JSON object of those the request named that the resource holds. It is nothing for a resource that holds none, which an agent that named the facts
// already knows from a name that is not there.
func (m *mapper) facts(raw json.RawMessage) json.RawMessage {
	shown := m.value(raw)
	if len(shown) == 0 || string(shown) == "{}" {
		return nil
	}
	if shown[0] != '{' {
		m.withheld = true
		return nil
	}
	return shown
}

// count is a number that the history counted: exact, unless at_least says that a bound stopped the count and there are n or more. A count is never "about", and a number that a bound stopped is
// never shown as an exact one.
type count struct {
	N       int  `json:"n"`
	AtLeast bool `json:"at_least"`
}

func countOf(c graphquery.Count) count { return count{N: c.N, AtLeast: c.AtLeast} }

// relationshipCount is the resources of one type that a walk reached by one relationship, in one direction. A resource is counted once, by the last step of the shortest walk to it.
type relationshipCount struct {
	Relationship string `json:"relationship"`
	Sense        string `json:"sense"`
	// Direction is down when the walk followed the relationship the way it reads, and up when it followed it against the way it reads.
	Direction string `json:"direction"`
	Type      string `json:"type"`
	Count     count  `json:"count"`
}

// attributeCount is the resources of a count that hold one value of a recorded fact. It has no value for the resources that hold no such fact.
type attributeCount struct {
	Value json.RawMessage `json:"value,omitempty"`
	Count count           `json:"count"`
}

// counts is the first hop around a resource, counted and never listed: the resources one relationship away, whatever depth the walk of the answer reached and however many nodes it held.
type counts struct {
	// Total is how many distinct resources the first hop reaches. It is not there when reason says why.
	Total          *count              `json:"total,omitempty"`
	ByRelationship []relationshipCount `json:"by_relationship"`
	// ByAttribute partitions the total by the value of the fact that was named. It is not there when none was.
	ByAttribute []attributeCount `json:"by_attribute,omitempty"`
	// Reason says why there is no total: notCounted means that the session cannot be shown to read every resource that would be counted.
	Reason string `json:"reason,omitempty"`
}

func (m *mapper) counts(c *graphquery.Counts) *counts {
	if c == nil {
		return nil
	}
	shown := &counts{Total: nil, ByRelationship: make([]relationshipCount, len(c.ByRelationship)), ByAttribute: nil, Reason: string(c.Reason)}
	if c.Total != nil {
		total := countOf(*c.Total)
		shown.Total = &total
	}
	for i := range c.ByRelationship {
		g := &c.ByRelationship[i]
		shown.ByRelationship[i] = relationshipCount{
			Relationship: m.text(g.Relationship), Sense: string(g.Sense), Direction: string(g.Direction), Type: m.text(g.Type), Count: countOf(g.Count),
		}
	}
	for i := range c.ByAttribute {
		shown.ByAttribute = append(shown.ByAttribute, attributeCount{Value: m.value(c.ByAttribute[i].Value), Count: countOf(c.ByAttribute[i].Count)})
	}
	return shown
}

// countRow is how many resources of one type one connection reads, or why it says no number: a type that the connection cannot list is not counted as zero.
type countRow struct {
	Plugin       string `json:"plugin"`
	ConnectionID string `json:"connection_id"`
	Type         string `json:"type"`
	// Count is not there when reason says why.
	Count *count `json:"count,omitempty"`
	// Reason is pending (the connection does not read the type yet, ask again), refused (the plugin refused to list it), neverRecorded (nothing was recorded of the type) or notCounted (the session
	// cannot be shown to read every resource that would be counted).
	Reason string `json:"reason,omitempty"`
}

func (m *mapper) countRows(rows []graphquery.CountRow) []countRow {
	shown := make([]countRow, len(rows))
	for i := range rows {
		shown[i] = countRow{Plugin: m.text(rows[i].Plugin), ConnectionID: m.text(rows[i].Connection), Type: m.text(rows[i].Type), Count: nil, Reason: string(rows[i].Reason)}
		if rows[i].Count != nil {
			n := countOf(*rows[i].Count)
			shown[i].Count = &n
		}
	}
	return shown
}
