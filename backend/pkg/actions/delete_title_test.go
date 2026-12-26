package actions

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
	"github.com/omniviewdev/omniview/backend/pkg/invocation"
)

// The question of many says what they are.
func TestADeleteOfManyIsCountedByItsKind(t *testing.T) {
	target := invocation.Target{ResourceType: "core::v1::Pod", Connection: "c"}
	for kind, want := range map[string]string{"Pod": "Delete 9 Pods?", "": "Delete 9 resources?"} {
		confirmation := access.Confirmation{Subject: resourceSubject(target, kind, 9)}
		titleDelete(&confirmation, 9)
		require.Equal(t, want, confirmation.Title)
	}
}
