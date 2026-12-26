package atscreen

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

// sessionInfo is the start of WTSINFOEXW. Its data holds 64-bit values, so it begins at 8.
type sessionInfo struct {
	level, _     uint32
	id           uint32
	state, flags int32
}

const (
	sessionInfoEx  = 25
	currentSession = 0xFFFFFFFF
	stateActive    = 0
	flagLocked     = 0
)

//nolint:gochecknoglobals // Procedures of the system.
var (
	wtsapi     = windows.NewLazySystemDLL("wtsapi32.dll")
	query      = wtsapi.NewProc("WTSQuerySessionInformationW")
	freeMemory = wtsapi.NewProc("WTSFreeMemory")
)

func here() bool {
	var info *sessionInfo
	var size uint32
	done, _, _ := query.Call(0, currentSession, sessionInfoEx, uintptr(unsafe.Pointer(&info)), uintptr(unsafe.Pointer(&size)))
	if done == 0 || info == nil {
		return true
	}
	defer func() { _, _, _ = freeMemory.Call(uintptr(unsafe.Pointer(info))) }()
	if size < uint32(unsafe.Sizeof(*info)) || info.level != 1 {
		return true
	}
	return info.state == stateActive && info.flags != flagLocked
}
