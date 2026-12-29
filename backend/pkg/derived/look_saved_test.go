package derived

import (
	"encoding/json"
	"strconv"
	"testing"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// BenchmarkSavedLooks is what the looks on file cost at a start of the host and of a window, for a file that is as full as it can be.
func BenchmarkSavedLooks(b *testing.B) {
	for _, count := range []int{100, 32768} {
		looks := make([]NamedInput, 0, count)
		tones := []visuals.Tone{visuals.ToneTeal, visuals.TonePink, visuals.TonePurple, visuals.ToneBlue}
		for i := range count {
			id := "arn:aws:eks:eu-central-1:123456789012:cluster/team-" + strconv.Itoa(i)
			looks = append(looks, NamedInput{ID: id, Name: id, Labels: nil, Look: NamedLook{
				Chosen: ConnectionLook{Letters: "", Icon: "", Asset: "", Mask: false, Tone: ""}, Letters: string(rune('A'+i%26)) + string(rune('A'+i/26%26)), Hue: tones[i%len(tones)],
			}})
		}
		b.Run("host/"+strconv.Itoa(count), func(b *testing.B) {
			for b.Loop() {
				engine := NewEngine(Options{})
				engine.ApplySettings(userDocument(lookRule), "", false)
				engine.SetSavedLooks("p", looks)
			}
		})
		b.Run("window/"+strconv.Itoa(count), func(b *testing.B) {
			engine := NewEngine(Options{})
			engine.SetSavedLooks("p", looks)
			for b.Loop() {
				told, err := json.Marshal(engine.TypeStyles())
				if err != nil {
					b.Fatal(err)
				}
				b.ReportMetric(float64(len(told)), "bytes")
			}
		})
	}
}

// A connection that its plugin does not list is under the rules as a listed one is, and a changed rule is right at once. Where a rule asks
// for what the file lacks, no color is said: a wrong one would name another connection.
func TestTheRulesStandOverASavedLook(t *testing.T) {
	h := newHarness(t)
	key := ConnectionKeyPrefix + "p/a"
	auto := NamedLook{Letters: "PR", Hue: visuals.ToneTeal}
	target := visuals.Target{Connection: &visuals.PluginTarget{Plugin: "p"}}
	red := visuals.Style{Tone: visuals.ToneRed}
	asks := eq("labels", visuals.StringScalar("prod"))
	asks.Key = "env"
	byName := visuals.Rule{ID: "name", Target: target, When: []visuals.Selector{eq("name", visuals.StringScalar("prod"))}, Style: red}
	byLabel := visuals.Rule{ID: "label", Target: target, When: []visuals.Selector{asks}, Style: red}
	both := visuals.Rule{ID: "both", Target: target, When: []visuals.Selector{byName.When[0], asks}, Style: red}
	saved := func(name string, look NamedLook) {
		h.engine.SetSavedLooks("p", []NamedInput{{ID: "a", Name: name, Look: look}})
	}
	for name, tc := range map[string]struct {
		called string
		look   NamedLook
		rules  []visuals.Rule
		want   VisualStyle
	}{
		"no rule":                          {"prod", auto, nil, VisualStyle{Letters: "PR", Tone: visuals.ToneTeal, Auto: true}},
		"a rule on its name":               {"prod", auto, []visuals.Rule{byName}, VisualStyle{Letters: "PR", Tone: visuals.ToneRed}},
		"a rule on another name":           {"dev", auto, []visuals.Rule{byName}, VisualStyle{Letters: "PR", Tone: visuals.ToneTeal, Auto: true}},
		"a rule on a name it lacks":        {"", auto, []visuals.Rule{byName}, VisualStyle{Letters: "PR", Auto: true}},
		"a rule on labels":                 {"prod", auto, []visuals.Rule{byLabel}, VisualStyle{Letters: "PR", Auto: true}},
		"labels of a rule on another name": {"dev", auto, []visuals.Rule{both}, VisualStyle{Letters: "PR", Tone: visuals.ToneTeal, Auto: true}},
		"a chosen color over all": {
			"prod", NamedLook{Letters: "PR", Hue: visuals.ToneTeal, Chosen: ConnectionLook{Tone: visuals.TonePink}},
			[]visuals.Rule{byName, byLabel}, VisualStyle{Letters: "PR", Tone: visuals.TonePink},
		},
	} {
		t.Run(name, func(t *testing.T) {
			h.userRules()
			saved(tc.called, tc.look)
			h.userRules(tc.rules...)
			expectStyle(t, h.engine.Visual(key), tc.want)
			h.engine.SetSavedLooks("p", nil)
			saved(tc.called, tc.look)
			expectStyle(t, h.engine.Visual(key), tc.want)
		})
	}

	h.userRules(byLabel)
	saved("prod", auto)
	h.engine.SetConnections("p", []NamedInput{{ID: "a", Name: "prod", Labels: map[string]string{"env": "prod"}, Look: auto}})
	expectStyle(t, h.engine.Visual(key), VisualStyle{Letters: "PR", Tone: visuals.ToneRed})
	h.sink.reset()
	saved("other", auto)
	h.userRules(byLabel, byName)
	if told := h.sink.keyed(key); told != 0 {
		t.Fatalf("a window was told %d times of the saved look of a connection that is listed", told)
	}
}
