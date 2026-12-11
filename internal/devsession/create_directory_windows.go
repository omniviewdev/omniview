package devsession

import (
	"os"
	"runtime"
	"unsafe"

	"golang.org/x/sys/windows"
)

func createPrivateDirectoryAt(parent *os.File, name string) (*os.File, error) {
	return createPrivateObjectAt(parent, name, true)
}

func createPrivateFileAt(parent *os.File, name string) (*os.File, error) {
	return createPrivateObjectAt(parent, name, false)
}

func createPrivateObjectAt(parent *os.File, name string, directory bool) (*os.File, error) {
	_, sd, err := privateSecurityDescriptor(directory)
	if err != nil {
		return nil, err
	}
	objectName, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return nil, err
	}
	attributes := windows.OBJECT_ATTRIBUTES{
		RootDirectory: windows.Handle(parent.Fd()), ObjectName: objectName,
		Attributes: windows.OBJ_CASE_INSENSITIVE | windows.OBJ_DONT_REPARSE, SecurityDescriptor: sd,
	}
	attributes.Length = uint32(unsafe.Sizeof(attributes))
	access := uint32(windows.GENERIC_READ | windows.GENERIC_WRITE | windows.SYNCHRONIZE)
	createFlags := uint32(windows.FILE_NON_DIRECTORY_FILE | windows.FILE_SYNCHRONOUS_IO_NONALERT)
	op := "open"
	if directory {
		access = windows.FILE_READ_ATTRIBUTES | windows.SYNCHRONIZE
		createFlags = windows.FILE_DIRECTORY_FILE | windows.FILE_SYNCHRONOUS_IO_NONALERT
		op = "mkdir"
	}
	var child windows.Handle
	var ioStatus windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&child, access, &attributes, &ioStatus, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, windows.FILE_CREATE,
		createFlags|windows.FILE_OPEN_REPARSE_POINT, 0, 0)
	runtime.KeepAlive(parent)
	runtime.KeepAlive(sd)
	if status, ok := err.(windows.NTStatus); ok {
		err = status.Errno()
	}
	if err != nil {
		return nil, &os.PathError{Op: op, Path: name, Err: err}
	}
	return os.NewFile(uintptr(child), name), nil
}
