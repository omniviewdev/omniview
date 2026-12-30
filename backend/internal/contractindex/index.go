// Package contractindex is the host's contract index: the surfaces this build of Omniview offers to a plugin, and the
// snapshot of each.
//
// index.json and snapshots/ are generated from the committed API reports, the manifest schema and the React modules by
// `pnpm --filter @omniviewdev/runtime run contract:update`; a vitest test fails when a committed file differs from a
// fresh generation. They hold the host's surfaces only. The SDK's rows come from the SDK this host is built with.
package contractindex

import (
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"io/fs"
	"slices"
	"sync"

	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

//go:embed index.json
var indexDocument []byte

//go:embed snapshots/*.json
var snapshotFiles embed.FS

var merged = sync.OnceValues(func() (contract.Index, error) { //nolint:gochecknoglobals // The once of the index.
	index, err := contract.ParseIndex(indexDocument)
	if err != nil {
		return contract.Index{}, err
	}
	sdk, err := contract.SDKIndex()
	if err != nil {
		return contract.Index{}, err
	}
	index.Surfaces = slices.Concat(index.Surfaces, sdk.Surfaces)
	return index, nil
})

// Build names this build's offer, as the hash of its index: two builds that offer the same have one name. It is empty
// where the index cannot be read.
var Build = sync.OnceValue(func() string { //nolint:gochecknoglobals // The once of the hash.
	index, err := Index()
	if err != nil {
		return ""
	}
	document, err := contract.MarshalIndex(index)
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(document)
	return hex.EncodeToString(sum[:])
})

// Index is the host's surfaces and the SDK's. It is built once; a caller does not change it.
func Index() (contract.Index, error) { return merged() }

// sharedModuleKind is the kind of a surface that the host serves to a bundle by name; the SDK exports no constant for it.
const sharedModuleKind = "shared-module"

// SharedSpecifiers is the names the host serves to a new-UI bundle, as the rows of its shared modules name them.
func SharedSpecifiers() ([]string, error) {
	index, err := Index()
	if err != nil {
		return nil, err
	}
	var specifiers []string
	for _, row := range index.Surfaces {
		if slices.Contains(row.Kind, sharedModuleKind) {
			specifiers = append(specifiers, row.Native)
		}
	}
	return specifiers, nil
}

// Snapshots is the folder of the host's snapshot files, as contract.CheckWithFolder reads one.
func Snapshots() fs.FS {
	folder, err := fs.Sub(snapshotFiles, "snapshots")
	if err != nil { // The folder is embedded, so its name is valid.
		panic("contractindex: the embedded snapshots folder is missing")
	}
	return folder
}
