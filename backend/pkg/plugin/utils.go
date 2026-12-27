package plugin

import (
	"archive/tar"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"gopkg.in/yaml.v3"

	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/themepack"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/contract"
)

// pluginMetaFile is the name of a plugin's metadata file.
const pluginMetaFile = "plugin.yaml"
const maxPluginMetadataSize = 1 << 20

// maxArchiveEntries is how many files and folders a package may hold: each is a file made on the disk.
const maxArchiveEntries = 20_000

var (
	errTooManyEntries  = errors.New("the plugin archive holds too many files")
	errMissingManifest = errors.New("missing required plugin.yaml")
	errMissingBinary   = errors.New("missing required binary")
)

// errInvalidPluginManifest marks a plugin.yaml that was read in full but that
// this host's SDK refuses to decode, such as a manifest written for an older
// SDK. The package is intact, so downloading it again cannot help.
var errInvalidPluginManifest = errors.New("invalid plugin.yaml")

func checkTarball(filePath string) error {
	return checkTarballForPlatform(filePath, plugintypes.BinaryName(), runtime.GOOS != "windows")
}

func checkTarballForPlatform(filePath, binaryName string, requireExecutable bool) error {
	file, err := os.Open(filePath)
	if err != nil {
		return err
	}
	defer file.Close()

	_, err = inspectTarball(file, binaryName, requireExecutable, nil)
	return err
}

// inspectTarball reads a package and answers its manifest. Where programs is not nil it is given the first bytes of each
// program under bin/plugin and bin/plugin.exe, and a package that misses this system's program answers its manifest with
// errMissingBinary.
func inspectTarball(compressed io.Reader, binaryName string, requireExecutable bool, programs map[string][]byte) (*config.PluginMeta, error) {
	gzipReader, err := gzip.NewReader(compressed)
	if err != nil {
		return nil, err
	}
	defer gzipReader.Close()

	tarReader := tar.NewReader(gzipReader)

	hasBinPlugin := false
	var metadata *config.PluginMeta
	var totalBytes int64
	var notExecutable bool

	for entries := 1; ; entries++ {
		header, readErr := tarReader.Next()
		if errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return nil, readErr
		}
		if entries > maxArchiveEntries {
			return nil, errTooManyEntries
		}
		if totalBytes, err = addExtractedSize(totalBytes, header.Size); err != nil {
			return nil, err
		}
		name := filepath.ToSlash(filepath.Clean(header.Name))
		if err = keepProgramHead(programs, name, header.Typeflag, tarReader); err != nil {
			return nil, err
		}
		// check for required files and executable
		switch name {
		case "bin/" + binaryName:
			hasBinPlugin = true
			notExecutable = requireExecutable && header.FileInfo().Mode()&0111 == 0
		case pluginMetaFile:
			var manifest []byte
			metadata, manifest, err = readArchiveMetadata(tarReader, header.Size)
			if err != nil {
				return nil, err
			}
			if programs != nil {
				programs[pluginMetaFile] = manifest
			}
		}
	}

	return metadata, checkPackaged(metadata, binaryName, hasBinPlugin, notExecutable)
}

// aliasedMember stands in programs for a member that differs from contract.json or plugin.yaml in case only.
const aliasedMember = "\x00aliased"

// keepProgramHead reads into programs the first bytes of an entry that is a program of the package, and contract.json.
func keepProgramHead(programs map[string][]byte, name string, kind byte, entry io.Reader) error {
	if programs == nil {
		return nil
	}
	limit := int64(binaryHeaderSize)
	switch rooted := strings.TrimPrefix(name, "/"); {
	case rooted == archiveFactsFile && kind != tar.TypeReg:
		return nil // Only a plain file is unpacked.
	case rooted == archiveFactsFile:
		// One byte over the limit is kept, so that a file that is too large is seen to be.
		name, limit = archiveFactsFile, contract.MaxIndexBytes+1
	case strings.EqualFold(rooted, archiveFactsFile), rooted != pluginMetaFile && strings.EqualFold(rooted, pluginMetaFile):
		programs[aliasedMember] = nil
		return nil
	case name != "bin/plugin" && name != "bin/plugin.exe":
		return nil
	}
	head, err := io.ReadAll(io.LimitReader(entry, limit))
	programs[name] = head
	return err
}

