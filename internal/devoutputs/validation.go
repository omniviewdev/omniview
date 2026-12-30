package devoutputs

import (
	"errors"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
)

func validateSnapshotPaths(spec specification, values snapshot) error {
	for relative, value := range values {
		if relative != "." && (!filepath.IsLocal(relative) || filepath.Clean(relative) != relative || strings.Contains(relative, "\\") && filepath.Separator != '\\') {
			return errors.New("journal snapshot escapes its producer boundary")
		}
		for part := range strings.SplitSeq(filepath.ToSlash(relative), "/") {
			if part == ".git" {
				return errors.New("journal snapshot contains Git metadata")
			}
		}
		if spec.Mode == fileKindName && relative != "." {
			return errors.New("file producer snapshot contains another path")
		}
		if spec.Mode == filteredOutputMode && relative != "." &&
			(filepath.Dir(relative) != "." || !IsViteConfigTemporaryFile(relative)) {
			return errors.New("loader journal contains a non-loader path")
		}
		switch value.Kind {
		case fileKindName, directoryKind, absentKind:
		case "link":
			if spec.Kind != modules {
				return errors.New("source producer journal contains a link")
			}
		default:
			return errors.New("journal snapshot contains an unsupported file type")
		}
	}
	return nil
}
func validateEntryRecord(entry *outputEntry) error {
	if entry == nil {
		return errors.New("nil output journal entry")
	}
	if p := entry.Preservation; p != nil {
		if kind, err := producerKind(string(entry.Spec.Kind)); err != nil || kind != entry.Spec.Kind {
			return errors.New("invalid preservation producer")
		}
		if dependencyBoundary(entry.Spec.Kind) && (entry.Pending != nil || entry.Cleanup != nil || len(entry.Live) > 0 || p.Before["."].Kind != directoryKind) {
			return errors.New("invalid dependency preservation state")
		}
		if !filepath.IsAbs(p.Path) || filepath.Clean(p.Path) != p.Path || p.ParentIdentity == "" || p.SourceParentIdentity == "" || p.Head == "" && entry.Spec.Repository != "" {
			return errors.New("invalid producer preservation record")
		}
		if err := validateSnapshotPaths(entry.Spec, p.Before); err != nil {
			return err
		}
	}
	for _, values := range []snapshot{entry.Expected, entry.Original} {
		if err := validateSnapshotPaths(entry.Spec, values); err != nil {
			return err
		}
	}
	if p := entry.Pending; p != nil {
		id, err := uuid.Parse(p.Token)
		if err != nil || id == uuid.Nil || id.String() != p.Token {
			return errors.New("invalid producer capability token")
		}
		parent := filepath.Dir(entry.Spec.Target)
		if p.Directory != filepath.Join(parent, ".omniview-output-"+p.Token) || p.Backup != filepath.Join(backupDirectory(entry.Spec), ".omniview-before-"+p.Token) {
			return errors.New("producer stage/backup escapes its exact selected boundary")
		}
		state, err := p.state()
		if err != nil {
			return err
		}
		for _, values := range []snapshot{p.Before, p.After} {
			if state == producerAborting {
				break
			}
			if err = validateSnapshotPaths(entry.Spec, values); err != nil {
				return err
			}
		}
		container := entry.Spec
		container.Mode = treeMode
		if err = validateSnapshotPaths(container, p.Container); err != nil {
			return err
		}
		if state == producerAborting {
			if err = validateSnapshotPaths(container, p.After); err != nil {
				return err
			}
		}
	}
	if entry.Cleanup != nil {
		for _, values := range []snapshot{entry.Cleanup.Remove, entry.Cleanup.Retain} {
			if err := validateSnapshotPaths(entry.Spec, values); err != nil {
				return err
			}
		}
	}
	return nil
}
