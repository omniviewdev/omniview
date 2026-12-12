package resource

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strings"

	resourcev2 "github.com/omniviewdev/plugin-sdk/pkg/resource/v2"
)

const (
	authorityStoreName = "resource-authorities-v1"
	authorityRouteDir  = "resource-authorities-v2"
	authorityDirBatch  = 256
	authorityDirMode   = 0o700
	authorityFileMode  = 0o600
)

type authorityFileStore interface {
	OpenFile(string, int, os.FileMode) (*os.File, error)
	Stat(string) (fs.FileInfo, error)
	MkdirAll(string, os.FileMode) error
	Remove(string) error
	Rename(string, string) error
}

type authorityFileInfo struct {
	size    int64
	regular bool
}

type authorityDiskBinding struct {
	Provider     string                          `json:"provider"`
	ResourceType string                          `json:"resourceType"`
	Authority    string                          `json:"authority"`
	Hint         *resourcev2.NativeAuthorityHint `json:"hint,omitempty"`
}

// The v1 file is a read-only migration source. An empty v2 record is a durable
// tombstone when the same route has a legacy assignment.
type authorityDiskEntry struct {
	Plugin     string `json:"plugin"`
	Connection string `json:"connection"`
	authorityDiskBinding
}

type authorityRouteRecord struct {
	Plugin     string                 `json:"plugin"`
	Connection string                 `json:"connection"`
	Bindings   []authorityDiskBinding `json:"bindings"`
}

func authorityRouteFilename(key authorityConnection) string {
	hash := sha256.New()
	var size [8]byte
	binary.BigEndian.PutUint64(size[:], uint64(len(key.plugin)))
	_, _ = hash.Write(size[:])
	_, _ = io.WriteString(hash, key.plugin)
	_, _ = io.WriteString(hash, key.connection)
	var digest [sha256.Size]byte
	return hex.EncodeToString(hash.Sum(digest[:0])) + ".json"
}

func authorityRoutePath(key authorityConnection) string {
	return authorityRouteDir + "/" + authorityRouteFilename(key)
}

func (r *AuthorityResolver) initialize() error {
	if r.ready.Load() {
		return nil
	}
	r.initializeMu.Lock()
	defer r.initializeMu.Unlock()
	if r.ready.Load() {
		return nil
	}
	root, err := r.openRoot()
	if err != nil {
		return err
	}
	index, size, dirExists, err := readAuthorityIndex(root)
	if err != nil {
		return err
	}
	legacy, count, err := readLegacyAuthorities(root, index)
	if err != nil {
		return err
	}
	r.root, r.disk, r.diskBytes, r.diskFiles = root, index, size, len(index)
	r.legacy, r.boundTypes = legacy, count
	r.routes = make(map[authorityConnection]*authorityRoute)
	r.dirReady.Store(dirExists)
	r.ready.Store(true)
	return nil
}

// Only sizes and names are read here: no v2 record is decoded before its route
// is used, and opening the resolver never rewrites existing assignments.
func readAuthorityIndex(root authorityFileStore) (map[string]authorityFileInfo, int64, bool, error) {
	index := make(map[string]authorityFileInfo)
	dir, err := root.OpenFile(authorityRouteDir, os.O_RDONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return index, 0, false, nil
	}
	if err != nil {
		return nil, 0, false, err
	}
	defer h3Close(dir, "authority_directory_close")
	var size int64
	var visited int
	for {
		entries, readErr := dir.ReadDir(authorityDirBatch)
		visited += len(entries)
		if visited > 2*maxAuthorityBindings {
			return nil, 0, false, errors.New("authority: route file limit exceeded")
		}
		for _, entry := range entries {
			added, indexErr := indexAuthorityFile(root, index, entry)
			if indexErr != nil {
				return nil, 0, false, indexErr
			}
			if added > maxAuthorityStoreBytes-size || len(index) > maxAuthorityBindings {
				return nil, 0, false, errors.New("authority: route store limit exceeded")
			}
			size += added
		}
		if errors.Is(readErr, io.EOF) {
			return index, size, true, nil
		}
		if readErr != nil {
			return nil, 0, false, readErr
		}
	}
}

