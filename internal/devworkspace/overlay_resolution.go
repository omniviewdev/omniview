package devworkspace

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"

	"github.com/google/uuid"
	"golang.org/x/mod/modfile"

	"github.com/omniviewdev/omniview/internal/devsdk"
	"github.com/omniviewdev/omniview/internal/devsession"
)

var errOverlayOverlap = errors.New("dependency edits overlap the owned overlay")

// Never format the user's module to remove a single replacement. Keep edits
// to adjacent requirements, comments, unrelated replacements and line endings.
func standaloneLinkBytes(ctx context.Context, e linkFile, current []byte) ([]byte, error) {
	if e.OriginalHash == e.AppliedHash {
		return current, nil
	}
	if filepath.Base(e.Path) != goModuleFile {
		return removeOwnedLinkDelta(ctx, e.Original, e.Applied, current)
	}
	owned, err := sdkReplacement(e.Path, e.Applied)
	if err != nil {
		return nil, err
	}
	if owned == nil {
		return removeOwnedLinkDelta(ctx, e.Original, e.Applied, current)
	}
	before, err := sdkReplacement(e.Path, e.Original)
	if err != nil || before != nil || owned.New.Version != "" {
		return nil, errOverlayOverlap
	}
	now, err := sdkReplacement(e.Path, current)
	if err != nil {
		return nil, err
	}
	if now == nil {
		return current, nil
	}
	if now.New != owned.New || now.Syntax.InBlock || len(now.Syntax.Suffix) != 0 {
		return nil, errOverlayOverlap
	}
	start, end := now.Syntax.Span()
	lineStart := bytes.LastIndexByte(current[:start.Byte], '\n') + 1
	lineEnd := len(current)
	if n := bytes.IndexByte(current[end.Byte:], '\n'); n >= 0 {
		lineEnd = end.Byte + n + 1
	}
	if len(bytes.TrimSpace(current[lineStart:start.Byte])) != 0 || len(bytes.TrimSpace(current[end.Byte:lineEnd])) != 0 {
		return nil, errOverlayOverlap
	}
	return append(current[:lineStart:lineStart], current[lineEnd:]...), nil
}

func sdkReplacement(path string, raw []byte) (*modfile.Replace, error) {
	file, err := modfile.Parse(path, raw, nil)
	if err != nil {
		return nil, errOverlayOverlap
	}
	var found *modfile.Replace
	for _, r := range file.Replace {
		if r.Old.Path == devsdk.Module {
			if found != nil || r.Old.Version != "" {
				return nil, errOverlayOverlap
			}
			found = r
		}
	}
	return found, nil
}

func exportStandalone(root string, e linkFile) (string, error) {
	if err := devsession.ValidatePrivateDirectory(root); err != nil {
		return "", err
	}
	parent, err := os.Open(root) //nolint:gosec // Validated private directory above; create the file relative to its open descriptor.
	if err != nil {
		return "", err
	}
	defer parent.Close()
	name := "standalone-" + uuid.NewString() + "-" + filepath.Base(e.Path)
	file, err := devsession.CreatePrivateFileAt(parent, name)
	if err != nil {
		return "", err
	}
	_, err = file.Write(e.Original)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return "", err
	}
	return filepath.Join(root, name), syncDirectory(root)
}