// checkPackaged refuses a package that misses its manifest, or the program that its manifest needs.
func checkPackaged(metadata *config.PluginMeta, binaryName string, hasBinary, notExecutable bool) error {
	switch {
	case metadata == nil:
		return errMissingManifest
	case notExecutable:
		return fmt.Errorf("bin/%s is not executable: %w", binaryName, errMissingBinary)
	// Only plugins with backend capabilities ship a binary; UI-only plugins
	// consist of plugin.yaml and their compiled assets.
	case metadata.HasBackendCapabilities() && !hasBinary:
		return errMissingBinary
	default:
		return nil
	}
}

func decodeArchiveMetadata(reader io.Reader, size int64) (*config.PluginMeta, error) {
	metadata, _, err := readArchiveMetadata(reader, size)
	return metadata, err
}

// readArchiveMetadata is decodeArchiveMetadata that answers the bytes it read, too.
func readArchiveMetadata(reader io.Reader, size int64) (*config.PluginMeta, []byte, error) {
	if size > maxPluginMetadataSize {
		return nil, nil, errors.New("plugin.yaml is too large")
	}
	// Read before decoding: the YAML decoder flattens read errors into syntax
	// errors, and a damaged archive must not pass for an invalid manifest.
	manifest, err := io.ReadAll(io.LimitReader(reader, maxPluginMetadataSize+1))
	if err != nil {
		return nil, nil, err
	}
	metadata, err := decodePluginManifest(manifest)
	return metadata, manifest, err
}

func decodePluginManifest(manifest []byte) (*config.PluginMeta, error) {
	if len(manifest) > maxPluginMetadataSize {
		return nil, errors.New("plugin.yaml is too large")
	}
	// An invalid telemetry block is dropped here and counted when the plugin
	// loads (installedMetadataForLoad), not once per read of the manifest.
	decoded, err := themepack.DecodeManifest(manifest)
	if err != nil {
		if refusedForRetiredKey(manifest, err) {
			return nil, fmt.Errorf("%w: %w: %w", errInvalidPluginManifest, errBuiltForOlderOmniview, err)
		}
		if found, ok := unknownKeysOf(manifest); ok {
			if found.needed != nil {
				return nil, newerHostRefusal(shownName(found.meta.Name, found.meta.ID), found.needed)
			}
			if len(found.lacks) > 0 {
				err = &unknownKeyError{cause: err, key: strings.TrimPrefix(found.lacks[0].Item, "key:")}
			}
		}
		return nil, fmt.Errorf("%w: %w", errInvalidPluginManifest, err)
	}
	if needed := neededHost(decoded.MinIDEVersion); needed != nil {
		return nil, newerHostRefusal(shownName(decoded.Meta.Name, decoded.Meta.ID), needed)
	}
	return &decoded.Meta, nil
}

// errBuiltForOlderOmniview marks a manifest that has a key the format no longer has.
var errBuiltForOlderOmniview = errors.New("plugin.yaml is of an older plugin format")

// refusedForRetiredKey reports that what refused the manifest is a key it had once and has no more: another mistake in a manifest that also carries one, such
// as the empty list that is let through, is that mistake.
func refusedForRetiredKey(manifest []byte, refusal error) bool {
	var keys map[string]yaml.Node
	if yaml.Unmarshal(manifest, &keys) != nil {
		return false
	}
	for key := range keys {
		if sentence, retired := config.RetiredKey(key); retired && strings.Contains(refusal.Error(), sentence) {
			return true
		}
	}
	return false
}