func indexAuthorityFile(root authorityFileStore, index map[string]authorityFileInfo, entry fs.DirEntry) (int64, error) {
	name, temp := strings.CutSuffix(entry.Name(), ".tmp")
	digest, jsonName := strings.CutSuffix(name, ".json")
	if !jsonName || len(digest) != sha256.Size*2 || strings.ContainsFunc(digest, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'f')
	}) {
		return 0, errors.New("authority: invalid route store entry")
	}
	if temp {
		// Staged files are never evidence. The plugin store has a single
		// writer, so an abandoned stage belongs to a retired process.
		return 0, root.Remove(authorityRouteDir + "/" + entry.Name())
	}
	info, err := entry.Info()
	if err != nil {
		return 0, err
	}
	index[name] = authorityFileInfo{size: info.Size(), regular: info.Mode().IsRegular()}
	return info.Size(), nil
}

func readLegacyAuthorities(root authorityFileStore, index map[string]authorityFileInfo) (map[authorityConnection]map[authorityType]authorityBinding, int, error) {
	legacy := make(map[authorityConnection]map[authorityType]authorityBinding)
	data, err := readAuthorityFile(root, authorityStoreName)
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(data) == 0) {
		return legacy, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	if err = resourcev2.ValidateJSON(data); err != nil {
		return nil, 0, fmt.Errorf("authority: invalid store JSON: %w", err)
	}
	if bytes.TrimSpace(data)[0] != '[' {
		return nil, 0, errors.New("authority: store must contain an entry sequence")
	}
	var entries []authorityDiskEntry
	if err = decodeAuthority(data, &entries); err != nil {
		return nil, 0, err
	}
	if len(entries) > maxAuthorityBindings {
		return nil, 0, errors.New("authority: binding limit exceeded")
	}
	for _, entry := range entries {
		key := authorityConnection{entry.Plugin, entry.Connection}
		if key.plugin == "" || key.connection == "" {
			return nil, 0, errors.New("authority: invalid persisted binding")
		}
		bindings := legacy[key]
		if bindings == nil {
			bindings = make(map[authorityType]authorityBinding)
			legacy[key] = bindings
		}
		if err = addAuthorityBinding(bindings, entry.authorityDiskBinding); err != nil {
			return nil, 0, err
		}
	}
	count := len(entries)
	for key, bindings := range legacy {
		if _, overridden := index[authorityRouteFilename(key)]; overridden {
			// Retain the key so future retirement cannot expose the v1 row.
			legacy[key] = nil
			count -= len(bindings)
		}
	}
	return legacy, count, nil
}

func readAuthorityFile(root authorityFileStore, path string) ([]byte, error) {
	info, err := root.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("authority: store entry is not a regular file")
	}
	if info.Size() > maxAuthorityStoreBytes {
		return nil, errors.New("authority: store exceeds byte limit")
	}
	file, err := root.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer h3Close(file, "authority_store_close")
	data, err := io.ReadAll(io.LimitReader(file, maxAuthorityStoreBytes+1))
	if err == nil && len(data) > maxAuthorityStoreBytes {
		return nil, errors.New("authority: store exceeds byte limit")
	}
	return data, err
}

func decodeAuthority(data []byte, out any) error {
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("authority: decode store: %w", err)
	}
	return nil
}

func addAuthorityBinding(bindings map[authorityType]authorityBinding, entry authorityDiskBinding) error {
	key := authorityType{entry.Provider, entry.ResourceType}
	if key.provider == "" || key.resourceType == "" || entry.Authority == "" {
		return errors.New("authority: invalid persisted binding")
	}
	if _, duplicate := bindings[key]; duplicate {
		return errors.New("authority: duplicate persisted route")
	}
	var binding authorityBinding
	binding.Authority, binding.HasHint = entry.Authority, entry.Hint != nil
	if binding.HasHint {
		binding.Hint = *entry.Hint
	}
	bindings[key] = binding
	return nil
}

func (r *AuthorityResolver) loadRouteLocked(route *authorityRoute) (*authoritySnapshot, error) {
	snapshot, err := r.peekRouteLocked(route)
	if err == nil && route.cold != nil {
		snapshot.publication = new(authorityPublication)
		route.cold = nil
		r.publishSnapshot(route, snapshot)
	}
	return snapshot, err
}

