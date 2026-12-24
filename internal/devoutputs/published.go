package devoutputs

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
)

// Published returns the content digest of a staged producer output that still
// exactly matches its last controlled publication, including directory
// identities. It refuses outputs that were never published by a controlled
// producer, have a live/unfinished writer or interrupted recovery, or changed
// since publication. The digest omits directory identities, so an identical
// republished tree has the same digest; it is not reuse authority by itself.
func Published(ctx context.Context, w devcontract.ResolvedWorkspace, consumer string, kind Producer) (string, error) {
	digests, err := PublishedTogether(ctx, w, []Publication{{Consumer: consumer, Kind: kind, DeclarationsOnly: false}})
	if err != nil {
		return "", err
	}
	return digests[0], nil
}

// Publication selects one controlled output. DeclarationsOnly projects a
// validated distribution, never a subset of the ownership check.
type Publication struct {
	Consumer         string
	Kind             Producer
	DeclarationsOnly bool
}

// PublishedTogether verifies a dependency set against one locked journal
// image. Results follow request order. No partial evidence escapes on error.
func PublishedTogether(ctx context.Context, w devcontract.ResolvedWorkspace, outputs []Publication) ([]string, error) {
	s, scopeErr := newScope(w)
	if scopeErr != nil {
		return nil, scopeErr
	}
	digests := make([]string, len(outputs))
	lockErr := locked(ctx, s, func(j *journal) error {
		if j.Restoring {
			return errors.New("repository output restoration is incomplete")
		}
		for i, output := range outputs {
			if err := ctx.Err(); err != nil {
				return err
			}
			digest, err := output.verify(ctx, s, j)
			if err != nil {
				return fmt.Errorf("verify %s publication: %w", output.Kind, err)
			}
			digests[i] = digest
		}
		return nil
	})
	if lockErr != nil {
		return nil, lockErr
	}
	return digests, nil
}

func (output Publication) verify(ctx context.Context, s scope, j *journal) (string, error) {
	kind := output.Kind
	if kind != Distribution && (output.DeclarationsOnly || kind != Bindings && kind != Shims && kind != YAMLWorker) {
		return "", errors.New("producer is not a staged repository output")
	}
	spec, err := s.spec(output.Consumer, kind)
	if err != nil {
		return "", err
	}
	entry := j.Entries[keyOf(spec)]
	if entry == nil {
		return "", conflict(spec, "unowned", "publication", nil, nil, errors.New("repository output has no controlled publication"))
	}
	if len(entry.Live) > 0 || entry.Pending != nil || entry.Cleanup != nil || entry.Preservation != nil {
		return "", entryConflict(entry, "publication", nil, errors.New("repository output has an unfinished writer"))
	}
	actual, err := snapshotPathContext(ctx, entry.Spec, entry.Exclude)
	if err != nil {
		return "", err
	}
	if len(actual) == 0 || !sameSnapshot(actual, physical(entry.Expected)) {
		return "", entryConflict(entry, "publication", actual, errors.New("repository output changed since its controlled publication"))
	}
	return output.digest(actual), nil
}

func (output Publication) digest(actual snapshot) string {
	if output.DeclarationsOnly {
		for path, item := range actual {
			if item.Kind != fileKindName || !strings.HasSuffix(path, ".d.ts") && !strings.HasSuffix(path, ".d.mts") && !strings.HasSuffix(path, ".d.cts") {
				delete(actual, path)
			}
		}
		if len(actual) == 0 {
			return ""
		}
	}
	return contentDigest(actual)
}

// contentDigest hashes a snapshot's paths, kinds, content hashes, link
// targets and modes, but not directory identities.
func contentDigest(values snapshot) string {
	paths := make([]string, 0, len(values))
	for path := range values {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	digest := sha256.New()
	for _, path := range paths {
		value := values[path]
		fmt.Fprintf(digest, "%q %s %s %q %o\n", path, value.Kind, value.Hash, value.Link, value.Mode)
	}
	return hex.EncodeToString(digest.Sum(nil))
}
