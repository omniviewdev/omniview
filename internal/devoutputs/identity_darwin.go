package devoutputs

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"sync"
	"syscall"
	"unsafe"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

const journalVersion = 2

// Device numbers are mount-local. Only use them to find an open volume
// capability, never in the persistent ID. Overlapping readers can share a
// pin; the last observation closes all pins. A forced unmount invalidates the
// open descriptor; never reuse a device number without checking the pin.
type volumePin struct {
	fd     int
	prefix string
}

var volumes struct { //nolint:gochecknoglobals // Overlapping observations share locked descriptor pins until the last reader exits.
	sync.RWMutex
	readers int
	pins    map[int32]volumePin
}

func observeVolumes() func() {
	volumes.Lock()
	volumes.readers++
	volumes.Unlock()
	return func() {
		volumes.Lock()
		defer volumes.Unlock()
		volumes.readers--
		if volumes.readers == 0 {
			for _, pin := range volumes.pins {
				unix.Close(pin.fd)
			}
			clear(volumes.pins)
		}
	}
}

func directoryIdentity(path string) (string, error) {
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		return "", &os.PathError{Op: "lstat", Path: path, Err: err}
	}
	return darwinDirectoryIdentity(path, -1, &stat)
}

func directoryHandleIdentity(file *os.File) (string, error) {
	defer runtime.KeepAlive(file)
	fd := int(file.Fd())
	var stat unix.Stat_t
	if err := unix.Fstat(fd, &stat); err != nil {
		return "", err
	}
	return darwinDirectoryIdentity(file.Name(), fd, &stat)
}

func darwinDirectoryIdentity(path string, fd int, stat *unix.Stat_t) (string, error) {
	if stat.Mode&unix.S_IFMT != unix.S_IFDIR || stat.Ino == 0 {
		return "", fmt.Errorf("output boundary is not an identifiable directory: %q", path)
	}
	volumes.RLock()
	pin, ok := volumes.pins[stat.Dev]
	if ok {
		var root unix.Stat_t
		ok = unix.Fstat(pin.fd, &root) == nil && root.Dev == stat.Dev
	}
	volumes.RUnlock()
	if !ok {
		var err error
		pin, err = pinDirectoryVolume(path, fd, stat)
		if err != nil {
			return "", err
		}
	}
	return pin.prefix + strconv.FormatUint(stat.Ino, 10), nil
}

func pinDirectoryVolume(path string, fd int, stat *unix.Stat_t) (volumePin, error) {
	if fd == -1 {
		var err error
		fd, err = unix.Open(path, unix.O_EVTONLY|unix.O_DIRECTORY|unix.O_CLOEXEC|unix.O_NOFOLLOW, 0)
		if err != nil {
			return volumePin{}, &os.PathError{Op: "open", Path: path, Err: err}
		}
		defer unix.Close(fd)
		var held unix.Stat_t
		if err = unix.Fstat(fd, &held); err != nil || held.Dev != stat.Dev || held.Ino != stat.Ino {
			return volumePin{}, fmt.Errorf("output directory changed during volume lookup: %q", path)
		}
	}
	pin, err := pinVolume(fd, stat.Dev)
	if err != nil {
		return volumePin{}, fmt.Errorf("cannot verify durable output volume for %q: %w", path, err)
	}
	return pin, nil
}

func pinVolume(fd int, device int32) (volumePin, error) {
	var fs unix.Statfs_t
	if err := unix.Fstatfs(fd, &fs); err != nil {
		return volumePin{}, err
	}
	root, err := unix.Open(unix.ByteSliceToString(fs.Mntonname[:]), unix.O_RDONLY|unix.O_DIRECTORY|unix.O_NOFOLLOW|unix.O_CLOEXEC, 0)
	if err != nil {
		return volumePin{}, err
	}
	var mounted unix.Stat_t
	if err = unix.Fstat(root, &mounted); err != nil || mounted.Dev != device {
		unix.Close(root)
		return volumePin{}, errors.New("volume mount point changed")
	}
	id, err := persistentVolumeUUID(root)
	if err != nil {
		unix.Close(root)
		return volumePin{}, err
	}
	pin := volumePin{fd: root, prefix: "darwin:" + id.String() + ":"}
	volumes.Lock()
	defer volumes.Unlock()
	if volumes.readers == 0 {
		unix.Close(root)
	} else {
		if volumes.pins == nil {
			volumes.pins = make(map[int32]volumePin)
		}
		if old, exists := volumes.pins[device]; exists {
			unix.Close(old.fd)
		}
		volumes.pins[device] = pin
	}
	return pin, nil
}

// Darwin packs getattrlist attributes in bitmap order on 4-byte boundaries.
type volumeAttributes struct {
	Length              uint32
	Capabilities, Valid [4]uint32
	UUID                uuid.UUID
}

// Request volume attributes only on the verified root descriptor. x/sys has
// the Darwin ABI constants but no fgetattrlist wrapper.
func persistentVolumeUUID(root int) (uuid.UUID, error) {
	var attrs unix.Attrlist
	attrs.Bitmapcount = unix.ATTR_BIT_MAP_COUNT
	attrs.Volattr = unix.ATTR_VOL_INFO | unix.ATTR_VOL_CAPABILITIES | unix.ATTR_VOL_UUID
	var result volumeAttributes
	//nolint:staticcheck // No libSystem wrapper exposes descriptor-based fgetattrlist in x/sys.
	_, _, errno := syscall.Syscall6(unix.SYS_FGETATTRLIST, uintptr(root), uintptr(unsafe.Pointer(&attrs)), uintptr(unsafe.Pointer(&result)), unsafe.Sizeof(result), 0, 0)
	if errno != 0 {
		return uuid.Nil, errno
	}
	return result.persistentUUID()
}

func (result volumeAttributes) persistentUUID() (uuid.UUID, error) {
	const persistentObjectIDs = 1 // VOL_CAP_FMT_PERSISTENTOBJECTIDS, sys/attr.h
	if uintptr(result.Length) != unsafe.Sizeof(result) || result.Valid[0]&result.Capabilities[0]&persistentObjectIDs == 0 || result.UUID == uuid.Nil {
		return uuid.Nil, errors.New("filesystem lacks a volume UUID or persistent object IDs")
	}
	return result.UUID, nil
}
