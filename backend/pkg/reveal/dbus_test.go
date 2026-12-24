package reveal

import "github.com/godbus/dbus/v5"

func dbusErrorNamed(name string) error { return dbus.Error{Name: name, Body: nil} }
