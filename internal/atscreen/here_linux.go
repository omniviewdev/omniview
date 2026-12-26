//go:build linux && !android

package atscreen

import (
	"context"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	login      = "org.freedesktop.login1"
	session    = "/org/freedesktop/login1/session/auto"
	properties = "org.freedesktop.DBus.Properties.Get"
	readLimit  = 200 * time.Millisecond
)

func here() bool {
	ctx, stop := context.WithTimeout(context.Background(), readLimit)
	defer stop()
	bus, err := dbus.SystemBus()
	if err != nil {
		return true
	}
	read := func(name string, none bool) bool {
		var value dbus.Variant
		if bus.Object(login, session).CallWithContext(ctx, properties, 0, login+".Session", name).Store(&value) != nil {
			return none
		}
		is, ok := value.Value().(bool)
		if !ok {
			return none
		}
		return is
	}
	return read("Active", true) && !read("LockedHint", false)
}
