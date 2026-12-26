//go:build linux && !android

package atscreen

import (
	"context"
	"sync/atomic"
	"time"

	"github.com/godbus/dbus/v5"
)

const (
	login      = "org.freedesktop.login1"
	session    = "/org/freedesktop/login1/session/auto"
	properties = "org.freedesktop.DBus.Properties.Get"
	readLimit  = 200 * time.Millisecond
)

//nolint:gochecknoglobals // One connection for the process, made apart: a bus that hangs holds up nobody.
var (
	connected  atomic.Pointer[dbus.Conn]
	connecting atomic.Bool
)

// connect tries again on a later look when it failed.
func connect() {
	if bus := connected.Load(); bus != nil && bus.Connected() || !connecting.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer connecting.Store(false)
		if bus, err := dbus.SystemBus(); err == nil {
			connected.Store(bus)
		}
	}()
}

func here() bool {
	connect()
	bus := connected.Load()
	if bus == nil {
		return true
	}
	ctx, stop := context.WithTimeout(context.Background(), readLimit)
	defer stop()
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
