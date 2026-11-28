//go:build linux

package reveal

import (
	"errors"
	"strings"

	"github.com/godbus/dbus/v5"
)

const (
	fileManagerName   = "org.freedesktop.FileManager1"
	fileManagerObject = "/org/freedesktop/FileManager1"
)

// showItemsOverDBus asks the file manager of the user's session to show the items: `org.freedesktop.FileManager1.ShowItems(as uris, s startupId)`. A session with no bus, or no
// file manager that owns or can be started for the name, is errNoFileManager; any other failure is the failure it is.
func showItemsOverDBus(uris []string) error {
	conn, err := dbus.ConnectSessionBus()
	if err != nil {
		return errNoFileManager
	}
	defer func() { _ = conn.Close() }()
	call := conn.Object(fileManagerName, fileManagerObject).Call(fileManagerName+".ShowItems", 0, uris, "")
	if call.Err == nil {
		return nil
	}
	var dbusErr dbus.Error
	if errors.As(call.Err, &dbusErr) && (strings.HasSuffix(dbusErr.Name, ".ServiceUnknown") || strings.HasSuffix(dbusErr.Name, ".NameHasNoOwner") || strings.HasSuffix(dbusErr.Name, ".NoReply")) {
		return errNoFileManager
	}
	return call.Err
}
