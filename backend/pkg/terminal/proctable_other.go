//go:build !windows && !linux && !darwin

package terminal

import "os"

// listingSupported: see lineage.listing.
const listingSupported = false

// sessionKeyIsStable: see lineage.stableSession.
const sessionKeyIsStable = false

// processTable is not available on a platform where the host has no cheap way to list processes: the ladder then signals the shell
// and the foreground group, as it did before.
func processTable() ([]procInfo, bool) { return nil, false }

func processStart(int) (uint64, bool) { return 0, false }

func ptyHolders(*os.File) ([]int, uint64) { return nil, 0 }
