package reveal

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/godbus/dbus/v5"
)

// dbusDeadline is how long the call waits for the file manager: a hung one holds nothing for longer, and a call that ran out of time is not tried again elsewhere.
const dbusDeadline = 800 * time.Millisecond

// classifyDBusError says what an error of the ShowItems call means. Only a bus with no such name (`ServiceUnknown`: no file manager is running or can be started) is
// errNoFileManager, for which xdg-open on the parent directory is tried. A call that ran out of time (the deadline, or the bus's own `NoReply`) is errTimeout: the file
// manager may still be showing the file, and a second way to show it would show it twice. Any other failure is itself.
func classifyDBusError(err error) error {
	var named dbus.Error
	if errors.As(err, &named) {
		switch {
		case strings.HasSuffix(named.Name, ".ServiceUnknown"):
			return errNoFileManager
		case strings.HasSuffix(named.Name, ".NoReply"):
			return errTimeout
		}
		return err
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return errTimeout
	}
	return err
}
