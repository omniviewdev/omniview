package namesearch

import (
	"bytes"
	"context"
	"encoding/binary"
	"math"
	"math/bits"
	"sort"
)

const (
	diskCompactBlockShift = 11
	diskCompactSlots      = 1 << diskCompactBlockShift
	diskCompactSlotMask   = diskCompactSlots - 1
	diskCompactSlotBytes  = 2
	diskCompactWordBits   = 64
	diskCompactWordBytes  = diskCompactWordBits / diskBitsPerByte
	diskCompactWords      = diskCompactSlots / diskCompactWordBits
	diskCompactValueBytes = diskCompactWords * diskCompactWordBytes

	diskCompactShortBlockBytes = 2
	diskCompactLongBlockBytes  = diskCompactShortBlockBytes + diskRowKeyBytes
	diskCompactScratch         = 32
	// Packed grams use 63 bits at most. The high bit selects an interned text key.
	diskCompactText = 1 << 63

	diskCompactRetainedEdits = 16 * 1024
	diskCompactRetainedKeys  = 2048
	diskCompactInitialSlab   = 4 << 10
	diskCompactValueSlab     = 128 << 10
)

type diskCompactBlock struct {
	group uint64
	block uint64
}

type diskCompactEdit struct {
	next uint32
	slot uint16
	add  bool
}

// The store lends this scratch to one writer at a time. Borrowed group bytes
// are interned before the row plan reuses them. The posting work cap bounds
// staging; reset drops oversized buffers and retains no text after a flush.
type diskCompactBatch struct {
	heads   map[diskCompactBlock]uint32
	edits   []diskCompactEdit
	textIDs map[string]uint64
	texts   []string
	values  []byte // Published slices stay valid until the write transaction ends.
}

func (b *diskCompactBatch) valueScratch() []byte {
	if cap(b.values)-len(b.values) < diskCompactValueBytes {
		const growthFactor = 2
		capacity := min(diskCompactValueSlab, max(diskCompactInitialSlab, growthFactor*cap(b.values)))
		b.values = make([]byte, 0, capacity)
	}
	return b.values[len(b.values):]
}

func (b *diskCompactBatch) reset() {
	if len(b.heads) > diskCompactRetainedKeys {
		b.heads = nil
	} else {
		clear(b.heads)
	}
	if len(b.texts) > diskCompactRetainedKeys {
		b.textIDs, b.texts = nil, nil
	} else {
		clear(b.textIDs)
		clear(b.texts)
		b.texts = b.texts[:0]
	}
	if cap(b.edits) > diskCompactRetainedEdits {
		b.edits = nil
	} else {
		b.edits = b.edits[:0]
	}
}

func (b *diskCompactBatch) intern(text []byte) uint64 {
	if id, ok := b.textIDs[string(text)]; ok {
		return id
	}
	if b.textIDs == nil {
		b.textIDs = make(map[string]uint64)
	}
	key := string(text)
	id := diskCompactText | uint64(len(b.texts))
	b.textIDs[key] = id
	b.texts = append(b.texts, key)
	return id
}

func (b *diskCompactBatch) change(block diskCompactBlock, edit diskCompactEdit) {
	if b.heads == nil {
		b.heads = make(map[diskCompactBlock]uint32)
	}
	edit.next = b.heads[block]
	b.edits = append(b.edits, edit)
	b.heads[block] = uint32(len(b.edits)) //nolint:gosec // Bounded by the posting work and cleanup row limits.
}

func (w *diskWriter) changeCompact(row uint64, text []byte, gram uint64, add bool) error {
	block := row >> diskCompactBlockShift
	edit := diskCompactEdit{next: 0, slot: uint16(row & diskCompactSlotMask), add: add}
	if w.compact != nil {
		group := gram
		if text != nil {
			group = w.compact.intern(text)
		}
		w.compact.change(diskCompactBlock{group: group, block: block}, edit)
		return nil
	}
	var scratch [diskCompactScratch]byte
	key := appendDiskCompactKey(scratch[:0], text, gram, block)
	return w.applyCompact(key, []diskCompactEdit{edit}, 1)
}

func (w *diskWriter) flushCompact(ctx context.Context) error {
	if w.compact == nil {
		return nil
	}
	batch := w.compact
	defer batch.reset()
	var scratch [diskCompactScratch]byte
	for key, head := range batch.heads {
		if err := ctx.Err(); err != nil {
			return err
		}
		prefix := scratch[:0]
		if key.group&diskCompactText != 0 {
			prefix = append(prefix, batch.texts[key.group&^diskCompactText]...)
		} else {
			prefix = appendDiskGramKey(prefix, key.group)
		}
		if err := w.applyCompact(appendDiskCompactBlock(prefix, key.block), batch.edits, head); err != nil {
			return err
		}
	}
	return nil
}

