package keymap

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/omniviewdev/plugin-sdk/pkg/action"
)

// The keymap.bindings setting holds what a person chose as one JSON document. Version 2 (the one written now):
//
//	{ "version": 2, "revision": 12, "active": "user-1",
//	  "schemes": [ { "id": "user-1", "title": "macOS copy", "parent": "macos",
//	                 "bindings": [ { "command": "host.tab.close", "chords": ["Mod+W"], "contexts": ["tabs"] }, { "command": "host.panel.toggle", "chords": [] } ],
//	                 "actions": [ …the accepted plugin action chords… ] } ] }
//
// "active" is a built-in scheme or one of "schemes"; a scheme derives from a built-in one or from another of "schemes". An entry of "bindings" with no chords leaves its command
// unbound. Version 1, which a build before schemes wrote, held `bindings: [{ kind: "command", command, chord }, { kind: "action", … }]` for the root scheme.

const (
	// DocumentVersion is the version of the document that a person's choices are written in.
	DocumentVersion = 2
	// LegacyDocumentVersion is the version that DocumentVersion replaced; ParseSelection still reads it.
	LegacyDocumentVersion = 1

	maxSchemeID = 64
)

// UserScheme is a scheme a person made. Entries of Bindings and Actions are left as the window wrote them: one it cannot read is its to leave out, not a reason to refuse the document.
type UserScheme struct {
	ID       string            `json:"id"`
	Title    string            `json:"title"`
	Parent   string            `json:"parent"`
	Bindings []json.RawMessage `json:"bindings"`
	Actions  []json.RawMessage `json:"actions,omitempty"`
}

// Document is a version 2 document of a person's choices.
type Document struct {
	Version  int          `json:"version"`
	Revision int64        `json:"revision"`
	Active   string       `json:"active"`
	Schemes  []UserScheme `json:"schemes"`
}

// ParseDocument reads the structure of a version 2 document: the revision, the schemes and what they derive from, and the active one. It does not read the entries of a scheme.
func ParseDocument(text string) (Document, error) {
	document, err := parseEnvelope(text)
	if err != nil {
		return Document{}, err
	}
	byID, err := document.indexSchemes()
	if err != nil {
		return Document{}, err
	}
	for _, scheme := range document.Schemes {
		if _, err = document.chain(scheme.ID); err != nil {
			return Document{}, err
		}
	}
	if !IsBuiltin(document.Active) {
		if _, ok := byID[document.Active]; !ok {
			return Document{}, fmt.Errorf("the active scheme %s does not exist", document.Active)
		}
	}
	return document, nil
}

// parseEnvelope reads the version, the revision, the active id and the list of schemes.
func parseEnvelope(text string) (Document, error) {
	var document Document
	var envelope map[string]json.RawMessage
	if json.Unmarshal([]byte(text), &envelope) != nil {
		return Document{}, errors.New("not a document")
	}
	if json.Unmarshal(envelope["version"], &document.Version) != nil || document.Version != DocumentVersion {
		return Document{}, errors.New("not a version this build reads")
	}
	if json.Unmarshal(envelope["revision"], &document.Revision) != nil || document.Revision < 0 || document.Revision > 1<<53-1 {
		return Document{}, errors.New("no revision")
	}
	if json.Unmarshal(envelope["active"], &document.Active) != nil || document.Active == "" {
		return Document{}, errors.New("no active scheme")
	}
	if json.Unmarshal(envelope["schemes"], &document.Schemes) != nil || document.Schemes == nil {
		return Document{}, errors.New("no list of schemes")
	}
	return document, nil
}

// indexSchemes checks each scheme on its own and returns them by id.
func (d Document) indexSchemes() (map[string]UserScheme, error) {
	byID := make(map[string]UserScheme, len(d.Schemes))
	for _, scheme := range d.Schemes {
		switch {
		case scheme.ID == "" || len(scheme.ID) > maxSchemeID:
			return nil, errors.New("a scheme has no id or one that is too long")
		case IsBuiltin(scheme.ID):
			return nil, fmt.Errorf("scheme %s is the id of a built-in scheme", scheme.ID)
		case strings.TrimSpace(scheme.Title) == "":
			return nil, fmt.Errorf("scheme %s has no title", scheme.ID)
		case scheme.Bindings == nil:
			return nil, fmt.Errorf("scheme %s has no list of bindings", scheme.ID)
		}
		if _, dup := byID[scheme.ID]; dup {
			return nil, fmt.Errorf("scheme %s is held twice", scheme.ID)
		}
		byID[scheme.ID] = scheme
	}
	return byID, nil
}

