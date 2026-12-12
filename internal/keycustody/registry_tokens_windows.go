//go:build !server

package keycustody

import (
	"context"
	"errors"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	credentialTypeGeneric         = 1
	credentialPersistLocalMachine = 2
)

type registryCredential struct {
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

type windowsRegistryTokens struct {
	readCredential   *windows.LazyProc
	writeCredential  *windows.LazyProc
	deleteCredential *windows.LazyProc
	freeCredential   *windows.LazyProc
}

// NewRegistryTokenStore uses the current user's Windows Credential Manager.
func NewRegistryTokenStore() RegistryTokenStore {
	advapi := windows.NewLazySystemDLL("advapi32.dll")
	return &windowsRegistryTokens{
		readCredential:   advapi.NewProc("CredReadW"),
		writeCredential:  advapi.NewProc("CredWriteW"),
		deleteCredential: advapi.NewProc("CredDeleteW"),
		freeCredential:   advapi.NewProc("CredFree"),
	}
}

func (*windowsRegistryTokens) Available() bool { return true }

func windowsRegistryAccount(account string) (*uint16, error) {
	return windows.UTF16PtrFromString(registryService + "/" + account)
}

func (k *windowsRegistryTokens) Get(ctx context.Context, account string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	name, err := windowsRegistryAccount(account)
	if err != nil {
		return "", ErrUnavailable
	}
	var credential *registryCredential
	ok, _, err := k.readCredential.Call(uintptr(unsafe.Pointer(name)), credentialTypeGeneric, 0, uintptr(unsafe.Pointer(&credential)))
	runtime.KeepAlive(name)
	if ok == 0 {
		if errors.Is(err, windows.ERROR_NOT_FOUND) {
			return "", ErrNoKey
		}
		return "", ErrUnavailable
	}
	defer func() {
		// CredFree returns void.
		_, _, _ = k.freeCredential.Call(uintptr(unsafe.Pointer(credential)))
	}()
	if credential.blob == nil || credential.size == 0 || credential.size > MaxRegistryTokenSize {
		return "", ErrDamaged
	}
	secret := unsafe.Slice(credential.blob, int(credential.size))
	defer clear(secret)
	return string(secret), nil
}

func (k *windowsRegistryTokens) Set(ctx context.Context, account, token string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	size := len(token)
	if size > MaxRegistryTokenSize {
		return ErrUnavailable
	}
	comment, err := windows.UTF16PtrFromString(registryLabel)
	if err != nil {
		return ErrUnavailable
	}
	name, err := windowsRegistryAccount(account)
	if err != nil {
		return ErrUnavailable
	}
	secret := []byte(token)
	defer clear(secret)
	var credential registryCredential
	credential.kind = credentialTypeGeneric
	credential.target = name
	credential.comment = comment
	credential.size = uint32(size)
	credential.blob = unsafe.SliceData(secret)
	credential.persist = credentialPersistLocalMachine
	ok, _, _ := k.writeCredential.Call(uintptr(unsafe.Pointer(&credential)), 0)
	runtime.KeepAlive(credential)
	if ok == 0 {
		return ErrUnavailable
	}
	return nil
}

func (k *windowsRegistryTokens) Delete(ctx context.Context, account string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	name, err := windowsRegistryAccount(account)
	if err != nil {
		return ErrUnavailable
	}
	ok, _, callErr := k.deleteCredential.Call(uintptr(unsafe.Pointer(name)), credentialTypeGeneric, 0)
	runtime.KeepAlive(name)
	if ok == 0 && !errors.Is(callErr, windows.ERROR_NOT_FOUND) {
		return ErrUnavailable
	}
	return nil
}
