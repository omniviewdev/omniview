//go:build !server

package keycustody

import (
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	credentialTypeGeneric         = 1
	credentialPersistLocalMachine = 2
)

// genericCredential is CREDENTIALW.
type genericCredential struct {
	flags    uint32
	kind     uint32
	target   *uint16
	comment  *uint16
	written  windows.Filetime
	size     uint32
	blob     *byte
	persist  uint32
	count    uint32
	attrs    uintptr
	alias    *uint16
	username *uint16
}

// advapi is Credential Manager through advapi32.dll. A credential persists on the machine for the user, and does not roam.
type advapi struct {
	read, write, remove, free *windows.LazyProc
}

func newAdvapi() advapi {
	dll := windows.NewLazySystemDLL("advapi32.dll")
	return advapi{
		read: dll.NewProc("CredReadW"), write: dll.NewProc("CredWriteW"), remove: dll.NewProc("CredDeleteW"),
		free: dll.NewProc("CredFree"),
	}
}

// ForProduction returns the key custody of a production instance on this platform: the Credential Manager of the user, when the
// marker is a production instance's. It does not touch Credential Manager: the first call that asks for a key does.
func ForProduction(marker ProductionMarker) Custody {
	custody, err := newKeystoreCustody(windowsKeystore, credentialManager{api: newAdvapi()}, marker, processGate)
	if err != nil {
		return Unavailable{}
	}
	return custody
}

// NewRegistryTokenStore uses the current user's Windows Credential Manager.
func NewRegistryTokenStore() RegistryTokenStore {
	return newRegistryTokens(windowsKeystore, credentialManager{api: newAdvapi()})
}

// statusOf is the Win32 error number of a call that failed.
func statusOf(err error) int32 {
	var errno windows.Errno
	if errors.As(err, &errno) && errno != 0 {
		return int32(errno)
	}
	return -2 // A failure that has no number is one that the custody does not tell apart.
}

// createMutex names the mutex that the processes of a logon session make keys under.
const createMutex = `Local\dev.omniview.credential-key.create`

// mutexWait is how long the mutex is waited for, in milliseconds. What it covers is two local calls: a process that holds it for
// longer is stuck, or is not Omniview.
const mutexWait = 10_000

func (advapi) exclusively(fn func() int32) int32 {
	name, err := windows.UTF16PtrFromString(createMutex)
	if err != nil {
		return statusOf(err)
	}
	// A mutex belongs to the thread that waited for it.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	// The handle comes with ERROR_ALREADY_EXISTS when another process made the mutex.
	mutex, err := windows.CreateMutex(nil, false, name)
	if mutex == 0 {
		return statusOf(err)
	}
	defer func() { _ = windows.CloseHandle(mutex) }()
	event, err := windows.WaitForSingleObject(mutex, mutexWait)
	if event != windows.WAIT_OBJECT_0 && event != windows.WAIT_ABANDONED {
		return statusOf(err)
	}
	defer func() { _ = windows.ReleaseMutex(mutex) }()
	return fn()
}

func (a advapi) readCredential(target string, buffer []byte) (int, int32) {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return 0, statusOf(err)
	}
	var credential *genericCredential
	ok, _, callErr := a.read.Call(uintptr(unsafe.Pointer(name)), credentialTypeGeneric, 0, uintptr(unsafe.Pointer(&credential)))
	runtime.KeepAlive(name)
	if ok == 0 {
		return 0, statusOf(callErr)
	}
	// CredFree returns void.
	defer func() { _, _, _ = a.free.Call(uintptr(unsafe.Pointer(credential))) }()
	if credential.blob == nil {
		return 0, winSuccess
	}
	blob := unsafe.Slice(credential.blob, int(credential.size))
	defer clear(blob)
	copy(buffer, blob)
	return len(blob), winSuccess
}

func (a advapi) writeCredential(target, comment string, blob []byte) int32 {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return statusOf(err)
	}
	note, err := windows.UTF16PtrFromString(comment)
	if err != nil {
		return statusOf(err)
	}
	var credential genericCredential
	credential.kind = credentialTypeGeneric
	credential.target = name
	credential.comment = note
	credential.size = uint32(len(blob)) //nolint:gosec // G115: at most maxCredentialBlobSize.
	credential.blob = unsafe.SliceData(blob)
	credential.persist = credentialPersistLocalMachine
	ok, _, callErr := a.write.Call(uintptr(unsafe.Pointer(&credential)), 0)
	runtime.KeepAlive(credential)
	if ok == 0 {
		return statusOf(callErr)
	}
	return winSuccess
}

func (a advapi) deleteCredential(target string) int32 {
	name, err := windows.UTF16PtrFromString(target)
	if err != nil {
		return statusOf(err)
	}
	ok, _, callErr := a.remove.Call(uintptr(unsafe.Pointer(name)), credentialTypeGeneric, 0)
	runtime.KeepAlive(name)
	if ok == 0 {
		return statusOf(callErr)
	}
	return winSuccess
}
