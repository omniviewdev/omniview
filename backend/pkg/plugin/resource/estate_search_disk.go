package resource

import (
	"errors"
	"os"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/resource/namesearch"
)

const (
	DefaultEstateDiskBytes  = 512 << 20
	MinEstateDiskBytes      = namesearch.MinDiskBytes
	MaxEstateDiskBytes      = namesearch.MaxDiskBytes
	DefaultEstateCacheBytes = 8 << 20
	MaxEstateCacheBytes     = namesearch.MaxDiskRowCacheBytes
)

// EstateSearchOptions bounds the physical index, per-owner logical retention,
// and decoded-row cache. Zero uses defaults for disk and owner bytes, and
// disables the decoded-row cache.
type EstateSearchOptions struct {
	MaxDiskBytes  int64
	MaxOwnerBytes int64
	MaxCacheBytes int64
}

// ConfigureEstateSearch takes ownership of the new, private file, even on
// error. Call at startup before configuring acquisition or serving search.
func (c *controller) ConfigureEstateSearch(file *os.File, opts EstateSearchOptions) error {
	maxBytes := opts.MaxDiskBytes
	if maxBytes == 0 {
		maxBytes = DefaultEstateDiskBytes
	}
	disk, err := namesearch.OpenDiskStore(file, namesearch.DiskConfig{
		MaxBytes:      min(MaxEstateDiskBytes, max(MinEstateDiskBytes, maxBytes)),
		MaxOwnerBytes: opts.MaxOwnerBytes,
	})
	if err != nil {
		return err
	}
	disk.SetRowCacheBytes(opts.MaxCacheBytes)
	st := &c.searchObservations
	st.mu.Lock()
	if st.inventory != nil {
		st.mu.Unlock()
		return errors.Join(errors.New("estate search is already configured"), disk.Close())
	}
	st.inventory = disk
	st.mu.Unlock()
	return nil
}

// CloseEstateSearch stops acquisition before closing the disk index. The host
// must close the index before removing its session files.
func (c *controller) CloseEstateSearch() error {
	c.estateInventory.Load().Close()
	st := &c.searchObservations
	st.mu.Lock()
	disk := st.inventory
	st.inventory = nil
	st.clearInventoryExpiriesLocked()
	st.mu.Unlock()
	if disk == nil {
		return nil
	}
	return disk.Close()
}
