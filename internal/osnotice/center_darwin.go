//go:build darwin && cgo && !ios && !server && !purego

package osnotice

/*
#cgo CFLAGS: -x objective-c
#cgo LDFLAGS: -framework AppKit
#include "center_darwin.h"
*/
import "C"

import (
	"context"
	"errors"
	"os"
	"sync/atomic"
	"time"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/services/notifications"
	"golang.org/x/sys/unix"
)

// answerWithin is how long the system has to show a notice, see [System].
const answerWithin = 2 * time.Second

var errNoAnswer = errors.New("the system did not answer")

// center is the Notification Center. Wails' service of it is not registered with the application, where every page could post through it.
type center struct {
	service *notifications.NotificationService
	allowed atomic.Bool
	front   atomic.Int32
	changed atomic.Pointer[func()]
}

// theCenter is told which application is in front. The process has one Notification Center.
var theCenter atomic.Pointer[center] //nolint:gochecknoglobals // The callback of AppKit has no receiver.

// NewCenter is the notifications of the system, or nil where the application is no bundle. It shows nothing and asks for nothing.
// pressed is told the ID of the notice that a person pressed, also of the one that started the application.
func NewCenter(pressed func(id string)) Center {
	c := &center{service: notifications.New()} //nolint:exhaustruct // Nothing is known yet.
	c.service.OnNotificationResponse(func(result notifications.NotificationResult) {
		if result.Error == nil && result.Response.ActionIdentifier == notifications.DefaultActionIdentifier {
			go pressed(result.Response.ID) // This is the main thread, which a window needs to come to the front.
		}
	})
	if err := c.service.ServiceStartup(context.Background(), application.ServiceOptions{}); err != nil {
		return nil
	}
	c.front.Store(int32(C.ovFrontProcess()))
	theCenter.Store(c)
	C.ovWatchFront()
	return c
}

//export ovFrontChanged
func ovFrontChanged(process C.int) {
	c := theCenter.Load()
	if c == nil {
		return
	}
	c.front.Store(int32(process))
	if changed := c.changed.Load(); changed != nil {
		(*changed)()
	}
}

func (c *center) Watch(changed func()) { c.changed.Store(&changed) }

// Front is true also for the window of a question, which is a process of its own.
func (c *center) Front() bool {
	front := int(c.front.Load())
	if front == os.Getpid() {
		return true
	}
	process, err := unix.SysctlKinfoProc("kern.proc.pid", front)
	return err == nil && int(process.Eproc.Ppid) == os.Getpid()
}

func (c *center) Allowed() bool { return c.allowed.Load() }

func (c *center) Check() (bool, error) { return c.know(c.service.CheckNotificationAuthorization()) }

func (c *center) Ask() (bool, error) { return c.know(c.service.RequestNotificationAuthorization()) }

func (c *center) know(allowed bool, err error) (bool, error) {
	if err == nil {
		c.allowed.Store(allowed)
	}
	return allowed, err
}

func (c *center) Show(notice Notice) error {
	answer := make(chan error, 1)
	var late atomic.Bool
	go func() {
		err := c.service.SendNotification(notifications.NotificationOptions{ //nolint:exhaustruct // The defaults: the level that the person's focus modes hold back.
			ID: notice.ID, Title: notice.Title, Body: notice.Body, ThreadID: "activity",
		})
		if !late.CompareAndSwap(false, true) && err == nil {
			c.Remove(notice.ID) // A window tells of it by now.
			return
		}
		answer <- err
	}()
	select {
	case err := <-answer:
		return err
	case <-time.After(answerWithin):
		if late.CompareAndSwap(false, true) {
			return errNoAnswer
		}
		return <-answer
	}
}

func (c *center) Remove(id string) { _ = c.service.RemoveDeliveredNotification(id) }

func (c *center) Clear() { _ = c.service.RemoveAllDeliveredNotifications() }
