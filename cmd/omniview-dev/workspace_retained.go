package main

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devworkspace"
)

func newRetainedCommand() *cobra.Command {
	group := &cobra.Command{Use: "retained", Short: "Inspect or explicitly purge resources retained after workspace removal"}
	var root string
	var machine bool
	group.PersistentFlags().StringVar(&root, "root", "", "machine-local source registry/collection root")
	group.PersistentFlags().BoolVar(&machine, "json", false, "machine-readable output")
	for _, action := range []struct{ use, short string }{
		{listVerb, "List retained profiles and branches"},
		{"plan UUID", "Check whether retained resources can be purged without deleting them"},
		{"purge UUID", "Permanently delete the removed workspace's retained profile and branches"},
	} {
		cmd := &cobra.Command{Use: action.use, Short: action.short}
		cmd.RunE = func(cmd *cobra.Command, args []string) error {
			return runRetained(cmd, args, root, machine)
		}
		group.AddCommand(cmd)
	}
	return group
}

func runRetained(cmd *cobra.Command, args []string, root string, machine bool) error {
	list := cmd.Name() == listVerb
	if list && len(args) != 0 || !list && len(args) != 1 {
		return devcontract.Fail(exitUsage, "usage", "expected workspace retained "+cmd.Use)
	}
	collection, err := workspaceCollectionRoot(root)
	if err != nil {
		return err
	}
	manager, err := devworkspace.Open(collection, workspaceManagerOptions())
	if err != nil {
		return err
	}
	var result any
	if list {
		result, err = manager.ListRetained(cmd.Context())
	} else {
		result, err = manager.PurgeRetained(cmd.Context(), args[0], cmd.Name() == "plan")
	}
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(cmd.OutOrStdout())
	if !machine {
		encoder.SetIndent("", "  ")
	}
	return encoder.Encode(result)
}
