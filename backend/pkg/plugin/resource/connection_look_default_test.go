package resource

import (
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/rivo/uniseg"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/visuals"
)

// The faces that the design was approved with, for one list of real names.
func TestTheDefaultFacesAreTheOnesOfTheDesign(t *testing.T) {
	want := []struct {
		name, letters string
		hue           visuals.Tone
	}{
		{"home", "HO", "teal"},
		{"joshuabpare-dev/api-sandbox-m2-ll9k-p1-openshiftapps-com:6443/joshuabpare", "JD", "neutral"},
		{"jpare-dev", "JD", "blue"},
		{"kind-bench", "KB", "pink"},
		{"kind-ia-dev", "ID", "neutral"},
		{"kind-ia-dev-primary", "DP", "teal"},
		{"kind-kind", "KK", "purple"},
		{"kind-omniview-load-lab", "LL", "teal"},
		{"kind-omniview-test", "OT", "pink"},
		{"kind-test-run", "TR", "teal"},
		{"kubernetes-admin@kubernetes", "KU", "pink"},
		{"minikube", "MI", "blue"},
		{"ml-cmb-dev", "CD", "purple"},
		{"ml-cmb-prd", "CP", "pink"},
		{"ml-cmb-stg", "CS", "teal"},
		{"ml-govcloud-int", "GI", "blue"},
		{"ml-govcloud-prd", "GP", "purple"},
		{"ml-govcloud-sbx", "GS", "teal"},
		{"ml-govcloud-stg", "GS", "pink"},
		{"ml-int", "MI", "purple"},
		{"ml-ops", "MO", "blue"},
		{"ml-prd", "MP", "teal"},
		{"ml-sbx", "MS", "pink"},
		{"ml-stg", "MS", "neutral"},
		{"ops-dev", "OD", "pink"},
		{"prod-use2", "P2", "pink"},
		{"sbx-crt", "SC", "blue"},
	}
	listed := make([]facedConnection, len(want))
	for i, one := range want {
		listed[i] = facedConnection{id: one.name, name: one.name, hue: ""}
	}
	giveConnectionHues(listed)
	seen := map[string]bool{}
	for i, one := range want {
		letters := connectionLetters(connectionWords(one.name))
		require.Equal(t, one.letters, letters, one.name)
		require.Equal(t, one.hue, listed[i].hue, one.name)
		require.False(t, seen[letters+string(one.hue)], "%s looks like another", one.name)
		seen[letters+string(one.hue)] = true
	}
}

func TestLettersOfUnusualNames(t *testing.T) {
	for name, want := range map[string]string{
		"": "?", "  /  ": "?", "---": "?", "a": "A", "m2": "M2", "prod7": "P7", "prod-use2": "P2",
		"arn:aws:eks:us-east-1:123456789012:cluster/payments-prod": "PP", "user@big.cluster": "BC", "日本": "日本", "élan vital": "ÉV",
		"\u202e prod": "PR", "🇩🇪 prod": "🇩🇪P", "(prod)": "PR", "👩‍💻 dev": "👩‍💻D", "[eu] prod": "EP", "e\u0301a": "ÉA", "\u200b": "?",
	} {
		require.Equal(t, want, connectionLetters(connectionWords(name)), name)
	}
}

func TestAHueThatIsKeptIsNeverChangedAndSiblingsBeyondTheHuesRepeatOne(t *testing.T) {
	listed := []facedConnection{{id: "1", name: "a-dev", hue: visuals.TonePink}, {id: "2", name: "a-dev", hue: visuals.TonePink}}
	for _, member := range []string{"b", "c", "d", "e", "f", "g"} {
		listed = append(listed, facedConnection{id: member, name: "a-" + member, hue: ""})
	}
	giveConnectionHues(listed)
	require.Equal(t, visuals.TonePink, listed[0].hue)
	require.Equal(t, visuals.TonePink, listed[1].hue)
	for _, one := range listed {
		require.Contains(t, connectionHues, one.hue)
	}
}

func TestDefaultLettersAreNoLongerThanChosenOnes(t *testing.T) {
	marks := strings.Repeat("\u0301", 5000)
	for _, name := range []string{"a" + marks, "a" + marks + " b" + marks, "\u0958" + marks + "\u0958" + marks} {
		letters := connectionLetters(connectionWords(name))
		require.LessOrEqual(t, utf8.RuneCountInString(letters), maxConnectionLetterRunes)
		require.LessOrEqual(t, uniseg.GraphemeClusterCount(letters), maxConnectionLetters)
	}
}
