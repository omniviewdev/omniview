package actions

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/access"
)

// A name is redacted as it was given: cleaned first, a control in the place of the space would leave "BearerTOKEN", which no
// pattern finds.
func TestASubjectIsRedactedBeforeItIsCleaned(t *testing.T) {
	const token = "s3cr3tvalue0123"
	confirmation := &access.Confirmation{Subject: &access.Subject{Kind: "Item", Name: "Bearer\x01" + token, Meta: "Bearer\x00" + token}}
	require.NoError(t, new(Hub).cleanSubject(confirmation))
	require.NotContains(t, confirmation.Subject.Name, token)
	require.NotContains(t, confirmation.Subject.Meta, token)
}

// A value on the line under its name is one line with it once cleaned, and is redacted then.
func TestAValueOnTheNextLineIsRedactedOnceTheLinesAreOne(t *testing.T) {
	const secret = "s3cr3tvalue0123"
	confirmation := &access.Confirmation{Subject: &access.Subject{Kind: "Item", Name: "password:\n" + secret, Meta: "password:\n" + secret}}
	require.NoError(t, new(Hub).cleanSubject(confirmation))
	require.NotContains(t, confirmation.Subject.Name, secret)
	require.NotContains(t, confirmation.Subject.Meta, secret)

	var reasons batchReasons
	reasons.total = 2
	reasons.add("password:\n"+secret, "refused")
	require.NotContains(t, reasons.String(), secret)
}