// sanitize archive file pathing from G305.
func sanitizeArchivePath(destination, target string) (string, error) {
	v := filepath.Join(destination, target)
	cleanDest := filepath.Clean(destination)
	// Allow the destination itself (e.g. "./") and any path inside it.
	if v == cleanDest || strings.HasPrefix(v, cleanDest+string(os.PathSeparator)) {
		return v, nil
	}

	return "", fmt.Errorf("%s: %s", "content filepath is tainted", target)
}

var errArchiveDigestMismatch = errors.New("extracted archive does not match the reviewed package")

func unpackPluginArchive(source string, destination string, verifiedDigest string, themes *themeArchiveEntries) error {
	return readVerifiedPluginArchive(source, verifiedDigest, MaxPluginSize, func(compressed io.Reader) error {
		return unpackPluginStream(compressed, destination, themes)
	})
}

// The reader and the digest check must observe the same compressed bytes.
func readVerifiedPluginArchive(source, verifiedDigest string, maxBytes int64, read func(io.Reader) error) error {
	file, err := os.Open(source)
	if err != nil {
		return err
	}
	defer file.Close()

	if verifiedDigest == "" {
		return read(file)
	}
	hash := sha256.New()
	bounded := &io.LimitedReader{R: file, N: maxBytes + 1}
	compressed := io.TeeReader(bounded, hash)
	if err = read(compressed); err != nil {
		return err
	}
	// Include gzip buffering, tar padding and trailing compressed bytes.
	if _, err = io.Copy(io.Discard, compressed); err != nil {
		return err
	}
	if bounded.N == 0 || hex.EncodeToString(hash.Sum(nil)) != verifiedDigest {
		return errArchiveDigestMismatch
	}
	return nil
}

func unpackPluginStream(compressed io.Reader, destination string, themes *themeArchiveEntries) error {
	gzipReader, err := gzip.NewReader(compressed)
	if err != nil {
		return err
	}
	defer gzipReader.Close()

	tarReader := tar.NewReader(gzipReader)

	var totalBytes int64

	// iterate through the files in the tarball
	for entries := 1; ; entries++ {
		var header *tar.Header
		header, err = tarReader.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}

			return err
		}
		if entries > maxArchiveEntries {
			return errTooManyEntries
		}

		// Check file size against MaxPluginSize before extraction
		if totalBytes, err = addExtractedSize(totalBytes, header.Size); err != nil {
			return err
		}

		if themes != nil {
			themes.observe(header)
			if themes.strict && themes.err != nil {
				return themes.err
			}
		}
		if err = extractPluginEntry(destination, header, tarReader); err != nil {
			return err
		}
	}
}

func extractPluginEntry(destination string, header *tar.Header, contents io.Reader) error {
	path, err := sanitizeArchivePath(destination, header.Name)
	if err != nil {
		return err
	}
	switch header.Typeflag {
	case tar.TypeDir:
		return os.MkdirAll(path, 0755)
	case tar.TypeReg:
		return extractRegularFile(path, header, contents)
	}
	return nil
}

// addExtractedSize adds an archive entry's size to the running total, failing
// if the entry or the total exceeds MaxPluginSize.
func addExtractedSize(totalBytes, size int64) (int64, error) {
	if size > MaxPluginSize {
		return totalBytes, errors.New("file size exceeds maximum allowed size")
	}

	totalBytes += size
	if totalBytes > MaxPluginSize {
		return totalBytes, errors.New("cumulative extraction size exceeds maximum allowed size")
	}
	return totalBytes, nil
}

// extractRegularFile writes the current tar entry (header) from tarReader to path,
// replacing any existing file.
func extractRegularFile(path string, header *tar.Header, tarReader io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return fmt.Errorf("error creating plugin directory: %w", err)
	}

	// if the file already exists, remove it
	if _, err := os.Stat(path); err == nil {
		if err = os.Remove(path); err != nil {
			return err
		}
	}

	outFile, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, os.FileMode(header.Mode))
	if err != nil {
		return err
	}

	// prevent DoS from huge files
	if _, err = io.CopyN(outFile, tarReader, MaxPluginSize); err != nil {
		if !errors.Is(err, io.EOF) {
			err = fmt.Errorf("error copying file: %w", err)
			outFile.Close()
			return err
		}
	}
	if closeErr := outFile.Close(); closeErr != nil {
		return fmt.Errorf("error closing extracted file: %w", closeErr)
	}
	return nil
}

