//go:build darwin && !ios && cgo && !server

package keycustody

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestApplyPolicyItemsPersistInDisposableKeychain(t *testing.T) {
	requireKeychainTest(t)
	ctx, cancel := context.WithTimeout(t.Context(), keychainDialogPatience)
	defer cancel()
	path := newPrivateKeychain(t)
	p := newApplyPolicyItems(systemKeychain{path: path}, processGate)
	var body, head [sha256.Size]byte
	_, _ = rand.Read(body[:])
	_, _ = rand.Read(head[:])
	rules := bytes.Repeat([]byte("a"), MaxApplyPolicyItemBytes)
	digest := sha256.Sum256(rules)

	_, err := p.Read(ctx, body, MaxApplyPolicyItemBytes)
	require.ErrorIs(t, err, ErrNoKey)
	require.NoError(t, p.Add(ctx, body, rules))
	require.NoError(t, p.Add(ctx, head, digest[:]))
	listing := securityTool(t, "find-generic-password", "-s", "dev.omniview.apply-policy.v1", "-a", hex.EncodeToString(body[:]), path)
	require.Contains(t, listing, `"svce"<blob>="dev.omniview.apply-policy.v1"`)

	reopened := newApplyPolicyItems(systemKeychain{path: path}, processGate)
	got, err := reopened.Read(ctx, body, MaxApplyPolicyItemBytes)
	require.NoError(t, err)
	require.Equal(t, digest, sha256.Sum256(got))
	_, err = reopened.Read(ctx, body, sha256.Size)
	require.ErrorIs(t, err, ErrDamaged)
	require.ErrorIs(t, reopened.Add(ctx, head, rules), ErrKeyExists)

	securityTool(t, "lock-keychain", path)
	_, err = reopened.Read(ctx, body, MaxApplyPolicyItemBytes)
	require.ErrorIs(t, err, ErrLocked)
	require.ErrorIs(t, reopened.Remove(ctx, head), ErrLocked)
	securityTool(t, "unlock-keychain", "-p", "test", path)

	got, err = reopened.Read(ctx, head, sha256.Size)
	require.NoError(t, err)
	require.Equal(t, digest[:], got)
	require.NoError(t, reopened.Remove(ctx, head))
	_, err = p.Read(ctx, head, sha256.Size)
	require.ErrorIs(t, err, ErrNoKey)
	got, err = p.Read(ctx, body, MaxApplyPolicyItemBytes)
	require.NoError(t, err)
	require.Equal(t, digest, sha256.Sum256(got))
}
