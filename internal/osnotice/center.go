package osnotice

import "strings"

// Center is the notifications of the system that the application runs on.
type Center interface {
	System
	// Check reads whether the person allows them, and Ask asks for it, which only a press of the person may do: the system puts up a
	// question the first time, and says no by itself after a no.
	Check() (bool, error)
	Ask() (bool, error)
	// Front says whether Omniview is the application in front. Watch has changed told when another comes to the front.
	Front() bool
	Watch(changed func())
	// Clear takes back all that an earlier start of the application left.
	Clear()
}

// Pressed is the run that a notice was of, and whether it asked. The notice of many is of none.
func Pressed(id string) (string, bool) {
	run, isRun := strings.CutPrefix(id, runPrefix)
	if !isRun {
		return "", false
	}
	return strings.CutSuffix(run, asksSuffix)
}
