package devoutputs

import (
	"bytes"
	"compress/flate"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"path/filepath"
	"sync/atomic"

	"github.com/omniviewdev/omniview/internal/devsession"
)

// Keep every recovery point in one atomic file. Older readers must reject a
// packed journal, never interpret the missing Expected map as an empty store.
// Layout: magic | SHA256(length + payload + state) | uint64 LE compressed
// length | DEFLATE aggregate Expected | ordinary journal JSON without that map.
const (
	journalMagic     = "OVJ\x01"
	packThreshold    = 1024
	maxSnapshotBytes = 256 << 20
)

var errPackedJournal = errors.New("invalid packed repository output journal")

// Only the immutable encoding is shared. Match the actual bytes on every read
// and every map entry on write. Never cache filesystem observations, identity
// checks, mutable writer state, or a caller's map. One slot bounds retention.
type packedSnapshot struct {
	data   []byte
	values snapshot
	// Aggregate modules always use the same tree/link path rules. Only this
	// exact decoded map can reuse the result; scope checks still run per read.
	pathErr error
}

var recentSnapshot atomic.Pointer[packedSnapshot] //nolint:gochecknoglobals // One immutable encoding shared across independent locked journal reads.

func aggregateKey(root string) string {
	return filepath.Join(root, "node_modules") + "|" + string(modules)
}

func packSnapshot(values snapshot) (*packedSnapshot, error) {
	if cached := recentSnapshot.Load(); cached != nil && maps.Equal(cached.values, values) {
		return cached, nil
	}
	raw, err := json.Marshal(values)
	if err != nil || len(raw) > maxSnapshotBytes {
		return nil, err // Oversized snapshots retain the plain format.
	}
	var buf bytes.Buffer
	writer, err := flate.NewWriter(&buf, flate.BestSpeed)
	if err != nil {
		return nil, err
	}
	if _, err = writer.Write(raw); err != nil {
		return nil, err
	}
	if err = writer.Close(); err != nil {
		return nil, err
	}
	// Decode the persisted representation even on first use: JSON may have
	// normalized invalid UTF-8. A warm reader must agree with a fresh process.
	return rememberSnapshot(buf.Bytes(), raw)
}

func rememberSnapshot(data, raw []byte) (*packedSnapshot, error) {
	var values snapshot
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, err
	}
	if len(values) < packThreshold {
		return nil, errPackedJournal
	}
	packed := &packedSnapshot{
		data:    data,
		values:  values,
		pathErr: validateSnapshotPaths(specification{Kind: modules, Mode: treeMode, Consumer: "", Target: "", Repository: "", Relative: ""}, values),
	}
	recentSnapshot.Store(packed)
	return packed, nil
}

func unpackSnapshot(data []byte) (*packedSnapshot, error) {
	if cached := recentSnapshot.Load(); cached != nil && bytes.Equal(data, cached.data) {
		return cached, nil
	}
	source := bytes.NewReader(data)
	reader := flate.NewReader(source)
	defer reader.Close()
	raw, err := io.ReadAll(io.LimitReader(reader, maxSnapshotBytes+1))
	if err != nil || len(raw) > maxSnapshotBytes || source.Len() != 0 {
		return nil, errPackedJournal
	}
	return rememberSnapshot(bytes.Clone(data), raw)
}

func save(s scope, j *journal) error {
	key := aggregateKey(s.workspace.Root)
	entry := j.Entries[key]
	if entry == nil || len(entry.Expected) < packThreshold {
		return devsession.WritePrivateJSON(s.path, j)
	}
	packed, err := packSnapshot(entry.Expected)
	if err != nil {
		return err
	}
	if packed == nil {
		return devsession.WritePrivateJSON(s.path, j)
	}
	state, aggregate := *j, *entry
	// The stripped JSON alone must not authorize an empty dependency tree.
	state.Version = -j.Version
	aggregate.Expected = nil
	state.Entries = maps.Clone(j.Entries)
	state.Entries[key] = &aggregate
	body, err := json.Marshal(&state)
	if err != nil {
		return err
	}
	const prefix = len(journalMagic) + sha256.Size
	raw := make([]byte, prefix, prefix+8+len(packed.data)+len(body))
	copy(raw, journalMagic)
	raw = binary.LittleEndian.AppendUint64(raw, uint64(len(packed.data)))
	raw = append(raw, packed.data...)
	raw = append(raw, body...)
	sum := sha256.Sum256(raw[prefix:])
	copy(raw[len(journalMagic):], sum[:])
	return devsession.WritePrivateFile(s.path, raw)
}

func unmarshalJournal(raw []byte, j *journal) error {
	if !bytes.HasPrefix(raw, []byte(journalMagic)) {
		return json.Unmarshal(raw, j)
	}
	const prefix = len(journalMagic) + sha256.Size
	if len(raw) < prefix+8 {
		return errPackedJournal
	}
	sum := sha256.Sum256(raw[prefix:])
	if !bytes.Equal(raw[len(journalMagic):prefix], sum[:]) {
		return errPackedJournal
	}
	n := binary.LittleEndian.Uint64(raw[prefix:])
	payload := raw[prefix+8:]
	if n >= uint64(len(payload)) {
		return errPackedJournal
	}
	if err := json.Unmarshal(payload[n:], j); err != nil {
		return err
	}
	if j.Version != -journalVersion {
		return errPackedJournal
	}
	j.Version = journalVersion
	entry := j.Entries[aggregateKey(j.Root)]
	if entry == nil || entry.Expected != nil || entry.Spec.Kind != modules || entry.Spec.Consumer != j.Root || entry.Spec.Mode != treeMode {
		return errPackedJournal
	}
	packed, err := unpackSnapshot(payload[:n])
	if err != nil {
		return err
	}
	if packed.pathErr != nil {
		return packed.pathErr
	}
	entry.Expected = maps.Clone(packed.values)
	return nil
}
