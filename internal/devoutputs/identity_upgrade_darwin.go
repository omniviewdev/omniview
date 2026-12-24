package devoutputs

import (
	"errors"
	"fmt"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/unix"
)

// v1 has no volume provenance. Bind a device to a UUID only after an exact
// device AND inode match on an independently selected authority. In particular,
// an unchanged inode on a renumbered device is not migration evidence. Translate
// only typed identity fields: snapshots can describe moved or retired paths.
// Inspection never persists the conversion. The next successful locked save
// writes the complete converted journal in one atomic replacement.
func upgradeIdentities(s scope, j *journal) error {
	m := legacyVolumes{s: s, prefixes: make(map[string]string)}
	if err := m.bindScope(j); err != nil {
		return err
	}
	for _, entry := range j.Entries {
		if entry == nil {
			return errors.New("nil output journal entry")
		}

		if err := m.convertEntry(j, entry); err != nil {
			return err
		}
	}
	j.Version = journalVersion
	j.RootIdentity = s.rootIdentity
	j.RepositoryIdentities = s.identities
	return nil
}

type legacyVolumes struct {
	s        scope
	prefixes map[string]string
}

func (m legacyVolumes) bind(path, recorded, expected string) error {
	if expected == absentKind {
		if recorded != expected {
			return identityMismatch(m.s, path, recorded, expected)
		}
		return nil
	}
	var st unix.Stat_t
	if err := unix.Lstat(path, &st); err != nil {
		return fmt.Errorf("verify legacy output identity %q: %w", path, err)
	}
	actual, err := darwinDirectoryIdentity(path, -1, &st)
	if err != nil {
		return err
	}
	dev := strconv.FormatInt(int64(st.Dev), 10)
	ino := strconv.FormatUint(st.Ino, 10)
	legacy := dev + ":" + ino
	if actual != expected || legacy != recorded {
		return identityMismatch(m.s, path, recorded, legacy+" ("+actual+")")
	}
	m.prefixes[dev] = strings.TrimSuffix(actual, ino)
	return nil
}

func (m legacyVolumes) bindScope(j *journal) error {
	if j.RootIdentity != "" {
		if err := m.bind(j.Root, j.RootIdentity, m.s.rootIdentity); err != nil {
			return err
		}
	}
	for id, path := range m.s.repos {
		if err := m.bind(path, j.RepositoryIdentities[id], m.s.identities[id]); err != nil {
			return err
		}
	}
	if j.RootIdentity == "" {
		// Non-aggregate v1 journals omitted the root. Never bootstrap a
		// different volume from such an omission.
		var root unix.Stat_t
		if err := unix.Lstat(j.Root, &root); err != nil {
			return err
		}
		prefix := m.prefixes[strconv.FormatInt(int64(root.Dev), 10)]
		if prefix == "" || prefix+strconv.FormatUint(root.Ino, 10) != m.s.rootIdentity {
			return identityMismatch(m.s, j.Root, j.RootIdentity, m.s.rootIdentity)
		}
	}
	return nil
}
func (m legacyVolumes) convert(path string, value *string) error {
	if *value == "" {
		return nil
	}
	dev, ino, ok := strings.Cut(*value, ":")
	n, err := strconv.ParseUint(ino, 10, 64)
	if !ok || m.prefixes[dev] == "" || err != nil || n == 0 || strconv.FormatUint(n, 10) != ino {
		return identityMismatch(m.s, path, *value, "no verified matching legacy volume and object ID")
	}
	*value = m.prefixes[dev] + ino
	return nil
}

func (m legacyVolumes) convertEntry(j *journal, entry *outputEntry) error {
	target := entry.Spec.Target
	if entry.Spec.Consumer == j.Root && j.RootIdentity == "" {
		return identityMismatch(m.s, j.Root, j.RootIdentity, m.s.rootIdentity)
	}
	images := []snapshot{entry.Expected, entry.Original}
	if p := entry.Pending; p != nil {
		if err := m.convert(p.Directory, &p.ContainerIdentity); err != nil {
			return err
		}
		if err := m.convert(filepath.Dir(target), &p.ParentIdentity); err != nil {
			return err
		}
		images = append(images, p.Before, p.After, p.Container)
	}
	if p := entry.Preservation; p != nil {
		if err := m.convert(filepath.Dir(p.Path), &p.ParentIdentity); err != nil {
			return err
		}
		if err := m.convert(filepath.Dir(target), &p.SourceParentIdentity); err != nil {
			return err
		}
		images = append(images, p.Before)
	}
	if c := entry.Cleanup; c != nil {
		images = append(images, c.Remove, c.Retain)
	}
	return m.convertImages(target, images)
}
func (m legacyVolumes) convertImages(target string, images []snapshot) error {
	for _, image := range images {
		for relative, value := range image {
			if value.Identity == "" {
				continue
			}
			if err := m.convert(target, &value.Identity); err != nil {
				return err
			}
			image[relative] = value
		}
	}
	return nil
}
