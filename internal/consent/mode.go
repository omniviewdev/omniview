// Package consent presents action confirmations in a private native process.
package consent

const (
	childArgument = "--omniview-consent-child"
	exitFailure   = 1
)

func isChild(args []string) bool {
	return len(args) != 0 && args[0] == childArgument
}
