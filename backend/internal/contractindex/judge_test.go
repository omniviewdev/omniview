package contractindex

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

const judged = "id: acme\nname: Acme\nversion: 1.0.0\n"

// tooNew is the facts of acme that need the kit one revision above this build's.
func tooNew(t *testing.T, change func(*contract.Facts)) []byte {
	t.Helper()
	index, err := Index()
	require.NoError(t, err)
	var kit contract.Snapshot
	for _, row := range index.Surfaces {
		if row.ID == "host/kit@0" {
			kit = row
		}
	}
	require.NotEmpty(t, kit.ID)
	sum := sha256.Sum256([]byte(judged))
	facts := contract.Facts{
		Format: contract.FactsFormat, Plugin: contract.Plugin{ID: "acme", Version: "1.0.0"},
		ManifestDigest: "sha256:" + hex.EncodeToString(sum[:]),
		Uses:           []contract.Use{{Surface: kit.ID, Required: kit.Revision + 1, Items: []string{}}},
		Offers:         []contract.Offer{}, Binaries: []contract.Binary{},
	}
	if change != nil {
		change(&facts)
	}
	data, err := contract.MarshalFacts(facts)
	require.NoError(t, err)
	return data
}

// Facts that are not of the plugin they lie beside say nothing about it: the fit is unknown, and nothing is refused.
func TestJudge(t *testing.T) {
	acme := contract.Plugin{ID: "acme", Version: "1.0.0"}
	for name, c := range map[string]struct {
		facts []byte
		fit   contract.Fit
	}{
		"one revision too new": {tooNew(t, nil), contract.FitTooNew},
		"no facts":             {nil, contract.FitUnknown},
		"a foreign file":       {[]byte(`{"name":"contract"}`), contract.FitUnknown},
		"another plugin":       {tooNew(t, func(f *contract.Facts) { f.Plugin.ID = "other" }), contract.FitUnknown},
		"another version":      {tooNew(t, func(f *contract.Facts) { f.Plugin.Version = "0.9.0" }), contract.FitUnknown},
		"another manifest": {
			tooNew(t, func(f *contract.Facts) {
				f.ManifestDigest = "sha256:e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
			}),
			contract.FitUnknown,
		},
	} {
		t.Run(name, func(t *testing.T) {
			// Twice: an answer that is remembered is the same answer.
			for range 2 {
				report := Judge(acme, c.facts, []byte(judged))
				require.Equal(t, c.fit, report.Fit, report.Findings)
			}
		})
	}
}
