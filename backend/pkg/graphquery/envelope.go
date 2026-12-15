package graphquery

import (
	"bytes"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// What the history names an environment in, in the references of an envelope: the node, the two ends of an edge and a population that was not observed.
type envelopeRef struct {
	Env   string `json:"env"`
	Kind  string `json:"kind"`
	Scope string `json:"scope"`
	Name  string `json:"name"`
}

// What a window is told of them: the connection of the caller that observes the resource or the population.
type windowRef struct {
	Connection string `json:"connection"`
	Kind       string `json:"kind"`
	Scope      string `json:"scope"`
	Name       string `json:"name"`
}

// envelopeBroken is the answer to an envelope that cannot be named in the caller's terms. It says nothing of the envelope.
func envelopeBroken() error {
	return resourcev2.NewError("INTERNAL", "Graph history returned an answer that cannot be shown.")
}

// envelopeOf names an envelope the history answered with in the terms of the caller. Every "env" of a reference, the node of the graph, the two ends of an edge
// and the populations that were not observed, is located through the call and written as "connection"; the version is the window's. Nothing else of the envelope
// is read, changed or copied but as bytes, so a member that this version does not know, as a window ignores it, passes on as it came. A member is matched
// without regard to case, as the host matched it when it checked the envelope against what the caller may read, and is written as it is spelt here: a reference
// that the host read is never left as the history wrote it. A reference that cannot be located fails the call, as every resource that cannot be named does.
func (c *call) envelopeOf(raw json.RawMessage) (json.RawMessage, error) {
	if isNull(raw) {
		return nil, envelopeBroken()
	}
	translation := translation{call: c, connections: make(map[graphhistory.Ref]string)}
	changed, err := translation.envelope(raw)
	if err != nil {
		return nil, err
	}
	return changed, nil
}

type translation struct {
	call        *call
	connections map[graphhistory.Ref]string
}

// connection names the connection that observes what a reference names, located once for each reference of the envelope.
func (t *translation) connection(ref graphhistory.Ref) (string, error) {
	if known, ok := t.connections[ref]; ok {
		return known, nil
	}
	connection, err := t.call.connectionOf(ref)
	if err != nil {
		return "", err
	}
	t.connections[ref] = connection
	return connection, nil
}

func (t *translation) envelope(raw json.RawMessage) (json.RawMessage, error) {
	return object(raw, func(root map[string]json.RawMessage) error {
		for key := range root {
			if strings.EqualFold(key, "version") {
				delete(root, key)
			}
		}
		root["version"] = json.RawMessage(strconv.Itoa(StatementEnvelopeVersion))
		if err := rewrite(root, "graph", func(graph json.RawMessage) (json.RawMessage, error) { return object(graph, t.graph) }); err != nil {
			return err
		}
		return rewrite(root, "meta", func(meta json.RawMessage) (json.RawMessage, error) { return object(meta, t.meta) })
	})
}

func (t *translation) graph(graph map[string]json.RawMessage) error {
	if err := rewrite(graph, "nodes", func(nodes json.RawMessage) (json.RawMessage, error) {
		return list(nodes, func(node json.RawMessage) (json.RawMessage, error) {
			return object(node, func(members map[string]json.RawMessage) error { return rewrite(members, "ref", t.ref) })
		})
	}); err != nil {
		return err
	}
	return rewrite(graph, "edges", func(edges json.RawMessage) (json.RawMessage, error) {
		return list(edges, func(edge json.RawMessage) (json.RawMessage, error) {
			return object(edge, func(members map[string]json.RawMessage) error {
				if err := rewrite(members, "src_ref", t.ref); err != nil {
					return err
				}
				return rewrite(members, "dst_ref", t.ref)
			})
		})
	})
}

func (t *translation) meta(meta map[string]json.RawMessage) error {
	return rewrite(meta, "unobserved", func(populations json.RawMessage) (json.RawMessage, error) { return list(populations, t.ref) })
}

// ref names a reference of the envelope in the caller's terms, and keeps nothing of it that was not named: a member of a reference the seam does not describe is
// not passed on.
func (t *translation) ref(raw json.RawMessage) (json.RawMessage, error) {
	var ref envelopeRef
	if err := json.Unmarshal(raw, &ref); err != nil {
		return nil, envelopeBroken()
	}
	connection, err := t.connection(graphhistory.Ref{Environment: graphhistory.Environment(ref.Env), Type: ref.Kind, Scope: ref.Scope, Name: ref.Name})
	if err != nil {
		return nil, err
	}
	return encode(windowRef{Connection: connection, Kind: ref.Kind, Scope: ref.Scope, Name: ref.Name})
}

// rewrite changes the member of an object that has a name, in whichever case it was written, and writes it under the name as it is spelt here.
func rewrite(members map[string]json.RawMessage, name string, change func(json.RawMessage) (json.RawMessage, error)) error {
	var spellings []string
	for key := range members {
		if strings.EqualFold(key, name) {
			spellings = append(spellings, key)
		}
	}
	for _, key := range spellings {
		changed, err := change(members[key])
		if err != nil {
			return err
		}
		delete(members, key)
		members[name] = changed
	}
	return nil
}

// object changes the members of a JSON object, and leaves null as it is.
func object(raw json.RawMessage, change func(map[string]json.RawMessage) error) (json.RawMessage, error) {
	if isNull(raw) {
		return raw, nil
	}
	var members map[string]json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil || members == nil {
		return nil, envelopeBroken()
	}
	if err := change(members); err != nil {
		return nil, err
	}
	return encode(members)
}

// list changes each element of a JSON array, and leaves null as it is.
func list(raw json.RawMessage, change func(json.RawMessage) (json.RawMessage, error)) (json.RawMessage, error) {
	if isNull(raw) {
		return raw, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, envelopeBroken()
	}
	for i, item := range items {
		changed, err := change(item)
		if err != nil {
			return nil, err
		}
		items[i] = changed
	}
	return encode(items)
}

func isNull(raw json.RawMessage) bool { return bytes.Equal(bytes.TrimSpace(raw), []byte("null")) }

// encode writes a value as JSON the way the history wrote the envelope: no escaping of what HTML reads, so that the bytes of the text of a cell are its own.
func encode(value any) (json.RawMessage, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, envelopeBroken()
	}
	return bytes.TrimRight(buffer.Bytes(), "\n"), nil
}
