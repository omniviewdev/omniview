package resource

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/backend/pkg/apperror"
)

// The start of a connection that the credential hook refuses says why in one of four classes, and only the refusal of a store that
// cannot be read and the refusal of a damaged record have a class of their own: every other failure of the hook that a start meets
// keeps the class that it always had.
func TestARefusedStartKeepsItsClassExceptWhereTheStoreCannotBeRead(t *testing.T) {
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, row := range []struct {
		name    string
		ctx     context.Context
		err     error
		code    string
		status  int
		gotType string
	}{
		{"a credential that is required", t.Context(), ErrCredentialRequired, "UNAUTHORIZED", 401, ""},
		{"a credential that is required, wrapped", t.Context(), fmt.Errorf("attach: %w", ErrCredentialRequired), "UNAUTHORIZED", 401, ""},
		{"a connection over its limit", t.Context(), ErrCredentialDenied, "FORBIDDEN", 403, ""},
		{"a failure that is none of them", t.Context(), errors.New("anything else"), "UNAUTHORIZED", 401, ""},
		{
			"a store that cannot be read", t.Context(), ErrCredentialStoreUnreadable, apperror.CodeCredentialStoreUnreadable, 424,
			apperror.TypeCredentialStoreUnavailable,
		},
		{
			"a store that cannot be read, wrapped", t.Context(), fmt.Errorf("load: %w", ErrCredentialStoreUnreadable),
			apperror.CodeCredentialStoreUnreadable, 424, apperror.TypeCredentialStoreUnavailable,
		},
		{
			"a damaged record", t.Context(), ErrCredentialRecordDamaged, apperror.CodeCredentialRecordDamaged, 424,
			apperror.TypeCredentialStoreUnavailable,
		},
		{
			"a damaged record, wrapped", t.Context(), fmt.Errorf("load: %w", ErrCredentialRecordDamaged),
			apperror.CodeCredentialRecordDamaged, 424, apperror.TypeCredentialStoreUnavailable,
		},
	} {
		app := apperror.ForResource(credentialRefusal(row.ctx, row.err), "request-1")
		require.Equal(t, row.code, app.Code, row.name)
		require.Equal(t, row.status, app.Status, row.name)
		if row.gotType != "" {
			require.Equal(t, row.gotType, app.Type, row.name)
		}
	}
	require.ErrorIs(t, credentialRefusal(cancelled, ErrCredentialStoreUnreadable), context.Canceled,
		"a caller that gave up is told so, whatever the refusal was")

	unreadable := apperror.ForResource(credentialRefusal(t.Context(), ErrCredentialStoreUnreadable), "request-1")
	required := apperror.ForResource(credentialRefusal(t.Context(), ErrCredentialRequired), "request-1")
	require.NotEqual(t, required.Detail, unreadable.Detail, "the user is told what is wrong, not that the plugin needs a sign-in")
	require.Contains(t, unreadable.Detail, "credential store")
	require.Contains(t, unreadable.Detail, "cannot be read")

	damaged := apperror.ForResource(credentialRefusal(t.Context(), ErrCredentialRecordDamaged), "request-1")
	require.NotEqual(t, required.Detail, damaged.Detail, "a damaged record is not a credential that is required")
	require.NotEqual(t, unreadable.Detail, damaged.Detail, "and it is not a store that cannot be read")
	require.Contains(t, damaged.Detail, "damaged")
}
