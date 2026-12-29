package systemdigest_test

import (
	"encoding/json"
	jsonv2 "encoding/json/v2"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/omniview/internal/systemdigest"
	"github.com/omniviewdev/plugin-sdk/pkg/link"
)

// authority is a self-signed certificate of this test. Its key is nobody's.
const authority = `-----BEGIN CERTIFICATE-----
MIIBbjCCARSgAwIBAgIUJnb7MXym3Ck4s/EvMyo+vmSoQN0wCgYIKoZIzj0EAwIw
HDEaMBgGA1UEAwwRc3lzdGVtZGlnZXN0IHRlc3QwIBcNMjYxMjI3MjIzNjA3WhgP
MjEyNjEyMDMyMjM2MDdaMBwxGjAYBgNVBAMMEXN5c3RlbWRpZ2VzdCB0ZXN0MFkw
EwYHKoZIzj0CAQYIKoZIzj0DAQcDQgAEx9BTYWqJsY2HzAv84tRmpaLJekMbufiR
in24iU3RFMpPjXLyBBNIEgSD7hVsXTGu9xK8vgjGp/HSOaVILlEV/aMyMDAwHQYD
VR0OBBYEFEYwbCCEXGhosH8Kuri8wI8GbHz7MA8GA1UdEwEB/wQFMAMBAf8wCgYI
KoZIzj0EAwIDSAAwRQIhAMisSEGKT1GM3g6yDVIwTsjXVLBNHBBRPXorAH4MeSUp
AiBBwDZgPBawmVC/YXyYQeS6hCzS1O0gXfJnvmmF/HKfmw==
-----END CERTIFICATE-----
`

// What is stored is compared with what is computed years later. When an update of the SDK, or a change here, changes one of these values, stored digests no
// longer say anything of new ones: do not change the value here alone. Form goes up with it, so that the two are not compared.
func TestTheValuesOfAFormNeverChange(t *testing.T) {
	require.Equal(t, uint16(1), systemdigest.Form, "a new form has values of its own: write them here")

	assert.Equal(t, "7f0e0a119e7339e8714c9d09c863de17", systemdigest.Of("sha256:0a1b2c").Hex())
	for _, key := range []struct{ kind, value, digest string }{
		{link.KindK8sCluster, "6F9619FF-8B86-D011-B42D-00CF4FC964FF", "6eb625cafaafbbd18aeaf47b4bc6325a"},
		{link.KindAWSAccount, "012345678901", "5ce9ab10ea74270d12620dfacd74d262"},
		{link.KindHTTPOrigin, "HTTPS://Prod.Example.com:443/k8s/clusters/c-1", "92532ba80db15355c0c39c5a48944ad0"},
		{link.KindHTTPOrigin, "https://[2001:DB8::1]:6443", "d2aa60e4d65ea4c4977838b2ab331b1a"},
		{link.KindX509SPKI, "f5ce3d5dca45b3af0c47bcd90c272fc6b1c0cdaa3e2f196a7bcb6a40c6d4bb18", "e232ed5c657775088f4ca8de56d04b1c"},
	} {
		kind, known := link.Core().Lookup(key.kind)
		require.True(t, known, key.kind)
		value, accepted := kind.Normalize(key.value)
		require.True(t, accepted, key.kind)
		assert.Equal(t, key.digest, systemdigest.Of(value).Hex(), "%s, written %q", key.kind, value)
	}
	assert.Equal(t, []string{"f5ce3d5dca45b3af0c47bcd90c272fc6b1c0cdaa3e2f196a7bcb6a40c6d4bb18"}, link.SPKIDigests([]byte(authority)))
}

func TestADigestIsReadBackFromItsOwnFormOnly(t *testing.T) {
	d := systemdigest.Of("a")
	back, err := systemdigest.Parse(d.Hex())
	require.NoError(t, err)
	assert.Equal(t, d, back)
	for _, text := range []string{"", "ab", d.Hex() + "0", "zz" + d.Hex()[2:]} {
		_, err = systemdigest.Parse(text)
		require.Error(t, err, "%q", text)
	}
	assert.True(t, systemdigest.Digest{}.IsZero())
	assert.False(t, d.IsZero())
}

func TestADigestLeavesTheHostInNoForm(t *testing.T) {
	d := systemdigest.Of("arn")
	held := struct {
		System systemdigest.Digest `json:"system"`
	}{d}
	_, err := json.Marshal(held)
	require.Error(t, err)
	_, err = jsonv2.Marshal(held)
	require.Error(t, err)
	_, err = json.Marshal(map[systemdigest.Digest]int{d: 1})
	require.Error(t, err)
	for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%x", "%d", "%q"} {
		assert.NotContains(t, fmt.Sprintf(verb, held), d.Hex()[:4], verb)
		assert.Contains(t, fmt.Sprintf(verb, held), "[private]", verb)
	}
}
