package shellenv

import (
	"errors"
	"strings"
)

// DefaultRemoteShells is the default of the setting terminal.remoteShells: the shells that a terminal inside a resource (a container, a node) tries,
// in order, from the richest to the most minimal. bash comes before zsh because a zsh without a .zshrc, the usual case in a container, can start
// its new-user wizard. A provider that reads the list tries sh after it whatever the list says.
const DefaultRemoteShells = "bash zsh ash sh"

// MaxRemoteShells is the most shells the list may name.
const MaxRemoteShells = 8

const maxRemoteShellLength = 128

// ErrRemoteShells is why RemoteShells refuses a list.
var ErrRemoteShells = errors.New("invalid list of remote shells")

// RemoteShells reads a list of remote shells: names or absolute paths, separated by spaces or commas. The names are run on another machine,
// so nothing is looked up here. A name is letters, digits and . _ + -; a path is such names after slashes. An empty list, one longer than
// MaxRemoteShells, and a name with any other character (one that starts with "-" is an option, not a shell) are refused.
func RemoteShells(value string) ([]string, error) {
	shells := strings.FieldsFunc(value, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' })
	if len(shells) == 0 || len(shells) > MaxRemoteShells {
		return nil, ErrRemoteShells
	}
	for _, shell := range shells {
		if !remoteShellName(shell) {
			return nil, ErrRemoteShells
		}
	}
	return shells, nil
}

func remoteShellName(shell string) bool {
	if len(shell) > maxRemoteShellLength || strings.HasPrefix(shell, "-") || strings.Contains(shell, "/") && !strings.HasPrefix(shell, "/") {
		return false
	}
	for _, r := range shell {
		if (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("._+-/", r) {
			return false
		}
	}
	return true
}
