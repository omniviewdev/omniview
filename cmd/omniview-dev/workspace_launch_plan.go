package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devworkspace"
)

// Exclude proof, seed paths and environment values from the public projection.
type workspaceLaunchSelection struct {
	Mode               string `json:"mode"`
	UI                 string `json:"ui"`
	UISource           string `json:"uiSource"`
	Watch              bool   `json:"watch"`
	LiveFrontend       bool   `json:"liveFrontend"`
	IsolatedPluginHome bool   `json:"isolatedPluginHome"`
	MCP                bool   `json:"mcp"`
	ConfirmationNotice string `json:"confirmationNotice,omitempty"`
}

func launchSelection(c workspaceCommand, o devworkspace.LaunchOptions, savedUI bool) workspaceLaunchSelection {
	source := "default"
	switch {
	case c.supplied["ui"]:
		source = "flag"
	case os.Getenv("OMNIVIEW_UI") != "":
		source = "environment"
	case savedUI:
		source = "saved"
	}
	s := workspaceLaunchSelection{
		Mode: o.Mode, UI: o.UI, UISource: source, Watch: o.Watch, LiveFrontend: o.LiveFrontend,
		IsolatedPluginHome: o.IsolatedPluginHome, MCP: o.MCP, ConfirmationNotice: "",
	}
	if o.MCP {
		s.ConfirmationNotice = "Private confirmation is unavailable with MCP. Use native mode without --mcp for confirmed actions."
	}
	if s.Mode != browserMode && s.Mode != "native" {
		s.Mode = "invalid"
	}
	if s.UI != "current" && s.UI != "next" {
		s.UI = "invalid"
	}
	return s
}

func (s workspaceLaunchSelection) print(out io.Writer) {
	fmt.Fprintf(out, "Launch selection: mode=%s ui=%s (%s) watch=%t live-frontend=%t isolated-plugin-home=%t mcp=%t\n",
		s.Mode, s.UI, s.UISource, s.Watch, s.LiveFrontend, s.IsolatedPluginHome, s.MCP)
	if s.ConfirmationNotice != "" {
		fmt.Fprintln(out, s.ConfirmationNotice)
	}
}

func prepareWorkspaceLaunch(ctx context.Context, c workspaceCommand, report devworkspace.LaunchPreflight, options *devworkspace.LaunchOptions, inputErr error, diagnostics io.Writer) error {
	derive := !c.supplied["link-evidence"]
	report, err := report.WithInputs(inputErr, derive)
	if err != nil {
		return err
	}
	if err = report.Failure(); err != nil {
		return err
	}
	if derive {
		options.LinkEvidence, err = deriveLinkEvidence(ctx, c.root, *options, diagnostics)
		if err != nil {
			return err
		}
	}
	return options.ValidateProof()
}

func workspaceCreateFailure(err error, w devworkspace.Workspace, root string) error {
	var payload *devcontract.Error
	if !errors.As(err, &payload) {
		payload = devcontract.Fail(exitOperation, "create_interrupted", "workspace creation did not finish")
	}
	partial := *payload
	const resumeFields = 3
	partial.Details = make(map[string]any, len(payload.Details)+resumeFields)
	for key, detail := range payload.Details {
		partial.Details[key] = detail
	}
	id := w.Manifest.WorkspaceID
	partial.Details[workspaceIDKey] = id
	partial.Details["phase"] = w.Phase
	partial.Details["resumeArgv"] = []string{"omniview-dev", workspaceGroup, workspaceResume, id, "--root", root}
	partial.Message = fmt.Sprintf("%s; creation phase %s; resume with: omniview-dev workspace resume %s --root '%s'",
		payload.Message, w.Phase, id, strings.ReplaceAll(root, "'", "'\\''"))
	return &partial
}