// chain is the user schemes from id upward, nearest first, and the built-in scheme that the last of them derives from (the last element is "" for id being built in).
func (d Document) chain(id string) ([]UserScheme, error) {
	var chain []UserScheme
	for !IsBuiltin(id) {
		i := slices.IndexFunc(d.Schemes, func(s UserScheme) bool { return s.ID == id })
		if i < 0 {
			return nil, fmt.Errorf("scheme %s does not exist", id)
		}
		if slices.ContainsFunc(chain, func(s UserScheme) bool { return s.ID == id }) {
			return nil, fmt.Errorf("scheme %s derives from itself", id)
		}
		chain = append(chain, d.Schemes[i])
		id = d.Schemes[i].Parent
	}
	return chain, nil
}

// Selection is what the keymap needs of a document: the built-in scheme the person's scheme derives from, and what the person's schemes chose for host commands over it.
type Selection struct {
	Scheme string
	Bound  Bound
	// Contexts says where a choice of Bound applies, by command: the contexts its entry named. A command that is absent applies everywhere.
	Contexts map[string][]string
}

// newSelection sets every field of a Selection.
func newSelection(scheme string, bound Bound, contexts map[string][]string) Selection {
	return Selection{Scheme: scheme, Bound: bound, Contexts: contexts}
}

// rootSelection is the root scheme with no choices.
func rootSelection() Selection { return newSelection(RootScheme, nil, nil) }

type commandEntry struct {
	Kind    string  `json:"kind"`
	Command string  `json:"command"`
	Chord   *string `json:"chord"`
}

type userEntry struct {
	Command  string   `json:"command"`
	Chords   []string `json:"chords"`
	Contexts []string `json:"contexts"`
}

// ParseSelection reads the host commands out of the value of the keymap.bindings setting. A document it cannot read is the root scheme with no choices. Entries it cannot read,
// and the ones that bind actions, are not its to use. A command that the active scheme leaves without chords is nil in Bound; one with chords is the first of them, which is
// the one a native menu can show.
func ParseSelection(text string) Selection {
	var head struct {
		Version int `json:"version"`
	}
	if json.Unmarshal([]byte(text), &head) != nil {
		return rootSelection()
	}
	switch head.Version {
	case LegacyDocumentVersion:
		return parseLegacy(text)
	case DocumentVersion:
		document, err := ParseDocument(text)
		if err != nil {
			return rootSelection()
		}
		return document.selection()
	}
	return rootSelection()
}

func parseLegacy(text string) Selection {
	var parsed struct {
		Bindings []json.RawMessage `json:"bindings"`
	}
	selection := rootSelection()
	if json.Unmarshal([]byte(text), &parsed) != nil {
		return selection
	}
	selection.Bound = make(Bound)
	for _, raw := range parsed.Bindings {
		var one commandEntry
		if json.Unmarshal(raw, &one) != nil || one.Kind != "command" || one.Command == "" {
			continue
		}
		selection.Bound[one.Command] = one.Chord
	}
	return selection
}

func (d Document) selection() Selection {
	chain, err := d.chain(d.Active)
	if err != nil {
		return rootSelection()
	}
	base := d.Active
	if len(chain) > 0 {
		base = chain[len(chain)-1].Parent
	}
	selection := newSelection(base, make(Bound), make(map[string][]string))
	// The root of the chain first, so that the scheme nearest the active one has the last word.
	for i := len(chain) - 1; i >= 0; i-- {
		for _, raw := range chain[i].Bindings {
			var one userEntry
			if json.Unmarshal(raw, &one) != nil || one.Command == "" {
				continue
			}
			delete(selection.Contexts, one.Command)
			if len(one.Contexts) > 0 {
				selection.Contexts[one.Command] = one.Contexts
			}
			if len(one.Chords) == 0 {
				selection.Bound[one.Command] = nil
				continue
			}
			chord := one.Chords[0]
			selection.Bound[one.Command] = &chord
		}
	}
	return selection
}

// ChordParses reports whether a chord is written in the SDK's canonical notation. Whether the host keeps it is not asked: a person may have chosen one the host reserves.
func ChordParses(chord string) bool {
	if chord == "" {
		return false
	}
	err := action.Validate(action.Descriptor{ID: "chord", Label: "Chord", Scope: action.ScopeInstance, Effect: action.EffectWrite, Streaming: true, Keybinding: chord})
	return err == nil || strings.Contains(err.Error(), "reserved by the host")
}
