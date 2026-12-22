package devworkspace

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"

	"gopkg.in/yaml.v3"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/omniviewdev/omniview/internal/instance"
	sdkconfig "github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
	"github.com/omniviewdev/plugin-sdk/pkg/types/capability"
)

const (
	pluginArchiveName       = "plugin.tar.gz"
	pluginArchiveBinaryName = "bin/plugin"
	// pluginArchiveMaxEntries bounds a published asset tree before packaging.
	pluginArchiveMaxEntries = 100_000
	pluginArchiveFileMode   = 0o644
	pluginArchiveBinaryMode = 0o755
)

// ArchivePluginStatus is the nonsecret receipt of one published and installed
// static plugin archive. It records observations, not a provenance claim
// beyond the build evidence the producer actually recorded.
type ArchivePluginStatus struct {
	Archive       string   `json:"archive"`
	ArchiveSHA256 string   `json:"archiveSHA256"`
	BackendSHA256 string   `json:"backendSHA256,omitempty"`
	AssetFiles    int      `json:"assetFiles"`
	Capabilities  []string `json:"capabilities,omitempty"`
	OperationID   string   `json:"operationID,omitempty"`
}

type archiveEntry struct {
	name     string
	path     string
	mode     int64
	contents []byte
}

// PublishPluginArchive joins the actual frontend and backend outputs this graph
// produced for one selected plugin into a canonical archive under an owned
// generated tree. It only reads outputs whose ownership ledgers still match
// their recorded publication, and only packages a backend binary this graph
// recorded destination-owned build evidence for. It never installs.
func (g *BuildGraph) PublishPluginArchive(ctx context.Context, plugin devcontract.Plugin) (string, ArchivePluginStatus, error) {
	source, metadata, themePack, err := archiveSource(g.workspace, plugin)
	if err != nil {
		return "", ArchivePluginStatus{}, err
	}
	return g.publishPluginSource(ctx, plugin, source, metadata, themePack)
}

func (g *BuildGraph) publishPluginSource(ctx context.Context, plugin devcontract.Plugin, source string, metadata sdkconfig.PluginMeta, themePack archiveThemePack) (string, ArchivePluginStatus, error) {
	var receipt ArchivePluginStatus
	if themePack.only {
		return g.publishThemeArchive(plugin, metadata, themePack)
	}
	backend, frontend := g.archivePluginNodes(plugin.ID)
	// The source manifest may have changed since graph construction. Never
	// package an old UI node for a plugin that no longer declares one.
	if _, includeUI := devcompose.PluginParticipation(&metadata); !includeUI {
		frontend = nil
	} else if frontend == nil && metadata.HasUICapabilities() {
		return "", receipt, fmt.Errorf("archive plugin %s declares UI capabilities but has no selected frontend", plugin.ID)
	}
	wantsBackend := metadata.HasBackendCapabilities()
	if wantsBackend && backend == nil {
		return "", receipt, fmt.Errorf("archive plugin %s declares backend capabilities but has no selected Go backend", plugin.ID)
	}
	declaresPacks := metadata.Visuals != nil && len(metadata.Visuals.Packs) > 0
	if backend == nil && frontend == nil && !declaresPacks && len(themePack.entries) == 0 {
		return "", receipt, fmt.Errorf("archive plugin %s has no selected frontend or backend output and declares no visual packs or themes", plugin.ID)
	}

	entries := themePack.entries
	metadata.StateIsolation = nil
	if wantsBackend {
		binary, digest, verifyErr := g.archivePluginBackend(ctx, plugin.ID, backend, &metadata)
		if verifyErr != nil {
			return "", receipt, verifyErr
		}
		entries = append(entries, binary)
		receipt.BackendSHA256 = digest
	}

	var verifyFrontend func() error
	if frontend != nil {
		assets, verify, assetErr := g.archivePluginFrontend(ctx, plugin.ID, frontend.Directory)
		if assetErr != nil {
			return "", receipt, assetErr
		}
		verifyFrontend = verify
		receipt.AssetFiles = len(assets)
		entries = append(entries, assets...)
	}
	if declaresPacks {
		// Pack files ship as authored; the Go tests that check them stay in the source.
		visualEntries, walkErr := archiveAssetEntries(filepath.Join(source, "visuals"), "visuals/", func(name string) bool {
			return !strings.HasSuffix(name, ".go")
		})
		if walkErr != nil {
			return "", receipt, fmt.Errorf("archive plugin %s visual packs: %w", plugin.ID, walkErr)
		}
		entries = append(entries, visualEntries...)
	}
	receipt.Capabilities = append(receipt.Capabilities, metadata.Capabilities...)
	encodedMetadata, err := yaml.Marshal(metadata)
	if err != nil {
		return "", receipt, err
	}
	return g.publishArchive(plugin.ID, receipt, encodedMetadata, entries, receipt.BackendSHA256, verifyFrontend)
}

