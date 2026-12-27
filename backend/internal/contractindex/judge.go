package contractindex

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"sync"

	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

// maxRemembered bounds the answers that Judge keeps: one package is judged when it is inspected, after it is unpacked
// and at each start.
const maxRemembered = 64

type answers struct {
	mu    sync.Mutex
	byKey map[[sha256.Size]byte]contract.VerifyReport
	order [][sha256.Size]byte // oldest first
}

var remembered = answers{ //nolint:gochecknoglobals // The memory of Judge.
	mu: sync.Mutex{}, byKey: map[[sha256.Size]byte]contract.VerifyReport{}, order: nil,
}

// Judge says whether this build offers what a plugin uses. facts is the contract.json of its package, nil where it has
// none, and manifest the plugin.yaml beside it. A host refuses on the report's Fit (contract.Fit.Refuses) and never on
// its verdict: the fit is unknown for facts that cannot be used, that are of another plugin, version or manifest, and
// for an index that cannot be read. The caller does not change the report.
func Judge(plugin contract.Plugin, facts, manifest []byte) contract.VerifyReport {
	key := answerKey(plugin, facts, manifest)
	if report, found := remembered.get(key); found {
		return report
	}
	// Outside the lock: plugins start beside each other, and judging one twice does no harm.
	report := judge(plugin, facts, manifest)
	remembered.put(key, report)
	return report
}

func (a *answers) get(key [sha256.Size]byte) (contract.VerifyReport, bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	report, found := a.byKey[key]
	return report, found
}

func (a *answers) put(key [sha256.Size]byte, report contract.VerifyReport) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if _, found := a.byKey[key]; found {
		return
	}
	if len(a.order) == maxRemembered {
		delete(a.byKey, a.order[0])
		a.order = append(a.order[:0], a.order[1:]...)
	}
	a.byKey[key] = report
	a.order = append(a.order, key)
}

// answerKey is the hash of what Judge is given. Each part is behind its length, and no facts is not empty facts.
func answerKey(plugin contract.Plugin, facts, manifest []byte) [sha256.Size]byte {
	hash := sha256.New()
	var length [8]byte
	for _, part := range [][]byte{[]byte(plugin.ID), []byte(plugin.Version), facts, manifest} {
		size := uint64(len(part)) + 1
		if part == nil {
			size = 0
		}
		binary.BigEndian.PutUint64(length[:], size)
		hash.Write(length[:])
		hash.Write(part)
	}
	var key [sha256.Size]byte
	hash.Sum(key[:0])
	return key
}

func judge(plugin contract.Plugin, facts, manifest []byte) contract.VerifyReport {
	index, err := Index()
	if err != nil {
		// Nothing is judged against an index that cannot be read.
		index = contract.Index{Format: "", Build: contract.Build{Owner: "", Version: "", Commit: ""}, Surfaces: nil}
	}
	report := contract.CheckDocumentWithFolder(plugin, facts, index, Snapshots())
	said, err := contract.ParseFacts(facts)
	if err != nil {
		return report
	}
	sum := sha256.Sum256(manifest)
	var other string
	switch {
	case said.Plugin.ID != plugin.ID:
		other = "plugin.id"
	case said.Plugin.Version != plugin.Version:
		other = "plugin.version"
	case said.ManifestDigest != "sha256:"+hex.EncodeToString(sum[:]):
		other = "manifestDigest"
	default:
		return report
	}
	report = report.Add(contract.FactsMismatch(other))
	report.Fit, report.Reason = contract.FitUnknown, ""
	return report
}
