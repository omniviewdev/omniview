// Package cli implements the theme author commands shared by ov-theme and omniview-dev.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
)

// NewCommand returns the complete theme command tree for embedding in a CLI.
func NewCommand() *cobra.Command {
	root := &cobra.Command{
		Use:           "theme",
		Short:         "Author and validate declarative Omniview themes",
		Long:          "Author and validate declarative Omniview themes. Compilation requires Node.js on PATH.\n\nExit status: 0 success, 1 invalid input, 2 command usage, 5 tool or I/O failure.",
		SilenceErrors: true,
		SilenceUsage:  true,
		Args:          cobra.NoArgs,
		RunE:          func(cmd *cobra.Command, _ []string) error { return cmd.Help() },
	}
	root.SetFlagErrorFunc(func(_ *cobra.Command, _ error) error {
		return usage("invalid command flags; see command help")
	})
	root.AddCommand(newCommand(), lintCommand(), reportCommand(), packCommand())
	addInterchangeCommands(root)
	addPreviewCommand(root)
	return root
}

// Run executes the theme command tree as the standalone ov-theme program.
func Run(ctx context.Context, args []string, out, diagnostics io.Writer) int {
	root := NewCommand()
	root.Use = "ov-theme"
	root.CompletionOptions.DisableDefaultCmd = true
	if args == nil {
		args = []string{}
	}
	root.SetArgs(args)
	root.SetOut(out)
	root.SetErr(diagnostics)
	return RenderError(args, out, diagnostics, root.ExecuteContext(ctx))
}

type commandError struct {
	status  int
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e *commandError) Error() string { return e.Message }

func fail(status int, code, message string) error {
	return &commandError{status: status, Code: code, Message: message}
}

func usage(message string) error { return fail(2, "usage", message) }
func exit(status int) error      { return &commandError{status: status} }

// RenderError returns the shared exit status and writes command diagnostics.
// Arguments must start after the theme command name in an embedding CLI.
func RenderError(args []string, out, diagnostics io.Writer, err error) int {
	if err == nil {
		return 0
	}
	var failure *commandError
	if !errors.As(err, &failure) {
		// Cobra may include the executable name or raw arguments in usage errors.
		failure = &commandError{status: 2, Code: "usage", Message: "invalid command or arguments; see command help"}
	}
	if failure.Code == "" {
		return failure.status
	}
	if wantsJSON(args) {
		if err := json.NewEncoder(out).Encode(struct {
			Error *commandError `json:"error"`
		}{failure}); err != nil {
			return 5
		}
	} else if _, err := fmt.Fprintf(diagnostics, "%s: %s\n", failure.Code, singleLine(failure.Message)); err != nil {
		return 5
	}
	return failure.status
}

func wantsJSON(args []string) bool {
	var enabled bool
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--json" {
			enabled = true
		} else if value, ok := strings.CutPrefix(arg, "--json="); ok {
			if parsed, err := strconv.ParseBool(value); err == nil {
				enabled = parsed
			}
		}
	}
	return enabled
}

func pathArg(args []string) string {
	if len(args) == 0 {
		return "."
	}
	return args[0]
}

func singleLine(message string) string { return strings.Join(strings.Fields(message), " ") }