func (g *BuildGraph) archivePluginNodes(pluginID string) (*BuildNode, *BuildNode) {
	var backend, frontend *BuildNode
	for index := range g.Nodes {
		switch g.Nodes[index].ID {
		case "plugin-backend:" + pluginID:
			backend = &g.Nodes[index]
		case "plugin-ui:" + pluginID:
			frontend = &g.Nodes[index]
		}
	}
	return backend, frontend
}

func (g *BuildGraph) archivePluginBackend(ctx context.Context, pluginID string, backend *BuildNode, metadata *sdkconfig.PluginMeta) (archiveEntry, string, error) {
	var entry archiveEntry
	buildPath := filepath.Join("build", pluginID)
	if _, err := publishedGeneratedTree(g.workspace, buildPath); err != nil {
		return entry, "", fmt.Errorf("archive plugin %s backend output is not an owned published build: %w", pluginID, err)
	}
	// The ledger digest is the byte authority. The host's artifact record
	// must accept the file, and its archived bytes must match the ledger.
	ledgerDigest, err := publishedGeneratedFileDigest(g.workspace, filepath.Join(buildPath, "plugin"))
	if err != nil {
		return entry, "", fmt.Errorf("archive plugin %s backend binary: %w", pluginID, err)
	}
	destination, err := generatedPath(g.workspace, buildPath)
	if err != nil {
		return entry, "", err
	}
	binaryPath := filepath.Join(destination, "plugin")
	identity, ok := g.attestedIdentity(pluginID)
	if !ok {
		return entry, "", fmt.Errorf("archive plugin %s has no build evidence recorded by this workspace build", pluginID)
	}
	if err = g.verifyUnchangedSDK(ctx, backend.Directory, identity); err != nil {
		return entry, "", err
	}
	if err = instance.VerifyPluginArtifactAtHome(g.artifactHome(), g.workspace.ResolvedWorkspace, pluginID, binaryPath); err != nil {
		return entry, "", fmt.Errorf("archive plugin %s backend does not match this workspace's build evidence: %w", pluginID, err)
	}
	// Only a source SDK has a checkout revision to attest. For a published SDK
	// the destination's own private host evidence authorizes the launch.
	if sourceIdentity, isSource := identity.Source(); isSource {
		provenance, provenanceErr := sdkconfig.BuildStateIsolationProvenance(binaryPath, sourceIdentity.Revision, sourceIdentity.SourceDigest)
		if provenanceErr != nil {
			return entry, "", provenanceErr
		}
		if provenance.BinarySHA256 != ledgerDigest {
			return entry, "", fmt.Errorf("archive plugin %s backend bytes changed after their recorded publication", pluginID)
		}
		metadata.StateIsolation = provenance
	}
	entry = archiveEntry{name: pluginArchiveBinaryName, path: binaryPath, mode: pluginArchiveBinaryMode, contents: nil}
	return entry, ledgerDigest, nil
}

