package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
)

func newCheckCommand() *cobra.Command {
	var target, kind, filter string
	cmd := newWorkspaceCommand("check", func(cmd *cobra.Command, c workspaceCommand) error {
		ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		w, manager, err := resolveWorkspaceCLI(ctx, c)
		if err == nil {
			err = manager.RunManagedCheck(ctx, w.Manifest.WorkspaceID, target, kind, filter, cmd.ErrOrStderr())
		}
		if err != nil {
			var failure *devcontract.Error
			var conflict *devoutputs.Conflict
			switch {
			case errors.As(err, &conflict):
				failure = devcontract.Fail(exitInvalid, "ownership_conflict", conflict.Error())
				failure.Details = map[string]any{"ownershipConflict": conflict}
			case !errors.As(err, &failure):
				failure = devcontract.Fail(exitOperation, "check_failed", err.Error())
			}
			return failure
		}
		if c.json {
			return json.NewEncoder(cmd.OutOrStdout()).Encode(map[string]string{workspaceIDKey: w.Manifest.WorkspaceID, "package": target, "kind": kind, "status": "passed"})
		}
		_, err = fmt.Fprintf(cmd.OutOrStdout(), "%s %s passed\n", target, kind)
		return err
	})
	cmd.Short = "Run installed TypeScript, Vitest or Stylelint directly in a stopped, linked workspace"
	cmd.Long = cmd.Short + ". No pnpm, install, task stamps, ownership changes or reset. Stop external writers first. Use a separate checkout for Storybook and other unsupported tools; ordinary shell pnpm commands are not managed."
	cmd.Flags().StringVar(&target, "package", "host", "selected package: host, runtime or kit")
	cmd.Flags().StringVar(&kind, "kind", "typecheck", "typecheck, test or lint:css (kit only; includes ui-next)")
	cmd.Flags().StringVar(&filter, "filter", "", "optional Vitest file filter relative to the package")
	return cmd
}
