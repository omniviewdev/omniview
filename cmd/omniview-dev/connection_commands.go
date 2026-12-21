package main

import (
	"strings"

	"github.com/spf13/cobra"

	"github.com/omniviewdev/omniview/internal/devcontrol"
)

const (
	connectionGroup = "connection"
	connectionList  = "connection.list"
)

func bindConnectionControlCommand(command *controlCommand, leaf *cobra.Command) func([]string) error {
	plugin := leaf.Flags().String("plugin", "", "plugin ID (required)")
	switch command.operation {
	case connectionList:
		leaf.Use = "list --plugin ID"
		leaf.Short = "List cached connection IDs and host start state without contacting providers"
	case "connection.start":
		leaf.Use = "start --plugin ID CONNECTION_ID"
		leaf.Short = "Start a connection with current bindings; this may run credential helpers"
	case "connection.check":
		leaf.Use = "check --plugin ID CONNECTION_ID"
		leaf.Short = "Ask the provider to check a connection and update host health"
	}
	return func(args []string) error {
		if strings.TrimSpace(*plugin) == "" {
			return controlUsage("connection commands require --plugin ID")
		}
		if command.operation == connectionList {
			if len(args) != 0 {
				return controlUsage("connection list takes no positional arguments")
			}
			command.params = devcontrol.ConnectionListParams{PluginID: *plugin}
			return nil
		}
		if len(args) != 1 || strings.TrimSpace(args[0]) == "" {
			return controlUsage("provide one connection ID from connection list --plugin ID")
		}
		command.params = devcontrol.ConnectionParams{PluginID: *plugin, ConnectionID: args[0]}
		return nil
	}
}
