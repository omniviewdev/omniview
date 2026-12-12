package resource

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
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

	// The shortest valid nonempty binding and empty record bound an unread
	// file's possible binding count without opening it. Commas separate rows.
	authorityMinBindingBytes = int64(len(`{"provider":"p","resourceType":"t","authority":"a"}`))
	authorityMinRecordBytes  = int64(len(`{"plugin":"p","connection":"c","bindings":[]}`))
)

type authorityFileStore interface {
	OpenFile(string, int, os.FileMode) (*os.File, error)
	Stat(string) (fs.FileInfo, error)
	MkdirAll(string, os.FileMode) error
	Remove(string) error
	Rename(string, string) error
}

type authorityFileInfo struct {
	size      int64
	bindings  int
	regular   bool
	estimated bool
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

func (r *AuthorityResolver) initialize(ctx context.Context) error {
	if r.ready.Load() {
		return nil
	}
	if err := r.initializeMu.LockContext(ctx); err != nil {
		return err
	}
	defer r.initializeMu.Unlock()
	if r.ready.Load() {
		return nil
	}
	root, err := r.openRoot()
	if err != nil {
		return err
	}
	index, usage, err := readAuthorityIndex(root)
	if err != nil {
		return err
	}
	legacy, count, err := readLegacyAuthorities(root, index)
	if err != nil {
		return err
	}
	usage.bindings += count
	r.root, r.disk, r.usage = root, index, usage
	r.legacy = legacy
	r.routes = make(map[authorityConnection]*authorityRoute)
	r.ready.Store(true)
	return nil
}

// Startup charges unread records conservatively from filesystem metadata. Only
// the accessed route, or a write near the binding cap, needs to decode bodies.
func readAuthorityIndex(root authorityFileStore) (map[string]authorityFileInfo, authorityUsage, error) {
	var usage authorityUsage
	index := make(map[string]authorityFileInfo)
	dir, err := root.OpenFile(authorityRouteDir, os.O_RDONLY, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return index, usage, nil
	}
	if err != nil {
		return nil, authorityUsage{}, err
	}
	defer h3Close(dir, "authority_directory_close")
	var visited int
	for {
		entries, readErr := dir.ReadDir(authorityDirBatch)
		visited += len(entries)
		if visited > 2*maxAuthorityBindings {
			return nil, authorityUsage{}, errors.New("authority: route file limit exceeded")
		}
		for _, entry := range entries {
			if indexErr := indexAuthorityFile(root, index, &usage, entry); indexErr != nil {
				return nil, authorityUsage{}, indexErr
			}
		}
		if errors.Is(readErr, io.EOF) {
			return index, usage, nil
		}
		if readErr != nil {
			return nil, authorityUsage{}, readErr
		}
	}
}

func indexAuthorityFile(root authorityFileStore, index map[string]authorityFileInfo, usage *authorityUsage, entry fs.DirEntry) error {
	name, temp := strings.CutSuffix(entry.Name(), ".tmp")
	digest, jsonName := strings.CutSuffix(name, ".json")
	if !jsonName || len(digest) != sha256.Size*2 || strings.ContainsFunc(digest, func(r rune) bool {
		return (r < '0' || r > '9') && (r < 'a' || r > 'f')
	}) {
		return errors.New("authority: invalid route store entry")
	}
	if temp {
		// Staged files are never evidence. At startup no writer owns them.
		return root.Remove(authorityRouteDir + "/" + entry.Name())
	}
	info, err := entry.Info()
	if err != nil {
		return err
	}
	size := info.Size()
	if size > maxAuthorityStoreBytes-usage.bytes || usage.files == maxAuthorityBindings {
		return errors.New("authority: route store limit exceeded")
	}
	regular := info.Mode().IsRegular()
	var bindings int
	if regular {
		bindings = int(max(0, (size-authorityMinRecordBytes+1)/(authorityMinBindingBytes+1)))
	}
	index[name] = authorityFileInfo{size: size, bindings: bindings, regular: regular, estimated: bindings > 0}
	usage.bytes += size
	usage.files++
	usage.bindings += bindings
	return nil
}

func readLegacyAuthorities(root authorityFileStore, index map[string]authorityFileInfo) (map[authorityConnection]map[authorityType]authorityBinding, int, error) {
	legacy := make(map[authorityConnection]map[authorityType]authorityBinding)
	data, err := readAuthorityFile(root, authorityStoreName, maxAuthorityStoreBytes)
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

func readAuthorityFile(root authorityFileStore, path string, maxBytes int64) ([]byte, error) {
	info, err := root.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("authority: store entry is not a regular file")
	}
	if info.Size() > maxBytes {
		return nil, errors.New("authority: store exceeds byte limit")
	}
	file, err := root.OpenFile(path, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer h3Close(file, "authority_store_close")
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err == nil && int64(len(data)) > maxBytes {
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
	if route.pending != nil {
		return r.recoverRouteLocked(route)
	}
	snapshot, err := r.peekRouteLocked(route)
	if err == nil && route.cold != nil {
		r.publishRouteLocked(route, snapshot)
	}
	return snapshot, err
}

func (r *AuthorityResolver) peekRouteLocked(route *authorityRoute) (*authoritySnapshot, error) {
	if route.pending != nil {
		return nil, route.pending.err
	}
	if snapshot := route.published.Load(); snapshot != nil {
		return snapshot, nil
	}
	if route.cold != nil {
		return route.cold, nil
	}
	r.mu.Lock()
	legacy := r.legacy[route.key]
	info, exists := r.disk[route.name]
	r.mu.Unlock()
	if !exists {
		route.cold = &authoritySnapshot{bindings: legacy, publication: nil}
		return route.cold, nil
	}
	if !info.regular {
		return nil, errors.New("authority: store entry is not a regular file")
	}
	bindings, err := readAuthorityRoute(r.root, route, info)
	if err != nil {
		return nil, err
	}
	r.accountRouteCount(route.name, len(bindings))
	route.cold = &authoritySnapshot{bindings: bindings, publication: nil}
	return route.cold, nil
}

func readAuthorityRecord(root authorityFileStore, name string, info authorityFileInfo) (authorityRouteRecord, error) {
	var record authorityRouteRecord
	data, err := readAuthorityFile(root, authorityRouteDir+"/"+name, info.size)
	if err != nil {
		return record, err
	}
	if int64(len(data)) != info.size {
		return record, errors.New("authority: indexed route file size changed")
	}
	if err = resourcev2.ValidateJSON(data); err != nil {
		return record, fmt.Errorf("authority: invalid store JSON: %w", err)
	}
	if err = decodeAuthority(data, &record); err != nil {
		return record, err
	}
	if record.Plugin == "" || record.Connection == "" || record.Bindings == nil {
		return record, errors.New("authority: invalid route record")
	}
	bindings := len(record.Bindings)
	if bindings > maxAuthorityBindings || bindings > info.bindings || (!info.estimated && bindings != info.bindings) {
		return record, errors.New("authority: route binding count does not match its index")
	}
	return record, nil
}

func readAuthorityRoute(root authorityFileStore, route *authorityRoute, info authorityFileInfo) (map[authorityType]authorityBinding, error) {
	record, err := readAuthorityRecord(root, route.name, info)
	if err != nil {
		return nil, err
	}
	if record.Plugin != route.key.plugin || record.Connection != route.key.connection {
		return nil, errors.New("authority: route record does not match its key")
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

type authorityUsage struct {
	bytes           int64
	files, bindings int
}

type authorityReservation struct {
	before, after authorityUsage
}

// Hold the larger value of each dimension until the mutation is durable. In
// particular, a removal with an uncertain directory sync frees no quota.
func (r authorityReservation) held() authorityUsage {
	return authorityUsage{max(r.before.bytes, r.after.bytes), max(r.before.files, r.after.files), max(r.before.bindings, r.after.bindings)}
}

func (r *AuthorityResolver) accountRouteCount(name string, count int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	info, exists := r.disk[name]
	if !exists || !info.estimated {
		return
	}
	r.usage.bindings += count - info.bindings
	info.bindings, info.estimated = count, false
	r.disk[name] = info
}

func (r *AuthorityResolver) refineRouteCounts(growth int) {
	r.mu.Lock()
	var names []string
	for name, info := range r.disk {
		if info.estimated {
			names = append(names, name)
		}
	}
	r.mu.Unlock()
	for _, name := range names {
		r.mu.Lock()
		enough := growth <= maxAuthorityBindings-r.usage.bindings
		info := r.disk[name]
		r.mu.Unlock()
		if enough {
			return
		}
		if !info.estimated {
			continue
		}
		// No global lock spans this read. A writer must load and count
		// its own file first, so a file still marked estimated cannot
		// have changed when accountRouteCount applies this result.
		record, err := readAuthorityRecord(r.root, name, info)
		if err == nil && authorityRouteFilename(authorityConnection{record.Plugin, record.Connection}) == name {
			r.accountRouteCount(name, len(record.Bindings))
		}
	}
}

func (r *AuthorityResolver) reserveRoute(route *authorityRoute, size int64, count int) (authorityReservation, error) {
	after := authorityUsage{bytes: size, files: 0, bindings: count}
	if size != 0 {
		after.files = 1
	}
	assessed := false
	for {
		r.mu.Lock()
		var before authorityUsage
		if info, exists := r.disk[route.name]; exists {
			before = authorityUsage{info.size, 1, info.bindings}
		} else {
			before.bindings = len(r.legacy[route.key])
		}
		reservation := authorityReservation{before, after}
		held := reservation.held()
		growth := held.bindings - before.bindings
		bindingLimit := growth > 0 && growth > maxAuthorityBindings-r.usage.bindings
		if held.bytes-before.bytes > maxAuthorityStoreBytes-r.usage.bytes ||
			held.files-before.files > maxAuthorityBindings-r.usage.files || (bindingLimit && assessed) {
			r.mu.Unlock()
			return authorityReservation{}, resourcev2.NewError("RESOURCE_LIMIT", "Authority store limit reached.")
		}
		if bindingLimit {
			r.mu.Unlock()
			r.refineRouteCounts(growth)
			assessed = true
			continue
		}
		r.usage.bytes += held.bytes - before.bytes
		r.usage.files += held.files - before.files
		r.usage.bindings += growth
		r.mu.Unlock()
		return reservation, nil
	}
}

func (r *AuthorityResolver) finishRoute(route *authorityRoute, reservation authorityReservation, committed bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	target := reservation.before
	if committed {
		target = reservation.after
		if target.files == 0 {
			delete(r.disk, route.name)
		} else {
			r.disk[route.name] = authorityFileInfo{size: target.bytes, bindings: target.bindings, regular: true, estimated: false}
		}
		if _, legacy := r.legacy[route.key]; legacy {
			r.legacy[route.key] = nil // keep marker so retirement cannot expose v1
		}
	}
	held := reservation.held()
	r.usage.bytes += target.bytes - held.bytes
	r.usage.files += target.files - held.files
	r.usage.bindings += target.bindings - held.bindings
}

type authorityPendingWrite struct {
	reservation authorityReservation
	bindings    map[authorityType]authorityBinding
	err         error
}

// Caller owns the route lock through staging, mutation and directory sync.
// commit, if set, checks the caller's fence around only the namespace mutation.
func (r *AuthorityResolver) persistRouteLocked(route *authorityRoute, bindings map[authorityType]authorityBinding, commit func(func() error) error) (*authoritySnapshot, error) {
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
	reservation, err := r.reserveRoute(route, int64(len(data)), len(bindings))
	if err != nil {
		return nil, err
	}
	if err = r.replaceAuthorityRoute(route, data, commit); err != nil {
		r.finishRoute(route, reservation, false)
		return nil, err
	}
	if err = syncStoreDirectory(r.root, authorityRouteDir); err != nil {
		// Neither the former nor the proposed assignments are usable yet.
		// Keep the reservation until a writer reconciles the actual route.
		route.pending = &authorityPendingWrite{reservation, bindings, err}
		r.publishRouteLocked(route, nil)
		return nil, err
	}
	r.finishRoute(route, reservation, true)
	return r.publishRouteLocked(route, &authoritySnapshot{bindings: bindings, publication: nil}), nil
}

func (r *AuthorityResolver) recoverRouteLocked(route *authorityRoute) (*authoritySnapshot, error) {
	pending := route.pending
	if err := r.verifyAuthorityMutation(route, pending); err != nil {
		return nil, err
	}
	if err := syncStoreDirectory(r.root, authorityRouteDir); err != nil {
		return nil, err
	}
	r.finishRoute(route, pending.reservation, true)
	route.pending = nil
	return r.publishRouteLocked(route, &authoritySnapshot{bindings: pending.bindings, publication: nil}), nil
}

func (r *AuthorityResolver) verifyAuthorityMutation(route *authorityRoute, pending *authorityPendingWrite) error {
	after := pending.reservation.after
	if after.files == 0 {
		_, err := r.root.Stat(authorityRouteDir + "/" + route.name)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			return nil
		case err != nil:
			return err
		default:
			return errors.New("authority: removed route reappeared before directory sync")
		}
	}
	info := authorityFileInfo{size: after.bytes, bindings: after.bindings, regular: true, estimated: false}
	bindings, err := readAuthorityRoute(r.root, route, info)
	if err != nil {
		return err
	}
	if !maps.Equal(bindings, pending.bindings) {
		return errors.New("authority: replaced route changed before directory sync")
	}
	return nil
}

func (r *AuthorityResolver) replaceAuthorityRoute(route *authorityRoute, data []byte, commit func(func() error) error) error {
	if err := r.ensureAuthorityDirectory(); err != nil {
		return err
	}
	path := authorityRouteDir + "/" + route.name
	if data != nil {
		return r.writeAuthorityRoute(route, path, data, commit)
	}
	info, err := r.root.Stat(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("authority: store entry is not a regular file")
	}
	return commitAuthorityMutation(commit, func() error { return r.root.Remove(path) })
}

func commitAuthorityMutation(commit func(func() error) error, mutate func() error) error {
	if commit != nil {
		return commit(mutate)
	}
	return mutate()
}

func (r *AuthorityResolver) ensureAuthorityDirectory() error {
	if r.dirReady.Load() {
		return nil
	}
	// Existence is not proof that the directory's parent entry is durable.
	if err := r.root.MkdirAll(authorityRouteDir, authorityDirMode); err != nil {
		return err
	}
	if err := syncStoreDirectory(r.root, "."); err != nil {
		return err
	}
	r.dirReady.Store(true)
	return nil
}

func (r *AuthorityResolver) removeAuthorityStageLocked(route *authorityRoute, temp string) error {
	err := r.root.Remove(temp)
	if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	route.abandonedStage = err != nil
	return err
}

func (r *AuthorityResolver) writeAuthorityRoute(route *authorityRoute, path string, data []byte, commit func(func() error) error) (retErr error) {
	temp := path + ".tmp"
	flags := os.O_CREATE | os.O_EXCL | os.O_WRONLY
	file, err := r.root.OpenFile(temp, flags, authorityFileMode)
	if errors.Is(err, fs.ErrExist) {
		// The route lock excludes live writers; a failed attempt may have
		// left this stage behind if its cleanup could not remove it.
		if err = r.removeAuthorityStageLocked(route, temp); err != nil {
			return err
		}
		file, err = r.root.OpenFile(temp, flags, authorityFileMode)
	}
	if err != nil {
		return err
	}
	defer func() {
		if retErr != nil {
			retErr = errors.Join(retErr, r.removeAuthorityStageLocked(route, temp))
		} else {
			route.abandonedStage = false
		}
	}()
	_, err = file.Write(data)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return commitAuthorityMutation(commit, func() error { return r.root.Rename(temp, path) })
}