func (r *AuthorityResolver) peekRouteLocked(route *authorityRoute) (*authoritySnapshot, error) {
	if snapshot := route.published.Load(); snapshot != nil {
		return snapshot, snapshot.err
	}
	if route.cold != nil {
		return route.cold, nil
	}
	r.mu.Lock()
	legacy := r.legacy[route.key]
	info, exists := r.disk[route.name]
	r.mu.Unlock()
	if !exists {
		route.cold = &authoritySnapshot{bindings: legacy, publication: nil, err: nil}
		return route.cold, nil
	}
	if !info.regular {
		return nil, errors.New("authority: store entry is not a regular file")
	}
	bindings, err := r.readAuthorityRoute(route)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	if len(bindings) > maxAuthorityBindings-r.boundTypes {
		r.mu.Unlock()
		return nil, resourcev2.NewError("RESOURCE_LIMIT", "Authority binding limit reached.")
	}
	r.boundTypes += len(bindings)
	r.mu.Unlock()
	route.cold = &authoritySnapshot{bindings: bindings, publication: nil, err: nil}
	return route.cold, nil
}

func (r *AuthorityResolver) readAuthorityRoute(route *authorityRoute) (map[authorityType]authorityBinding, error) {
	data, err := readAuthorityFile(r.root, authorityRouteDir+"/"+route.name)
	if err != nil {
		return nil, err
	}
	if err = resourcev2.ValidateJSON(data); err != nil {
		return nil, fmt.Errorf("authority: invalid store JSON: %w", err)
	}
	var record authorityRouteRecord
	if err = decodeAuthority(data, &record); err != nil {
		return nil, err
	}
	if record.Plugin != route.key.plugin || record.Connection != route.key.connection || record.Bindings == nil {
		return nil, errors.New("authority: route record does not match its key")
	}
	if len(record.Bindings) > maxAuthorityBindings {
		return nil, errors.New("authority: binding limit exceeded")
	}
	bindings := make(map[authorityType]authorityBinding, len(record.Bindings))
	for _, entry := range record.Bindings {
		if err = addAuthorityBinding(bindings, entry); err != nil {
			return nil, err
		}
	}
	return bindings, nil
}

func encodeAuthorityRoute(route *authorityRoute, bindings map[authorityType]authorityBinding) ([]byte, error) {
	record := authorityRouteRecord{Plugin: route.key.plugin, Connection: route.key.connection, Bindings: make([]authorityDiskBinding, 0, len(bindings))}
	for key, binding := range bindings {
		entry := authorityDiskBinding{Provider: key.provider, ResourceType: key.resourceType, Authority: binding.Authority, Hint: nil}
		if binding.HasHint {
			entry.Hint = new(binding.Hint)
		}
		record.Bindings = append(record.Bindings, entry)
	}
	data, err := json.Marshal(record)
	if err != nil {
		return nil, err
	}
	if len(data) > maxAuthorityStoreBytes {
		return nil, errors.New("authority: store exceeds byte limit")
	}
	if err = resourcev2.ValidateJSON(data); err != nil {
		return nil, fmt.Errorf("authority: store JSON limit: %w", err)
	}
	return data, nil
}

type authorityReservation struct {
	file          string
	oldSize, size int64
	oldCount      int
	bytesReserved int64
	typesReserved int
	fileReserved  bool
	fileExisted   bool
}

func (r *AuthorityResolver) reserveRoute(name string, size int64, oldCount, count int) (authorityReservation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	old, exists := r.disk[name]
	reservation := authorityReservation{
		file: name, oldSize: old.size, size: size, oldCount: oldCount,
		bytesReserved: max(size-old.size, 0), typesReserved: max(count-oldCount, 0),
		fileReserved: !exists && size != 0, fileExisted: exists,
	}
	if reservation.bytesReserved > maxAuthorityStoreBytes-r.diskBytes || reservation.typesReserved > maxAuthorityBindings-r.boundTypes ||
		(reservation.fileReserved && r.diskFiles == maxAuthorityBindings) {
		return authorityReservation{}, resourcev2.NewError("RESOURCE_LIMIT", "Authority store limit reached.")
	}
	r.diskBytes += reservation.bytesReserved
	r.boundTypes += reservation.typesReserved
	if reservation.fileReserved {
		r.diskFiles++
	}
	return reservation, nil
}

