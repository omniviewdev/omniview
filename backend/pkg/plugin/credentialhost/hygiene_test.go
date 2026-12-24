package credentialhost

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/credential"
)

// renderings is every way a print or an encoder may show the bytes of a secret.
func renderings(secret []byte) []string {
	listed := fmt.Sprintf("%v", secret)
	return []string{
		string(secret),
		hex.EncodeToString(secret),
		base64.StdEncoding.EncodeToString(secret),
		base64.URLEncoding.EncodeToString(secret),
		base64.RawStdEncoding.EncodeToString(secret),
		base64.RawURLEncoding.EncodeToString(secret),
		listed,
		strings.Trim(strings.ReplaceAll(listed, " ", ","), "[]"),
	}
}

// secretsOf is what no rendering of a host type may show: the material, the handle and the text of a source's error that a
// test put in, and the references that were minted.
func secretsOf(sets ...*Attachment) [][]byte {
	secrets := [][]byte{[]byte(canaryMaterial), []byte(canaryHandle), []byte(canarySource)}
	for _, set := range sets {
		secrets = append(secrets, refsOf(set)...)
	}
	return secrets
}

func requireNoSecret(t *testing.T, secrets [][]byte, text, what string) {
	t.Helper()
	for _, secret := range secrets {
		for _, shape := range renderings(secret) {
			require.NotContains(t, text, shape, what)
		}
	}
}

func TestNothingTheHostHoldsRendersAReferenceAHandleOrMaterial(t *testing.T) {
	b := bindOne(t)
	pending := prepare(t, b.gen, "pending", map[string]CredentialID{"api": "cred"})
	_, stream, err := b.gen.Watch(t.Context(), b.ref, nil)
	require.NoError(t, err)
	defer func() { require.NoError(t, stream.Close()) }()
	require.NoError(t, b.gen.Invalidate(t.Context(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected))
	lease, err := b.gen.Get(t.Context(), b.ref, nil)
	require.NoError(t, err)
	defer lease.Wipe()
	secrets := secretsOf(b.set, pending)

	b.gen.mu.Lock()
	hosted := []any{
		b.gen, b.set, pending, stream,
		b.set.bindings[0], b.gen.connections["conn"], b.set.bindings[0].rejected,
		b.set.Sources(), b.set.Sources()[0],
		LeaseIdentity{Revision: 1, HandleDigest: [32]byte{1}}, protected{}, CredentialID("cred"),
		lease,
	}
	b.gen.mu.Unlock()

	for _, v := range hosted {
		name := fmt.Sprintf("%T", v)
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%q", "%x", "%d"} {
			requireNoSecret(t, secrets, fmt.Sprintf(verb, v), name+" "+verb)
		}
		if encoded, marshalErr := json.Marshal(v); marshalErr == nil {
			requireNoSecret(t, secrets, string(encoded), name+" JSON")
		}
		for _, handler := range []func(*bytes.Buffer) slog.Handler{
			func(out *bytes.Buffer) slog.Handler { return slog.NewTextHandler(out, nil) },
			func(out *bytes.Buffer) slog.Handler { return slog.NewJSONHandler(out, nil) },
		} {
			var out bytes.Buffer
			slog.New(handler(&out)).Info("a host type", "value", v)
			requireNoSecret(t, secrets, out.String(), name+" log")
		}
	}
	// The types that hold references say a fixed word, whatever the verb.
	for _, v := range []any{b.gen, b.set, pending, stream} {
		require.Equal(t, redacted, fmt.Sprintf("%v", v))
		require.Equal(t, redacted, fmt.Sprintf("%#v", v))
		encoded, marshalErr := json.Marshal(v)
		require.NoError(t, marshalErr)
		require.JSONEq(t, `"`+redacted+`"`, string(encoded))
	}
}

func TestNothingAHostErrorSaysCarriesWhatAPluginOrASourceSaid(t *testing.T) {
	b := bindOne(t)
	faults := []error{
		fmt.Errorf("%w: %s %s %s", ErrNotConfigured, canarySource, canaryHandle, canaryMaterial),
		fmt.Errorf("%w: %s", ErrSignInRequired, canarySource),
		errors.New(canarySource + canaryMaterial),
		fmt.Errorf("%w: %s", context.Canceled, canarySource),
	}
	secrets := secretsOf(b.set)
	var returned []error
	for _, fault := range faults {
		b.source.leaseErr, b.source.rejectErr, b.source.subscribeErr = fault, fault, fault
		_, err := b.gen.Get(t.Context(), b.ref, nil)
		returned = append(returned, err)
		returned = append(returned, b.gen.Invalidate(t.Context(), b.ref, []byte(canaryHandle), 1, credential.TargetRejected))
		_, _, err = b.gen.Watch(t.Context(), b.ref, nil)
		returned = append(returned, err)
		b.gen.mu.Lock()
		b.set.bindings[0].rejected = nil
		b.gen.mu.Unlock()
	}
	_, err := b.gen.Prompt(t.Context(), "operation", credential.DeviceCodePrompt{VerificationURI: canarySource, UserCode: canaryHandle})
	returned = append(returned, err)
	set := prepare(t, b.gen, "conn", map[string]CredentialID{"api": "cred"})
	secrets = append(secrets, secretsOf(set)...)
	_, err = b.gen.Prepare("conn", map[string]CredentialID{"api": "cred"})
	returned = append(returned, err)
	b.gen.Close()
	_, err = b.gen.Prepare(canarySource, nil)
	returned = append(returned, err)
	returned = append(returned, b.gen.Commit(b.set))

	for i, err := range returned {
		require.Error(t, err, "call %d", i)
		for _, verb := range []string{"%v", "%+v", "%#v"} {
			requireNoSecret(t, secrets, fmt.Sprintf(verb, err), "an error")
		}
		requireNoSecret(t, secrets, err.Error(), "an error")
	}
}
