package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devworkspace"
)

func newPNPMLockCommand() *cobra.Command {
	var consumer, approval string
	cmd := newWorkspaceCommand("pnpm-lock", func(cmd *cobra.Command, c workspaceCommand) error {
		if err := validateLockApproval(consumer, approval, cmd.Flags().Changed("apply")); err != nil {
			return err
		}
		w, manager, err := resolveWorkspaceCLI(cmd.Context(), c)
		var result devworkspace.PNPMLockResult
		if err == nil {
			result, err = manager.PNPMLock(cmd.Context(), w.Manifest.WorkspaceID, consumer, approval)
		}
		if err != nil {
			var failure *devcontract.Error
			if errors.As(err, &failure) {
				return failure
			}
			return devcontract.Fail(exitOperation, "canonical_lock_failed", err.Error())
		}
		out := cmd.OutOrStdout()
		if c.json {
			return json.NewEncoder(out).Encode(result)
		}
		fmt.Fprintf(out, "Manifest changes: none\nCanonical lock: %s\nBefore: %s\nAfter:  %s\n", result.Lock, result.Before, result.After)
		for _, change := range result.PackageChanges {
			fmt.Fprintln(out, change)
		}
		switch {
		case result.Applied:
			fmt.Fprintln(out, "Applied the approved lock only. Managed dependencies have not been installed.")
		case result.Approval != "":
			fmt.Fprintf(out, "Preview only. To accept, repeat this command with --apply %s\n", result.Approval)
		default:
			fmt.Fprintln(out, "Canonical lock is unchanged.")
		}
		return nil
	})
	cmd.Short = "Preview a stopped workspace's canonical pnpm lock update after manifest edits"
	cmd.Long = cmd.Short + ". Uses isolated native pnpm with scripts disabled. Never installs managed modules. Only an existing canonical lock may be updated."
	cmd.Flags().StringVar(&consumer, "consumer", "", "workspace-relative selected pnpm root containing pnpm-lock.yaml")
	cmd.Flags().StringVar(&approval, "apply", "", "apply only the matching preview SHA-256 approval")
	return cmd
}

func validateLockApproval(consumer, approval string, apply bool) error {
	if consumer == "" {
		return devcontract.Fail(exitUsage, "usage", "--consumer must name a canonical pnpm root relative to the workspace")
	}
	if apply {
		if raw, err := hex.DecodeString(approval); err != nil || len(raw) != sha256.Size {
			return devcontract.Fail(exitUsage, "usage", "--apply requires the SHA-256 approval from a pnpm-lock preview")
		}
	}
	return nil
}