func parseMetadataFromArchive(path string) (*config.PluginMeta, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	gzr, err := gzip.NewReader(f)
	if err != nil {
		return nil, err
	}
	defer gzr.Close()

	tr := tar.NewReader(gzr)

	for {
		var header *tar.Header
		header, err = tr.Next()
		if err != nil {
			if errors.Is(err, io.EOF) {
				// end of archive
				break
			}

			return nil, err
		}

		if filepath.ToSlash(filepath.Clean(header.Name)) == pluginMetaFile {
			return decodeArchiveMetadata(tr, header.Size)
		}
	}

	return nil, errors.New("'plugin.yaml' not found in download file")
}

func parseMetadataFromPluginPath(path string) (*config.PluginMeta, error) {
	metadata, err := themepack.LoadPluginMetadata(path)
	if err != nil {
		return nil, err
	}
	return &metadata, nil
}

// isGzippedTarball attempts to read the file as a gzipped tarball. If it succeeds in reading at least one
// header from the tar archive, it assumes the file is a valid gzipped tarball.
func isGzippedTarball(filePath string) bool {
	// Open the file for reading
	file, err := os.Open(filePath)
	if err != nil {
		return false
	}
	defer file.Close()

	// Create a gzip reader
	gzr, err := gzip.NewReader(file)
	if err != nil {
		return false
	}
	defer gzr.Close()

	// Create a tar reader from the gzip reader
	tr := tar.NewReader(gzr)

	// Attempt to read the first header from the tar archive
	_, err = tr.Next()
	if errors.Is(
		err,
		tar.ErrHeader,
	) { // Found a header, but it's invalid; still likely a tar archive
		return true
	}
	if err != nil {
		return false
	}

	// Successfully read at least one header, so it's likely a gzipped tarball
	return true
}

// CopyDir copies the content of src to dst. src should be a full path.
func CopyDir(dst, src string) error {
	return filepath.Walk(src, func(path string, info fs.FileInfo, err error) error {
		if err != nil {
			return err
		}

		// copy to this path
		outpath := filepath.Join(dst, strings.TrimPrefix(path, src))

		if info.IsDir() {
			_ = os.MkdirAll(outpath, info.Mode())
			return nil // means recursive
		}

		// handle irregular files
		if !info.Mode().IsRegular() {
			if info.Mode().Type()&os.ModeType == os.ModeSymlink {
				return copySymlinkWithinTree(src, path, outpath)
			}
			return nil
		}

		// copy contents of regular file efficiently

		// open input
		in, err := os.Open(path)
		if err != nil {
			return err
		}
		defer in.Close()

		// create output
		fh, err := os.Create(outpath)
		if err != nil {
			return err
		}
		defer fh.Close()

		// make it the same
		_ = fh.Chmod(info.Mode())

		// copy content
		_, err = io.Copy(fh, in)
		return err
	})
}

// copySymlinkWithinTree recreates the symlink at path as outpath, refusing
// links whose target resolves outside the source tree src.
func copySymlinkWithinTree(src, path, outpath string) error {
	link, err := os.Readlink(path)
	if err != nil {
		return err
	}
	// Resolve symlink target and verify it stays within the source tree.
	resolvedTarget := link
	if !filepath.IsAbs(link) {
		resolvedTarget = filepath.Join(filepath.Dir(path), link)
	}
	resolvedTarget = filepath.Clean(resolvedTarget)
	cleanSrc := filepath.Clean(src)
	if !strings.HasPrefix(resolvedTarget, cleanSrc+string(os.PathSeparator)) && resolvedTarget != cleanSrc {
		return fmt.Errorf("symlink %s points outside source tree: %s", path, link)
	}
	return os.Symlink(link, outpath)
}
