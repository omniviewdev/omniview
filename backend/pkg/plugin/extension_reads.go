package plugin

import (
	"crypto/sha256"
	"strings"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/extensionread"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/extmanifest"
)

const (
	readIDLimit       = 256
	readEndpointLimit = extensionSegmentLimit + len("/") + extensionSegmentLimit
	readFieldString   = "string"
	readFieldNumber   = "number"
)

// declaredRead is the read an owner's point declares: its versioned ID, such as owner/edges@1, and the row it publishes.
type declaredRead struct {
	ID  string
	Row map[string]string
}

// declaredReads indexes the reads an owner's manifest declares, by local point ID. It reads only points[].{id,read} of a
// manifest that has its shape: the renderer's canonical decoder owns every other rule, and a source it refuses never
// reaches a read.
func declaredReads(manifest []byte) (map[string]declaredRead, error) {
	document, err := extmanifest.Decode(manifest)
	if err != nil {
		return nil, errExtensionUnavailable
	}
	reads := make(map[string]declaredRead)
	seen := make(map[string]bool, len(document.Points))
	for _, point := range document.Points {
		if !extensionSegment(point.ID) || seen[point.ID] {
			return nil, errExtensionUnavailable
		}
		seen[point.ID] = true
		if point.Read == nil {
			continue
		}
		read := declaredRead{ID: point.Read.ID, Row: point.Read.Row}
		if !read.valid() {
			return nil, errExtensionUnavailable
		}
		reads[point.ID] = read
	}
	return reads, nil
}

func (r declaredRead) valid() bool {
	if r.ID == "" || len(r.ID) > readIDLimit || len(r.Row) == 0 {
		return false
	}
	for name, kind := range r.Row {
		if !extensionSegment(name) || kind != readFieldString && kind != readFieldNumber {
			return false
		}
	}
	return true
}

func readEndpoint(name string) (string, string, bool) {
	if len(name) > readEndpointLimit {
		return "", "", false
	}
	owner, local, ok := strings.Cut(name, "/")
	return owner, local, ok && extensionOwnerID(owner) && extensionSegment(local)
}

// declaredRead answers the read an owner's point declares for this load. The manifest is read once per load, from the
// load's own package: the assets directory of an installed plugin, the snapshot of a development link. It is the
// manifest the window was given, by its digest: a load that published none declares no read.
func (pm *pluginManager) declaredRead(s *extensionInstall, point string) (declaredRead, bool) {
	published := s.manifestDigest.Load()
	if published == nil {
		var none declaredRead
		return none, false
	}
	s.readsOnce.Do(func() {
		data, err := pm.readInstallAsset(s, extensionManifestFile, extensionManifestLimit)
		if err == nil && sha256.Sum256(data) != *published {
			err = errExtensionUnavailable
		}
		if err != nil {
			s.readsErr = err
			return
		}
		s.reads, s.readsErr = declaredReads(data)
	})
	read, declared := s.reads[point]
	return read, declared && s.readsErr == nil
}

// ResolveExtensionRead joins two running loads to the read the owner's point declares. The caller proves the selected
// mount, the actual comparison values, the authenticated root and the citations separately, at dispatch and at delivery.
func (pm *pluginManager) ResolveExtensionRead(key extensionread.Binding) (extensionread.Contract, bool) {
	var denied extensionread.Contract
	ownerID, pointID, ok := readEndpoint(key.Point)
	if !ok || key.Read == "" {
		return denied, false
	}
	peerID, _, ok := readEndpoint(key.Offer)
	if !ok {
		return denied, false
	}
	owner := pm.currentInstall(ownerID, key.OwnerGeneration)
	peer := pm.currentInstall(peerID, key.ContributorGeneration)
	if owner == nil || peer == nil {
		return denied, false
	}
	read, declared := pm.declaredRead(owner, pointID)
	if !declared || read.ID != key.Read {
		return denied, false
	}
	// The read above did I/O outside recordsMu. Both loads must still be the running ones afterwards.
	pm.recordsMu.RLock()
	defer pm.recordsMu.RUnlock()
	if !pm.extensionCurrentLocked(ownerID, owner) || !pm.extensionCurrentLocked(peerID, peer) {
		return denied, false
	}
	return extensionread.Contract{Operation: read.ID, Row: read.Row, OwnerLife: owner.life, ContributorLife: peer.life}, true
}
