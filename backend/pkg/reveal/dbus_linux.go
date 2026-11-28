//go:build linux

package reveal

import (
	"context"
	"os"
	"path/filepath"

	"github.com/godbus/dbus/v5"
)

const (
	fileManagerName   = "org.freedesktop.FileManager1"
	fileManagerObject = "/org/freedesktop/FileManager1"
)

// showItemsOverDBus asks the file manager of the user's session to show the items: `org.freedesktop.FileManager1.ShowItems(as uris, s startupId)`. The deadline starts before the
// dial and covers it, the authentication, the greeting and the call (the connection is closed when the context ends, which ends a read that waits), so a bus that never answers costs
// dbusDeadline and a goroutine for that long, and nothing after. With no session bus the answer is errNoFileManager, and nothing is started: godbus's own session bus would run
// dbus-launch and set DBUS_SESSION_BUS_ADDRESS for the whole process, which the shells the host starts would inherit. A call that ran out of time is errTimeout (classifyDBusError);
// any other failure is the failure it is.
func showItemsOverDBus(uris []string) error {
	address := sessionBusAddress()
	if address == "" {
		return errNoFileManager
	}
	ctx, cancel := context.WithTimeout(context.Background(), dbusDeadline)
	defer cancel()
	conn, err := dbus.Dial(address, dbus.WithContext(ctx))
	if err != nil {
		return errNoFileManager
	}
	defer func() { _ = conn.Close() }()
	if err = conn.Auth(nil); err != nil {
		return afterHandshake(ctx, err)
	}
	if err = conn.Hello(); err != nil {
		return afterHandshake(ctx, err)
	}
	call := conn.Object(fileManagerName, fileManagerObject).CallWithContext(ctx, fileManagerName+".ShowItems", 0, uris, "")
	if call.Err == nil {
		return nil
	}
	return classifyDBusError(call.Err)
}

// afterHandshake is the answer for an error of the authentication or the greeting: a timeout when the deadline passed (the connection was closed under the read), else the error.
func afterHandshake(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return errTimeout
	}
	return classifyDBusError(err)
}

// sessionBusAddress is the address of the user's session bus: DBUS_SESSION_BUS_ADDRESS, else the bus socket of the runtime directory (`$XDG_RUNTIME_DIR/bus`), else none. It
// sets nothing in the environment, and never asks for a bus to be started.
func sessionBusAddress() string {
	if address := os.Getenv("DBUS_SESSION_BUS_ADDRESS"); address != "" && address != "autolaunch:" {
		return address
	}
	if dir := os.Getenv("XDG_RUNTIME_DIR"); dir != "" {
		socket := filepath.Join(dir, "bus")
		info, err := os.Stat(socket) //nolint:gosec // the runtime directory is the user's own; the path is only stat-ed, and dialled as a socket by godbus
		if err == nil && info.Mode()&os.ModeSocket != 0 {
			return "unix:path=" + dbus.EscapeBusAddressValue(socket)
		}
	}
	return ""
}
