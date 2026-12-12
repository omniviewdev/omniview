//go:build !production || ui_next

package main

import "github.com/omniviewdev/omniview/internal/themeauthor/cli"

func init() {
	featureCommandGroups = append(featureCommandGroups, featureCommandGroup{"theme", cli.NewCommand, cli.RenderError})
}