func (g *BuildGraph) archivePluginFrontend(ctx context.Context, pluginID, directory string) ([]archiveEntry, func() error, error) {
	if _, err := devoutputs.Published(ctx, g.workspace.ResolvedWorkspace, directory, devoutputs.Distribution); err != nil {
		return nil, nil, fmt.Errorf("archive plugin %s frontend output is not an owned published build: %w", pluginID, err)
	}
	assets := filepath.Join(directory, "dist", "assets")
	if err := requireProducerFile(filepath.Join(assets, "entry.js")); err != nil {
		return nil, nil, err
	}
	entries, err := archiveAssetEntries(assets, "assets/", nil)
	if err != nil {
		return nil, nil, fmt.Errorf("archive plugin %s assets: %w", pluginID, err)
	}
	// Re-verify against this digest after packaging. A swap during the copy
	// must fail the plugin build.
	frontendDigest, err := devoutputs.Published(ctx, g.workspace.ResolvedWorkspace, directory, devoutputs.Distribution)
	if err != nil {
		return nil, nil, err
	}
	return entries, func() error {
		again, publishErr := devoutputs.Published(ctx, g.workspace.ResolvedWorkspace, directory, devoutputs.Distribution)
		if publishErr != nil || again != frontendDigest {
			return errors.Join(publishErr, fmt.Errorf("archive plugin %s frontend output changed while packaging", pluginID))
		}
		return nil
	}, nil
}

func (g *BuildGraph) publishArchive(pluginID string, receipt ArchivePluginStatus, encodedMetadata []byte, entries []archiveEntry, ledgerDigest string, verifyFrontend func() error) (string, ArchivePluginStatus, error) {
	seen := map[string]bool{"plugin.yaml": true}
	for _, entry := range entries {
		if seen[entry.name] {
			return "", receipt, fmt.Errorf("archive plugin %s has duplicate archive path %s", pluginID, entry.name)
		}
		seen[entry.name] = true
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].name < entries[j].name })

	prepared, err := PrepareGeneratedTree(g.workspace, filepath.Join("archive", pluginID), g.options.Generation)
	if err != nil {
		return "", receipt, err
	}
	staged := filepath.Join(prepared.Directory, pluginArchiveName)
	digest, writeErr := writePluginArchive(staged, encodedMetadata, entries, ledgerDigest)
	if writeErr == nil && verifyFrontend != nil {
		writeErr = verifyFrontend()
	}
	if writeErr != nil {
		_ = os.Remove(staged)
	}
	if err = errors.Join(writeErr, RecordGeneratedTree(prepared)); err != nil {
		return "", receipt, err
	}
	archiveRelative := filepath.Join("archive", pluginID, pluginArchiveName)
	published, err := publishedGeneratedFileDigest(g.workspace, archiveRelative)
	if err != nil {
		return "", receipt, err
	}
	if published != digest {
		return "", receipt, fmt.Errorf("archive plugin %s published archive differs from the written archive", pluginID)
	}
	receipt.Archive = filepath.Join(prepared.Destination, pluginArchiveName)
	receipt.ArchiveSHA256 = digest
	return receipt.Archive, receipt, nil
}

// archiveAssetEntries lists a published tree under prefix, keeping the files
// keep accepts (all when nil). Symlinks, devices and any other non-regular
// entry are refused, never followed or skipped.
func archiveAssetEntries(root, prefix string, keep func(name string) bool) ([]archiveEntry, error) {
	var entries []archiveEntry
	canonicalRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	if canonicalRoot != root {
		return nil, fmt.Errorf("asset root %s is redirected through a symlink", root)
	}
	err = filepath.WalkDir(root, func(path string, item fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if item.IsDir() || (keep != nil && !keep(item.Name())) {
			return nil
		}
		if !item.Type().IsRegular() {
			return fmt.Errorf("asset %s is not a regular file", path)
		}
		relative, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		// A redirected parent directory would pass the leaf check below.
		if canonical, err := filepath.EvalSymlinks(path); err != nil || canonical != path {
			return fmt.Errorf("asset %s is redirected through a symlink", path)
		}
		if len(entries) >= pluginArchiveMaxEntries {
			return fmt.Errorf("asset tree exceeds %d files", pluginArchiveMaxEntries)
		}
		entries = append(entries, archiveEntry{name: prefix + filepath.ToSlash(relative), path: path, mode: pluginArchiveFileMode})
		return nil
	})
	return entries, err
}

