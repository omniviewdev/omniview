package graphhistory

import (
	"bytes"
	"encoding/json"
	"strings"
)

// The host reads the envelope of a statement with a parser that matches the name of a member without regard to case, and the
// window reads it with one that matches exactly: an object that names a member twice, or in two spellings, can mean one thing to the
// host, which checks it against the allow list, and another to the window, which draws it. An envelope whose objects, those the host
// reads, name a member more than once or in two spellings is refused, so that what the host checked is what the window draws.

// exactEnvelope refuses an envelope that names a member of an object the host reads twice or in two spellings.
func exactEnvelope(raw json.RawMessage) error {
	root, err := exactMembers(raw)
	if err != nil {
		return err
	}
	if err = exactObjects(root["columns"]); err != nil {
		return err
	}
	if err = exactGraph(root["graph"]); err != nil {
		return err
	}
	return exactMeta(root["meta"])
}

// exactGraph checks the graph, each node and edge of it, and the references they hold.
func exactGraph(raw json.RawMessage) error {
	if absent(raw) {
		return nil
	}
	members, err := exactMembers(raw)
	if err != nil {
		return err
	}
	for _, list := range [...]string{"nodes", "edges"} {
		items, listErr := exactList(members[list])
		if listErr != nil {
			return listErr
		}
		for _, item := range items {
			if err = exactResource(item); err != nil {
				return err
			}
		}
	}
	return nil
}

// exactResource checks a node or an edge and the references it holds, and that it spells the names of its instants as the package
// documentation writes them: a parser that matches without regard to case would read the instants the window does not.
func exactResource(raw json.RawMessage) error {
	fields, err := exactMembers(raw)
	if err != nil {
		return err
	}
	for name := range fields {
		if misspeltTimeMember(name) {
			return answerBroken("a node or a relationship spells the name of one of its instants in another way than the seam writes it")
		}
	}
	for _, name := range [...]string{"ref", "src_ref", "dst_ref", "via"} {
		if value := fields[name]; !absent(value) {
			if _, err = exactMembers(value); err != nil {
				return err
			}
		}
	}
	return nil
}

// exactMeta checks the meta and the populations it says were not observed.
func exactMeta(raw json.RawMessage) error {
	if absent(raw) {
		return nil
	}
	members, err := exactMembers(raw)
	if err != nil {
		return err
	}
	return exactObjects(members["unobserved"])
}

// exactObjects checks every object of a list. An absent list, or a null one, holds none.
func exactObjects(raw json.RawMessage) error {
	items, err := exactList(raw)
	if err != nil {
		return err
	}
	for _, item := range items {
		if _, err = exactMembers(item); err != nil {
			return err
		}
	}
	return nil
}

func exactList(raw json.RawMessage) ([]json.RawMessage, error) {
	if absent(raw) {
		return nil, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, answerBroken("the envelope holds a member that is not the list this package describes")
	}
	return items, nil
}

func absent(raw json.RawMessage) bool {
	trimmed := bytes.TrimSpace(raw)
	return len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null"))
}

// exactMembers returns the members of an object, and refuses one that names a member twice or in two spellings.
func exactMembers(raw json.RawMessage) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	if token, err := decoder.Token(); err != nil || token != json.Delim('{') {
		return nil, answerBroken("the envelope is not the JSON object this package describes")
	}
	members := make(map[string]json.RawMessage)
	for decoder.More() {
		token, err := decoder.Token()
		name, isName := token.(string)
		if err != nil || !isName {
			return nil, answerBroken("the envelope is not the JSON object this package describes")
		}
		var value json.RawMessage
		if err = decoder.Decode(&value); err != nil {
			return nil, answerBroken("the envelope is not the JSON object this package describes")
		}
		for seen := range members {
			if strings.EqualFold(seen, name) {
				return nil, answerBroken("an object of the envelope names a member twice, or in two spellings")
			}
		}
		members[name] = value
	}
	return members, nil
}