func (r *AuthorityResolver) finishRoute(reservation authorityReservation, replaced bool, count int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.diskBytes -= reservation.bytesReserved
	r.boundTypes -= reservation.typesReserved
	if !replaced {
		if reservation.fileReserved {
			r.diskFiles--
		}
		return
	}
	r.diskBytes += reservation.size - reservation.oldSize
	r.boundTypes += count - reservation.oldCount
	if reservation.size == 0 {
		delete(r.disk, reservation.file)
		if reservation.fileExisted {
			r.diskFiles--
		}
	} else {
		r.disk[reservation.file] = authorityFileInfo{size: reservation.size, regular: true}
	}
}

// Caller owns the route lock throughout staging, rename and directory sync.
// The shared quota mutex is never held during filesystem calls.
func (r *AuthorityResolver) persistRouteLocked(route *authorityRoute, base *authoritySnapshot, bindings map[authorityType]authorityBinding, guard func() error) (*authoritySnapshot, error) {
	r.mu.Lock()
	_, legacy := r.legacy[route.key]
	r.mu.Unlock()
	var data []byte
	var err error
	if len(bindings) != 0 || legacy {
		data, err = encodeAuthorityRoute(route, bindings)
		if err != nil {
			return nil, err
		}
	}
	reservation, err := r.reserveRoute(route.name, int64(len(data)), len(base.bindings), len(bindings))
	if err != nil {
		return nil, err
	}
	replaced, err := r.replaceAuthorityRoute(route.name, data, guard)
	if err != nil {
		r.finishRoute(reservation, replaced, 0)
		if replaced {
			// The rename completed but its durability is uncertain. Do not
			// keep serving the old authority or admit the new one.
			r.publish(route, nil, err)
		}
		return nil, err
	}
	r.finishRoute(reservation, replaced, len(bindings))
	r.mu.Lock()
	if legacy {
		r.legacy[route.key] = nil
	}
	r.mu.Unlock()
	return r.publish(route, bindings, nil), nil
}

func (r *AuthorityResolver) replaceAuthorityRoute(name string, data []byte, guard func() error) (bool, error) {
	path := authorityRouteDir + "/" + name
	if data == nil {
		return r.removeAuthorityRoute(path, guard)
	}
	if err := r.ensureAuthorityDirectory(); err != nil {
		return false, err
	}
	return r.writeAuthorityRoute(path, data, guard)
}

func (r *AuthorityResolver) removeAuthorityRoute(path string, guard func() error) (bool, error) {
	info, err := r.root.Stat(path)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("authority: store entry is not a regular file")
	}
	if guard != nil {
		if err = guard(); err != nil {
			return false, err
		}
	}
	if err = r.root.Remove(path); err != nil {
		return false, err
	}
	return true, syncStoreDirectory(r.root, authorityRouteDir)
}

func (r *AuthorityResolver) ensureAuthorityDirectory() error {
	if r.dirReady.Load() {
		return nil
	}
	if err := r.root.MkdirAll(authorityRouteDir, authorityDirMode); err != nil {
		return err
	}
	if err := syncStoreDirectory(r.root, "."); err != nil {
		return err
	}
	r.dirReady.Store(true)
	return nil
}

func (r *AuthorityResolver) writeAuthorityRoute(path string, data []byte, guard func() error) (_ bool, retErr error) {
	temp := path + ".tmp"
	file, err := r.root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, authorityFileMode)
	if err != nil {
		return false, err
	}
	defer func() {
		if temp != "" {
			retErr = errors.Join(retErr, r.root.Remove(temp))
		}
	}()
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return false, err
	}
	if guard != nil {
		if err = guard(); err != nil {
			return false, err
		}
	}
	if err = r.root.Rename(temp, path); err != nil {
		return false, err
	}
	temp = ""
	return true, syncStoreDirectory(r.root, authorityRouteDir)
}
