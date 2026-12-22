// Package contractindex is the host's contract index: the surfaces this build of Omniview offers to a plugin, and the
// snapshot of each.
//
// index.json and snapshots/ are generated from the committed API reports, the manifest schema and the React modules by
// `pnpm --filter @omniviewdev/runtime run contract:update`; a vitest test fails when a committed file differs from a
// fresh generation. They hold the host's surfaces only. The SDK's rows come from the SDK this host is built with.
package contractindex

import (
	"embed"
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

// Index is the host's surfaces and the SDK's. It is built once; a caller does not change it.
func Index() (contract.Index, error) { return merged() }

// Snapshots is the folder of the host's snapshot files, as contract.CheckWithFolder reads one.
func Snapshots() fs.FS {
	folder, err := fs.Sub(snapshotFiles, "snapshots")
	if err != nil { // The folder is embedded, so its name is valid.
		panic("contractindex: the embedded snapshots folder is missing")
	}
	return folder
}
