package resource

import (
	"maps"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/graphhistory"
	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

// The value of a label that the history records holds no control character: such a value is not text a person reads in a
// history, and an implementation may reserve such values for itself. The SDK's judgement of a label already withholds them,
// and the projection does not rely on that alone.

// ingestControlValues are values the history never holds as the value of a label: each has a control character.
func ingestControlValues() map[string]string {
	return map[string]string{
		"tabbed": "a\tb", "multiline": "one\ntwo", "returned": "a\rb", "heading": "a\x01b", "escaped": "\x1b[31mred", "separated": "a\x1fb",
		"deleted": "a\x7fb", "nul": "a\x00b", "leading": "\tvalue", "trailing": "value\n", "alone": "\n",
	}
}

// ingestPlainValues are values the history holds: ordinary text, nothing at all, and Unicode beyond ASCII.
func ingestPlainValues() map[string]string {
	return map[string]string{
		"empty": "", "plain": "web front-end", "padded": " padded ", "accented": "café", "cjk": "日本語", "symbols": "✓ → ≠", "emoji": "🚀",
		"tilde": "~", "space": " ",
	}
}

func TestIngestWithholdsTheValueOfALabelThatHoldsAControlCharacterWhateverItsPluginDeclares(t *testing.T) {
	controlKeys := slices.Sorted(maps.Keys(ingestControlValues()))
	for name, policy := range map[string]*resourcev2.HistoryPolicy{
		"a plugin that declares no policy":  nil,
		"a policy that withholds some keys": {Sensitive: false, WithholdLabelValues: []string{"owner", "*-hash"}},
	} {
		t.Run(name, func(t *testing.T) {
			typ := ingestTestType("pods", "namespace")
			typ.History = policy
			planned, state := ingestTypeOf(typ)
			require.Empty(t, state)
			labels := maps.Clone(ingestPlainValues())
			maps.Copy(labels, ingestControlValues())
			labels["owner"] = "alice\tsmith" // a key the policy may withhold, with a control character in its value too

			upsert, _, _, ok := planned.upsertOf(boundsProfile{name: "web-0", namespace: "shop", labels: labels, body: `{}`}.member(t))

			require.True(t, ok)
			assert.Equal(t, slices.Sorted(slices.Values(slices.Concat(controlKeys, []string{"owner"}))), upsert.WithheldLabels,
				"every label whose value has a control character arrives as a withheld key, and is no label with a value")
			assert.Equal(t, ingestPlainValues(), upsert.Labels, "ordinary text, an empty value and Unicode beyond ASCII are recorded as they are")
			for key, value := range upsert.Labels {
				assert.True(t, graphhistory.ValidLabelValue(value), "the value of "+key)
			}
			require.NoError(t, upsert.Validate(), "the frame holds nothing the history refuses")
		})
	}
}

func TestIngestWithholdsAValueWithAControlCharacterEvenWhenTheDispositionRecordsIt(t *testing.T) {
	for name, value := range ingestControlValues() {
		assert.Equal(t, ingestLabelWithheld, ingestLabelOf(resourcev2.LabelRecord, "key", value), name+": the declaration is not the last word")
	}
	for name, value := range ingestPlainValues() {
		assert.Equal(t, ingestLabelRecorded, ingestLabelOf(resourcev2.LabelRecord, "key", value), name)
	}
	assert.Equal(t, ingestLabelWithheld, ingestLabelOf(resourcev2.LabelKeyOnly, "key", "plain"))
	assert.Equal(t, ingestLabelLeftOut, ingestLabelOf(resourcev2.LabelDrop, "key", "plain"))
	assert.Equal(t, ingestLabelLeftOut, ingestLabelOf(resourcev2.LabelRecord, "", "plain"), "a key the history cannot hold is left out")
	assert.Equal(t, ingestLabelLeftOut, ingestLabelOf(resourcev2.LabelRecord, "a\x00b", "plain"))
}

func TestIngestSendsALabelWithAControlCharacterAsAWithheldKeyAndTheFrameIsOneTheHistoryHolds(t *testing.T) {
	for name, policy := range map[string]*resourcev2.HistoryPolicy{
		"a plugin that declares no policy":  nil,
		"a policy that withholds some keys": {Sensitive: false, WithholdLabelValues: []string{"owner"}},
	} {
		t.Run(name, func(t *testing.T) {
			rig := newIngestRig(t, resourcev2.QueryScope{})
			rig.provider.declare("pods", ingestPodFacts(), policy)
			labels := map[string]string{"app": "web", "empty": "", "tabbed": "a\tb", "multiline": "one\ntwo", "deleted": "a\x7fb", "heading": "a\x01b"}

			ingestStartPods(t, rig, func(pods scriptedSourceOpen) []resourcev2.SourceObservation {
				return []resourcev2.SourceObservation{ingestPod(pods, "pod-1", labels, ingestFactsOfAPod("Running", 1, ""))}
			})

			pod := ingestUpsertNamed(t, rig.sink.of("part", "pods")[0].upserts, "pod-1")
			assert.Equal(t, map[string]string{"app": "web", "empty": ""}, pod.Labels)
			assert.Equal(t, []string{"deleted", "heading", "multiline", "tabbed"}, pod.WithheldLabels, "the keys are kept, and the values never leave the host")
			assert.Empty(t, rig.sink.violations(), "every frame the history was sent is within its bounds, which refuse a value with a control character")
		})
	}
}
