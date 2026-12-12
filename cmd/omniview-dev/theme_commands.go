//go:build !production || ui_next

package main

import "github.com/omniviewdev/plugin-sdk/pkg/theme/cli"

func featureCommandGroups() []featureCommandGroup {
	return []featureCommandGroup{{name: "theme", newCommand: cli.NewCommand, renderError: cli.RenderError}}
}
