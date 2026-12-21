package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/omniviewdev/omniview/backend/pkg/derived"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
	"github.com/omniviewdev/plugin-sdk/pkg/ident"
	"github.com/omniviewdev/plugin-sdk/pkg/theme"
)

const (
	visualPackScope       = "declared visual packs"
	verifyExitUnavailable = 3
	verifyExitInvalid     = 4
	verifyExitOutput      = 5
)

func newPluginVerifyCommand() *cobra.Command {
	var dir string
	var jsonOutput bool
	cmd := &cobra.Command{
		Use:   "verify --path DIR",
		Short: "Check declared visual packs and graph hints in a local plugin directory",
		Long: "Read plugin.yaml and validate only its declared visual packs, graph hints and referenced assets. " +
			"This does not build, run, install or publish the plugin, or verify other capabilities.",
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) != 0 || strings.TrimSpace(dir) == "" {
				return controlUsage("plugin verify requires --path DIR and accepts no positional arguments")
			}
			report, err := verifyPluginVisuals(dir)
			if err != nil {
				return err
			}
			if !jsonOutput {
				for _, warning := range report.Warnings {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: %s\n", warning)
				}
				if omitted := report.WarningCount - len(report.Warnings); omitted > 0 {
					fmt.Fprintf(cmd.ErrOrStderr(), "warning: %d more warnings omitted\n", omitted)
				}
			}
			result := struct {
				Scope string `json:"scope"`
				derived.DataPackReport
			}{visualPackScope, report}
			if err = json.NewEncoder(cmd.OutOrStdout()).Encode(result); err != nil {
				return commandExit(verifyExitOutput)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&dir, "path", "", "plugin source directory containing plugin.yaml")
	cmd.Flags().BoolVar(&jsonOutput, "json", false, "suppress human diagnostics; stdout is always JSON")
	return cmd
}

func verifyPluginVisuals(dir string) (derived.DataPackReport, error) {
	var empty derived.DataPackReport
	dir = filepath.Clean(dir)
	before, err := os.Lstat(dir)
	if err != nil || !before.IsDir() {
		return empty, devcontract.Fail(verifyExitUnavailable, "invalid_plugin_path", "--path must name a plugin source directory, not a link")
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return empty, devcontract.Fail(verifyExitUnavailable, "invalid_plugin_path", "cannot open the plugin source directory")
	}
	defer root.Close()
	opened, err := root.Stat(".")
	if err != nil || !os.SameFile(before, opened) {
		return empty, devcontract.Fail(verifyExitUnavailable, "invalid_plugin_path", "plugin source directory changed while opening")
	}
	raw, err := derived.ReadDataPackMember(root, "plugin.yaml", theme.MaxFileSize)
	if err != nil {
		return empty, devcontract.Fail(verifyExitUnavailable, "unreadable_manifest", fmt.Sprintf("plugin.yaml must be a readable, regular non-executable file of at most %d bytes", theme.MaxFileSize))
	}
	var meta config.PluginMeta
	if meta.Load(bytes.NewReader(raw)) != nil || meta.Validate() != nil {
		return empty, devcontract.Fail(verifyExitInvalid, "invalid_manifest", "plugin.yaml must contain one valid plugin declaration")
	}
	// The sentence of the rule the id breaks, as an install says it. It holds no text of the id.
	if err = ident.CheckPluginID(meta.ID); err != nil {
		return empty, devcontract.Fail(verifyExitInvalid, "invalid_plugin_id", err.Error())
	}
	report, err := derived.ValidateDataPacksWithReport(meta, visualPackReader(root, len(raw)))
	if err != nil {
		// Parser and filesystem errors can contain arbitrary file contents or paths.
		// Only graph diagnostics and errors from our own bounded reader are public.
		var hint *derived.GraphHintError
		var read *devcontract.Error
		var failure *devcontract.Error
		switch {
		case errors.As(err, &hint):
			failure = devcontract.Fail(verifyExitInvalid, "invalid_graph_hint", fmt.Sprintf("visuals.packs[%d]: %s", report.Packs, hint.Error()))
		case errors.As(err, &read):
			failure = read
		default:
			failure = devcontract.Fail(verifyExitInvalid, "invalid_visual_pack", fmt.Sprintf("visual pack validation failed after %d packs; check the visuals capability, visuals.packs list, pack schema, IDs and assets", report.Packs))
		}
		failure.Details = map[string]any{"scope": visualPackScope, "accepted": report}
		return empty, failure
	}
	if report.Packs == 0 {
		return empty, devcontract.Fail(verifyExitInvalid, "no_visual_packs", "nothing verified: plugin.yaml declares no visual packs")
	}
	return report, nil
}

// Match the archive's aggregate limits and count a shared sidecar only once.
// The validator already rejects duplicate pack paths, so retain only assets.
func visualPackReader(root *os.Root, manifestBytes int) func(string, int) ([]byte, error) {
	type sidecar struct {
		name string
		data []byte
	}
	seen := make(map[string]sidecar)
	remaining := derived.MaxDataPackArchiveBytes - manifestBytes
	entries := 1 // plugin.yaml
	return func(name string, limit int) ([]byte, error) {
		key := strings.ToLower(name)
		if prev, ok := seen[key]; ok {
			if prev.name != name {
				return nil, devcontract.Fail(verifyExitInvalid, "invalid_visual_pack", "visual asset paths must not differ only in case")
			}
			return prev.data, nil
		}
		if entries >= derived.MaxDataPackArchiveEntries {
			return nil, devcontract.Fail(verifyExitInvalid, "invalid_visual_pack", "declared visual packs exceed the archive entry limit")
		}
		data, err := derived.ReadDataPackMember(root, name, min(limit, remaining))
		if err != nil {
			return nil, devcontract.Fail(verifyExitInvalid, "unreadable_visual_file", "a declared visual pack or asset is missing, unsafe, unreadable or over the file or archive size limit")
		}
		entries++
		remaining -= len(data)
		if !strings.HasSuffix(name, ".json") {
			seen[key] = sidecar{name: name, data: data}
		}
		return data, nil
	}
}
