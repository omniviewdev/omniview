package namesearch

import (
	"encoding/binary"

	bolt "go.etcd.io/bbolt"
)

const (
	diskCompactSlotMask = (1 << diskGramBlockShift) - 1
	diskCompactScratch  = 32
)

type diskCompactBlock struct {
	group string
	block uint64
}

type diskCompactDelta struct {
	add, remove uint64
}

func (d *diskCompactDelta) change(slot uint64, add bool) {
	if add {
		d.add |= slot
		d.remove &^= slot
	} else {
		d.remove |= slot
		d.add &^= slot
	}
}

func (w *diskWriter) changeCompact(row uint64, group string, add bool) error {
	block, slot := row>>diskGramBlockShift, diskCompactSlot(row)
	if !w.batchCompact {
		var scratch [diskCompactScratch]byte
		var delta diskCompactDelta
		delta.change(slot, add)
		return applyDiskCompact(w.postings, diskGramBlockKey(scratch[:0], group, block), delta)
	}
	if w.compact == nil {
		w.compact = make(map[diskCompactBlock]diskCompactDelta)
	}
	key := diskCompactBlock{group: group, block: block}
	delta := w.compact[key]
	delta.change(slot, add)
	w.compact[key] = delta
	return nil
}

func (w *diskWriter) flushCompact() error {
	var scratch [diskCompactScratch]byte
	for key, delta := range w.compact {
		if err := applyDiskCompact(w.postings, diskGramBlockKey(scratch[:0], key.group, key.block), delta); err != nil {
			return err
		}
	}
	return nil
}

func applyDiskCompact(postings *bolt.Bucket, key []byte, delta diskCompactDelta) error {
	previous := diskCompactMask(postings.Get(key))
	next := (previous &^ delta.remove) | delta.add
	if next == previous {
		return nil
	}
	if next == 0 {
		return postings.Delete(key)
	}
	encoded := diskNumber(next)
	return postings.Put(key, encoded[:])
}

func diskCompactMask(raw []byte) uint64 {
	if len(raw) != diskRowKeyBytes {
		return 0
	}
	return binary.BigEndian.Uint64(raw)
}

func diskCompactSlot(row uint64) uint64 {
	return uint64(1) << (row & diskCompactSlotMask)
}

func visitDiskCompact(group, block, value []byte, yield func(group, suffix []byte, row uint64) bool) bool {
	base := binary.BigEndian.Uint64(block) << diskGramBlockShift
	for mask := diskCompactMask(value); mask != 0; mask &= mask - 1 {
		row := base + uint64(firstSlotOffset(mask))
		id := diskNumber(row)
		if !yield(group, id[:], row) {
			return false
		}
	}
	return true
}
