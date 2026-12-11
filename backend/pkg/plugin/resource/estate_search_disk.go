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

// EstateSearchOptions bounds the instance's disk index and decoded-row cache.
// Zero disk bytes selects the default. Zero cache bytes disables the cache.
type EstateSearchOptions struct {
	MaxDiskBytes  int64
	MaxCacheBytes int64
}

// ConfigureEstateSearch takes ownership of the new, private file, even on
// error. Call at startup before configuring acquisition or serving search.
func (c *controller) ConfigureEstateSearch(file *os.File, opts EstateSearchOptions) error {
	maxBytes := opts.MaxDiskBytes
	if maxBytes == 0 {
		maxBytes = DefaultEstateDiskBytes
	}
	disk, err := namesearch.OpenDiskStore(file, min(MaxEstateDiskBytes, max(MinEstateDiskBytes, maxBytes)))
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
	st.mu.Unlock()
	if disk == nil {
		return nil
	}
	return disk.Close()
}
