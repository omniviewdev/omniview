package derived

import (
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"slices"
	"strings"
	"syscall"
	"unicode"

	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

const (
	// MaxDataPackArchiveEntries and MaxDataPackArchiveBytes bound a compound data archive.
	MaxDataPackArchiveEntries = 4096
	MaxDataPackArchiveBytes   = 64 * mib
)

// DataPackMemberLimit returns the maximum bytes for a possible visual pack
// member. A caller must separately require its declaration in the file graph.
func DataPackMemberLimit(name string) int {
	if !strings.HasPrefix(name, "visuals/") || !validDataPath(name) {
		return 0
	}
	switch path.Ext(name) {
	case ".json":
		return maxPackBytes
	case ".svg", ".png":
		return maxPackAssetBytes
	default:
		return 0
	}
}

func validDataPath(name string) bool {
	return len(name) <= maxPackFilePathBytes && fs.ValidPath(name) && name != "." &&
		!strings.ContainsAny(name, `\:`) && strings.IndexFunc(name, unicode.IsControl) < 0
}

// ReadDataPackMember reads a bounded regular file without following links.
func ReadDataPackMember(root *os.Root, name string, limit int) ([]byte, error) {
	var opened *os.Root
	defer func() {
		if opened != nil {
			opened.Close()
		}
	}()
	rest := name
	for {
		part, next, hasParent := strings.Cut(rest, "/")
		if !hasParent {
			break
		}
		dir, err := openDataPackParent(root, name, part)
		if err != nil {
			return nil, err
		}
		if opened != nil {
			opened.Close()
		}
		opened = dir
		root, rest = dir, next
	}
	before, err := root.Lstat(rest)
	if err != nil {
		return nil, err
	}
	if !before.Mode().IsRegular() || before.Mode().Perm()&0o111 != 0 {
		return nil, fmt.Errorf("%s must be a regular non-executable file", name)
	}
	if before.Size() > int64(limit) {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, limit)
	}
	file, err := root.OpenFile(rest, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	after, err := file.Stat()
	if err != nil || !os.SameFile(before, after) || before.Mode() != after.Mode() {
		return nil, fmt.Errorf("%s changed while opening", name)
	}
	data, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if len(data) > limit {
		return nil, fmt.Errorf("%s exceeds %d bytes", name, limit)
	}
	return data, err
}

func openDataPackParent(root *os.Root, name, part string) (*os.Root, error) {
	before, err := root.Lstat(part)
	if err != nil {
		return nil, err
	}
	if !before.IsDir() {
		return nil, fmt.Errorf("%s: %q must be a directory, not a link", name, part)
	}
	dir, err := root.OpenRoot(part)
	if err != nil {
		return nil, err
	}
	after, err := dir.Stat(".")
	if err != nil || !os.SameFile(before, after) {
		dir.Close()
		return nil, fmt.Errorf("%s: %q changed while opening", name, part)
	}
	return dir, nil
}

// ValidateDataPacks checks declared visual packs and reads only the pack files
// and their canonical relative SVG or PNG sidecars. The caller must bound and
// confine each read; reading a file also proves it belongs to the archive.
func ValidateDataPacks(meta config.PluginMeta, read func(string, int) ([]byte, error)) error {
	declared := slices.Contains(meta.Capabilities, "visuals")
	if !declared && meta.Visuals == nil {
		return nil
	}
	if !declared || meta.Visuals == nil || len(meta.Visuals.Packs) == 0 || len(meta.Visuals.Packs) > MaxPluginPacks {
		return fmt.Errorf("visuals capability requires a visuals.packs list of 1 to %d files and vice versa", MaxPluginPacks)
	}
	files := meta.Visuals.Packs
	paths := make(map[string]bool, len(files))
	ids := make(map[string]bool, len(files))
	for _, file := range files {
		if DataPackMemberLimit(file) != maxPackBytes {
			return fmt.Errorf("invalid visual pack path %q", file)
		}
		canonical := strings.ToLower(file)
		if paths[canonical] {
			return fmt.Errorf("duplicate visual pack path %q", file)
		}
		paths[canonical] = true
		pack, err := parsePack(meta.ID, file, read, true)
		if err != nil {
			return err
		}
		if ids[pack.ID] {
			return fmt.Errorf("%s: duplicate visual pack ID %q", file, pack.ID)
		}
		ids[pack.ID] = true
	}
	return nil
}
