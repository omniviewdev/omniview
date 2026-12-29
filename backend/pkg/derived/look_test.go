package derived

import (
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/backend/pkg/visualassets"
	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

const lookRule = `{"id":"user/prod","target":{"connection":{"plugin":"p"}},"when":[{"field":"name","op":"eq","value":"prod"}],"style":{"icon":"globe","tone":"red"}}`

func lookOf(chosen ConnectionLook) NamedLook {
	return NamedLook{Chosen: chosen, Letters: "PR", Hue: visuals.ToneTeal}
}

func TestWhatAPersonChoseForAConnectionStandsOverTheRulesAndTheDefaultUnderThem(t *testing.T) {
	h := newHarness(t)
	asset := strings.Repeat("b", 64)
	h.assets.add(asset)
	src := visualassets.URLPrefix + asset + ".png"
	h.engine.ApplySettings(userDocument(lookRule), "", false)
	key := ConnectionKeyPrefix + "p/a"
	for name, tc := range map[string]struct {
		called string
		chosen ConnectionLook
		want   VisualStyle
	}{
		"the default":                  {"dev", ConnectionLook{}, VisualStyle{Letters: "PR", Tone: visuals.ToneTeal, Auto: true}},
		"a rule over the default":      {"prod", ConnectionLook{}, VisualStyle{Letters: "PR", Icon: "globe", Tone: visuals.ToneRed}},
		"letters over the rule's icon": {"prod", ConnectionLook{Letters: "X"}, VisualStyle{Letters: "X", Tone: visuals.ToneRed}},
		"a color over the rule's":      {"prod", ConnectionLook{Tone: visuals.TonePink}, VisualStyle{Letters: "PR", Icon: "globe", Tone: visuals.TonePink}},
		"a glyph":                      {"dev", ConnectionLook{Icon: "star"}, VisualStyle{Letters: "PR", Icon: "star", Tone: visuals.ToneTeal}},
		"a picture":                    {"prod", ConnectionLook{Asset: asset}, VisualStyle{Letters: "PR", Src: src, Mode: visuals.ModeImage, Tone: visuals.ToneRed}},
		"an own glyph":                 {"dev", ConnectionLook{Asset: asset, Mask: true}, VisualStyle{Letters: "PR", Src: src, Mode: visuals.ModeMask, Tone: visuals.ToneTeal}},
		"a picture that is gone":       {"dev", ConnectionLook{Asset: strings.Repeat("c", 64)}, VisualStyle{Letters: "PR", Tone: visuals.ToneTeal}},
	} {
		t.Run(name, func(t *testing.T) {
			h.engine.SetConnections("p", []NamedInput{{ID: "a", Name: tc.called, Look: lookOf(tc.chosen)}})
			expectStyle(t, h.engine.Visual(key), tc.want)
			look, _, style, found := h.engine.ConnectionDefault("p", "a", "prod", "QQ")
			if !found || look != tc.chosen {
				t.Fatalf("the chosen look is %+v", look)
			}
			expectStyle(t, style, VisualStyle{Letters: "QQ", Icon: "globe", Tone: visuals.ToneRed})
		})
	}
}

func TestConnectionsThatLookTheSameShareOneStyleAndAnUnchangedLookTellsNobody(t *testing.T) {
	h := newHarness(t)
	listed := []NamedInput{{ID: "a", Name: "a", Look: lookOf(ConnectionLook{})}, {ID: "b", Name: "b", Look: lookOf(ConnectionLook{})}}
	h.engine.SetConnections("p", listed)
	a, b := ConnectionKeyPrefix+"p/a", ConnectionKeyPrefix+"p/b"
	if h.engine.Visual(a) != h.engine.Visual(b) {
		t.Fatal("two equal looks are two styles")
	}
	h.sink.reset()
	h.engine.SetConnections("p", listed)
	listed[1].Look.Chosen.Tone = visuals.ToneRed
	h.engine.SetConnections("p", listed)
	if h.sink.keyed(a) != 0 || h.sink.keyed(b) != 1 {
		t.Fatal("a window was told of a look that did not change")
	}
}
