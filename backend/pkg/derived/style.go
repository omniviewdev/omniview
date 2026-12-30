package derived

import (
	"bytes"
	"encoding/json"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// VisualStyle is a resolved, interned style. One value exists per distinct
// style; ID is stable for the host process, so the UI interns by it.
type VisualStyle struct {
	ID       uint32       `json:"id"`
	Icon     string       `json:"icon,omitempty"`
	Src      string       `json:"src,omitempty"`
	Mode     visuals.Mode `json:"mode,omitempty"`
	Tone     visuals.Tone `json:"tone,omitempty"`
	Identity string       `json:"identity,omitempty"`
	// Letters are those of a connection, drawn where it has no icon and no image, and where the image does not load.
	Letters string `json:"letters,omitempty"`
	// Auto says that the host made the letters and the color of a connection of which nobody chose anything, and no rule says anything.
	Auto  bool                `json:"auto,omitempty"`
	Graph *visuals.GraphHints `json:"graph,omitempty"`
}

// Visuals are an entity's non-default bindings as a source view record carries
// them: its own style and its parts' (keyed "<category>/<name>").
type Visuals struct {
	Self  *VisualStyle            `json:"self,omitempty"`
	Parts map[string]*VisualStyle `json:"parts,omitempty"`
}

type styleKey struct {
	icon     string
	src      string
	mode     visuals.Mode
	tone     visuals.Tone
	identity string
	letters  string
	auto     bool
	graph    *visuals.GraphHints
}

type internedStyle struct {
	style *VisualStyle
	refs  int
}

// styles interns resolved styles with reference counts. Engine lock held.
type styles struct {
	byKey map[styleKey]*internedStyle
	next  uint32
}

func (s *styles) key(value resolved) styleKey {
	var src string
	var mode visuals.Mode
	if value.asset != nil {
		src, mode = value.asset.url, value.asset.mode
	}
	return styleKey{icon: value.glyph, src: src, mode: mode, tone: value.tone, identity: value.identity, letters: value.letters, auto: value.auto, graph: value.graph}
}

// acquire returns the interned style of value and holds a reference.
func (s *styles) acquire(value resolved) *VisualStyle {
	key := s.key(value)
	if held := s.byKey[key]; held != nil {
		held.refs++
		return held.style
	}
	if s.byKey == nil {
		s.byKey = make(map[styleKey]*internedStyle)
	}
	s.next++
	style := &VisualStyle{ID: s.next, Icon: key.icon, Src: key.src, Mode: key.mode, Tone: key.tone, Identity: key.identity, Letters: key.letters, Auto: key.auto, Graph: key.graph}
	s.byKey[key] = &internedStyle{style: style, refs: 1}
	return style
}

func (style *VisualStyle) key() styleKey {
	return styleKey{icon: style.Icon, src: style.Src, mode: style.Mode, tone: style.Tone, identity: style.Identity, letters: style.Letters, auto: style.Auto, graph: style.Graph}
}

// matches reports whether style is value's interned style.
func (s *styles) matches(style *VisualStyle, value resolved) bool {
	return style != nil && style.key() == s.key(value)
}

// release drops one reference to style.
func (s *styles) release(style *VisualStyle) {
	if style == nil {
		return
	}
	key := style.key()
	held := s.byKey[key]
	if held == nil || held.style != style {
		return
	}
	if held.refs--; held.refs == 0 {
		delete(s.byKey, key)
	}
}

// swap moves a holder from held to value's style, reporting whether it changed.
// A value that sets nothing above its default binds nothing.
func (s *styles) swap(held **VisualStyle, value resolved, bind bool) bool {
	if !bind {
		if *held == nil {
			return false
		}
		s.release(*held)
		*held = nil
		return true
	}
	if s.matches(*held, value) {
		return false
	}
	next := s.acquire(value)
	s.release(*held)
	*held = next
	return true
}

func marshalJSON(value any) ([]byte, error) {
	var buffer bytes.Buffer
	encoder := json.NewEncoder(&buffer)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(buffer.Bytes(), []byte{'\n'}), nil
}

func jsonText(text string) []byte {
	encoded, _ := marshalJSON(text)
	return encoded
}
