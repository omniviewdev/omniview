// Package consent presents action confirmations in a private native process.
package consent

const (
	childArgument = "--omniview-consent-child"
	// systemArgument starts a child that asks in the system's own dialog, with no web view.
	systemArgument = "--omniview-consent-system"
	exitFailure    = 1
)

func isChild(args []string) bool {
	return len(args) != 0 && (args[0] == childArgument || args[0] == systemArgument)
}
