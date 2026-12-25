//go:build !windows && !linux && !darwin

package terminal

import "os"

// listingSupported: see lineage.listing.
const listingSupported = false

// processTable is not available on a platform where the host has no cheap way to list processes: the ladder then signals the shell
// and the foreground group, as it did before.
// exited says that a process is one that has exited and is only waiting to be reaped: no row says so here.
func exited(byte) bool { return false }

func processTable() ([]procInfo, bool) { return nil, false }

func processStart(int) (uint64, bool) { return 0, false }

func ptyHolders(*os.File) ([]int, uint64) { return nil, 0 }

// treeRows: the system is not asked for a shell's descendants alone here, and a scan reads the whole table (see lineage.tree).
func treeRows(int, []int) ([]procInfo, bool) { return nil, false }

// sessionPids: no process can be listed here (see lineage.listing).
func sessionPids(uint64) ([]int, bool) { return nil, true }

// runningStart: see processStart.
func runningStart(int) (uint64, bool) { return 0, false }

// stampNow: see processStart.
func stampNow() uint64 { return 0 }
