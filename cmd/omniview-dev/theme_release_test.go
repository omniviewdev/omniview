//go:build production && !ui_next

package main

import (
	"io"
	"strings"
	"testing"
)

func TestStableDesktopHelperExcludesNextThemeTools(t *testing.T) {
	root := newRootCommand(strings.NewReader(""), io.Discard, io.Discard)
	for _, command := range root.Commands() {
		if command.Name() == "theme" {
			t.Fatal("stable desktop helper registered the ui-next gallery and author commands")
		}
	}
}