func (w *diskWriter) applyCompact(key []byte, edits []diskCompactEdit, head uint32) error {
	cursor := w.postingsCursor()
	var previousRaw diskCompactValue
	if found, value := cursor.Seek(key); bytes.Equal(found, key) {
		previousRaw = value
	}
	var next, seen [diskCompactWords]uint64
	if !previousRaw.decode(&next) {
		return errDiskSchema
	}
	// Edits run newest first. Multiple changes to a slot need one bit write.
	for head != 0 {
		edit := edits[head-1]
		head = edit.next
		i, bit := edit.slot/diskCompactWordBits, uint64(1)<<(edit.slot%diskCompactWordBits)
		if seen[i]&bit != 0 {
			continue
		}
		seen[i] |= bit
		if edit.add {
			next[i] |= bit
		} else {
			next[i] &^= bit
		}
	}
	var scratch [diskCompactValueBytes]byte
	dst := scratch[:0]
	batch := w.compact
	if batch != nil {
		dst = batch.valueScratch()
	}
	nextRaw := encodeDiskCompact(dst, &next)
	if bytes.Equal(previousRaw, nextRaw) {
		return nil
	}
	w.chargeCompactEntry(len(key), len(previousRaw), len(nextRaw))
	if len(nextRaw) == 0 {
		return cursor.Delete()
	}
	// bbolt borrows the value until commit, but clones the key.
	if batch != nil {
		start := len(batch.values)
		batch.values = batch.values[:start+len(nextRaw)]
		return w.postings.Put(key, batch.values[start:])
	}
	return w.postings.Put(key, bytes.Clone(nextRaw))
}

func appendDiskCompactKey(dst, text []byte, gram, block uint64) []byte {
	if text == nil {
		dst = appendDiskGramKey(dst, gram)
	} else {
		dst = append(dst, text...)
	}
	return appendDiskCompactBlock(dst, block)
}

// Small block ordinals save six bytes per key. The escape preserves byte
// order for any row ID, even after a long session of churn.
func appendDiskCompactBlock(dst []byte, block uint64) []byte {
	if block < math.MaxUint16 {
		return binary.BigEndian.AppendUint16(dst, uint16(block))
	}
	return binary.BigEndian.AppendUint64(binary.BigEndian.AppendUint16(dst, math.MaxUint16), block)
}

func readDiskCompactBlock(suffix []byte) (uint64, bool) {
	switch len(suffix) {
	case diskCompactShortBlockBytes:
		block := binary.BigEndian.Uint16(suffix)
		return uint64(block), block != math.MaxUint16
	case diskCompactLongBlockBytes:
		block := binary.BigEndian.Uint64(suffix[diskCompactShortBlockBytes:])
		return block, binary.BigEndian.Uint16(suffix) == math.MaxUint16 &&
			block >= math.MaxUint16 && block <= math.MaxUint64>>diskCompactBlockShift
	default:
		return 0, false
	}
}

// Sparse blocks hold ordered uint16 slots. At equal size, a dense bitmap
// wins for direct membership tests. Length distinguishes the layouts.
type diskCompactValue []byte

func (v diskCompactValue) valid() bool {
	return len(v) <= diskCompactValueBytes && len(v)%diskCompactSlotBytes == 0
}

func (v diskCompactValue) decode(words *[diskCompactWords]uint64) bool {
	if !v.valid() {
		return false
	}
	if len(v) == diskCompactValueBytes {
		for i := range words {
			words[i] = binary.LittleEndian.Uint64(v[i*diskCompactWordBytes:])
		}
		return true
	}
	return v.visitSlots(func(slot uint64) bool {
		if slot >= diskCompactSlots {
			return false
		}
		words[slot/diskCompactWordBits] |= uint64(1) << (slot % diskCompactWordBits)
		return true
	})
}

func encodeDiskCompact(dst []byte, words *[diskCompactWords]uint64) []byte {
	count := 0
	for _, word := range words {
		count += bits.OnesCount64(word)
	}
	if count*diskCompactSlotBytes >= diskCompactValueBytes {
		for _, word := range words {
			dst = binary.LittleEndian.AppendUint64(dst, word)
		}
		return dst
	}
	for i, word := range words {
		for ; word != 0; word &= word - 1 {
			slot := i*diskCompactWordBits + bits.TrailingZeros64(word)
			dst = binary.BigEndian.AppendUint16(dst, uint16(slot)) //nolint:gosec // At most diskCompactSlots-1.
		}
	}
	return dst
}

func (v diskCompactValue) count() int {
	if len(v) != diskCompactValueBytes {
		return len(v) / diskCompactSlotBytes
	}
	count := 0
	for i := range diskCompactWords {
		count += bits.OnesCount64(binary.LittleEndian.Uint64(v[i*diskCompactWordBytes:]))
	}
	return count
}

func (v diskCompactValue) contains(row uint64) bool {
	slot := uint16(row & diskCompactSlotMask)
	if len(v) == diskCompactValueBytes {
		return v[slot/diskBitsPerByte]&(1<<(slot%diskBitsPerByte)) != 0
	}
	n := len(v) / diskCompactSlotBytes
	i := sort.Search(n, func(i int) bool {
		return binary.BigEndian.Uint16(v[i*diskCompactSlotBytes:]) >= slot
	})
	return i < n && binary.BigEndian.Uint16(v[i*diskCompactSlotBytes:]) == slot
}

func (v diskCompactValue) visitSlots(visit func(uint64) bool) bool {
	if len(v) != diskCompactValueBytes {
		for i := 0; i < len(v); i += diskCompactSlotBytes {
			if !visit(uint64(binary.BigEndian.Uint16(v[i:]))) {
				return false
			}
		}
		return true
	}
	for i := range diskCompactWords {
		for word := binary.LittleEndian.Uint64(v[i*diskCompactWordBytes:]); word != 0; word &= word - 1 {
			if !visit(uint64(i*diskCompactWordBits + bits.TrailingZeros64(word))) { //nolint:gosec // Non-negative word and bit indexes.
				return false
			}
		}
	}
	return true
}
