//go:build linux

package reveal

import (
	"context"

	"github.com/godbus/dbus/v5"
)

const (
	fileManagerName   = "org.freedesktop.FileManager1"
	fileManagerObject = "/org/freedesktop/FileManager1"
)

// showItemsOverDBus asks the file manager of the user's session to show the items: `org.freedesktop.FileManager1.ShowItems(as uris, s startupId)`, waiting dbusDeadline at
// most. A session with no bus is errNoFileManager, as a bus with no such name is (classifyDBusError); a call that ran out of time is errTimeout; any other failure is the failure it is.
func showItemsOverDBus(uris []string) error {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return errNoFileManager
	}
	defer func() { _ = conn.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), dbusDeadline)
	defer cancel()
	call := conn.Object(fileManagerName, fileManagerObject).CallWithContext(ctx, fileManagerName+".ShowItems", 0, uris, "")
	if call.Err == nil {
		return nil
	}
	return classifyDBusError(call.Err)
}

// sessionBusAddress is a stub.
func sessionBusAddress() string { return "" }
