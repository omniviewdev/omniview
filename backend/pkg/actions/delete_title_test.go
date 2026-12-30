package actions

import (
	"encoding/json"
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The cases are the window's too (`ui-next/plugins/host/actions/counted.test.ts`): both say a count in the same words.
func TestSeveralOfATypeAreCountedInTheWindowsWords(t *testing.T) {
	data, err := os.ReadFile("testdata/counted.json")
	require.NoError(t, err)
	var cases [][2]string
	require.NoError(t, json.Unmarshal(data, &cases))
	require.NotEmpty(t, cases)
	for _, one := range cases {
		require.Equal(t, one[1], counted("9", one[0]))
	}
}

func TestADeleteOfManyIsCountedByItsKind(t *testing.T) {
	target := invocation.Target{ResourceType: "core::v1::Pod", Connection: "c"}
	for kind, want := range map[string]string{"Pod": "Delete 9 Pods?", "NetworkPolicy": "Delete 9 × NetworkPolicy?", "": "Delete 9 resources?"} {
		confirmation := access.Confirmation{Subject: resourceSubject(target, kind, 9)}
		titleDelete(&confirmation, 9)
		require.Equal(t, want, confirmation.Title)
	}
}