// writePluginArchive writes a deterministic gzip tar and returns its digest.
// A binary entry must still hash to expectedBinary while it is copied.
func writePluginArchive(destination string, metadata []byte, entries []archiveEntry, expectedBinary string) (string, error) {
	file, err := os.OpenFile(destination, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return "", err
	}
	digest := sha256.New()
	gz := gzip.NewWriter(io.MultiWriter(file, digest))
	tw := tar.NewWriter(gz)
	build := func() error {
		header := func(name string, mode, size int64) *tar.Header {
			return &tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Size: size, ModTime: time.Unix(0, 0), Format: tar.FormatPAX}
		}
		if headerErr := tw.WriteHeader(header("plugin.yaml", pluginArchiveFileMode, int64(len(metadata)))); headerErr != nil {
			return headerErr
		}
		if _, err := tw.Write(metadata); err != nil {
			return err
		}
		for _, entry := range entries {
			if err := copyArchiveEntry(tw, header, entry, expectedBinary); err != nil {
				return err
			}
		}
		return nil
	}
	buildErr := build()
	closeErr := errors.Join(tw.Close(), gz.Close(), file.Sync(), file.Close())
	if err = errors.Join(buildErr, closeErr); err != nil {
		return "", err
	}
	return hex.EncodeToString(digest.Sum(nil)), nil
}

func copyArchiveEntry(tw *tar.Writer, header func(string, int64, int64) *tar.Header, entry archiveEntry, expectedBinary string) error {
	if entry.contents != nil {
		if err := tw.WriteHeader(header(entry.name, entry.mode, int64(len(entry.contents)))); err != nil {
			return err
		}
		_, err := tw.Write(entry.contents)
		return err
	}
	// Classify before opening so a swapped FIFO or device cannot block the open.
	linked, err := os.Lstat(entry.path)
	if err != nil {
		return err
	}
	if !linked.Mode().IsRegular() {
		return fmt.Errorf("archive input %s is not a stable regular file", entry.name)
	}
	source, err := os.OpenFile(entry.path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer source.Close()
	opened, err := source.Stat()
	if err != nil {
		return err
	}
	if !opened.Mode().IsRegular() || !os.SameFile(opened, linked) {
		return fmt.Errorf("archive input %s is not a stable regular file", entry.name)
	}
	if err = tw.WriteHeader(header(entry.name, entry.mode, opened.Size())); err != nil {
		return err
	}
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(tw, hash), source)
	if err != nil {
		return err
	}
	if written != opened.Size() {
		return fmt.Errorf("archive input %s changed while packaging", entry.name)
	}
	if entry.name == pluginArchiveBinaryName && hex.EncodeToString(hash.Sum(nil)) != expectedBinary {
		return fmt.Errorf("archive backend bytes differ from the build evidence digest")
	}
	return nil
}

// archivePluginReady reports whether a non-dev installed plugin is usable,
// without inventing readiness the plugin has not reported. Backend plugins
// must be Running and have negotiated every declared backend capability.
func archivePluginReady(info sdktypes.PluginInfo) (bool, error) {
	if info.DevMode {
		return false, devcontract.Fail(4, "archive_runtime_conflict", fmt.Sprintf("plugin %s is linked as a managed development source, not an installed archive", info.ID))
	}
	if info.LastError != "" || info.Phase == "Failed" {
		return false, devcontract.Fail(5, "plugin_not_ready", fmt.Sprintf("archive plugin %s reported phase %q with an error", info.ID, info.Phase))
	}
	if !info.Enabled {
		return false, nil
	}
	if !info.Metadata.HasBackendCapabilities() {
		return info.Phase == "Running" || info.Phase == "Installed", nil
	}
	if info.Phase != "Running" {
		return false, nil
	}
	negotiated := map[string]bool{}
	for _, negotiatedCapability := range info.Capabilities {
		negotiated[strings.ToLower(string(negotiatedCapability))] = true
	}
	for _, declared := range info.Metadata.Capabilities {
		if archiveBackendCapability(declared) && !negotiated[strings.ToLower(declared)] {
			return false, nil
		}
	}
	return true, nil
}

// archiveBackendCapability is a declared capability that a running plugin must have negotiated: a backend capability that the
// host serves. One the host does not serve is never active, so readiness does not wait for it.
func archiveBackendCapability(name string) bool {
	c := capability.Capability(name)
	return c.IsBackend() && plugintypes.HostServes(c)
}
