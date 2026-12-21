package devworkspace

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/omniviewdev/omniview/internal/devsdk"
)

const (
	launchProtocolUnprovedCode = "link_protocol_unproved"
)

// LaunchPreflight reports launch inputs without installing dependencies or starting processes.
// Readiness here does not replace source trust, composition or runtime checks at launch.
type LaunchPreflight struct {
	Ready            bool                   `json:"ready"`
	Issues           []*devcontract.Error   `json:"issues"`
	OwnershipChecked bool                   `json:"ownershipChecked"`
	Ownership        *devoutputs.Inspection `json:"ownership,omitempty"`
	// SDK reports the plugin SDK selection the manifest decides and each Go
	// consumer's declared requirement. Preflight resolves nothing: every consumer
	// is "unresolved" until a launch verifies its effective SDK.
	SDK           *SDKStatus `json:"sdk,omitempty"`
	BlockedChecks []string   `json:"blockedChecks,omitempty"`
}

// PreflightLaunch checks all independent launch prerequisites, retaining the normal gates.
// It reads checked-out module files only: no installs, no network, no writes, no process. In
// published mode it also reads the Go environment file, so a GOFLAGS refusal shows here.
// Issue order: evidence, declaration, Go environment, mode,
// MCP, plugin runtime. policy judges each consumer's declared published SDK version the way
// a launch would.
func PreflightLaunch(ctx context.Context, w Workspace, o LaunchOptions, policy devsdk.Policy) LaunchPreflight {
	return preflightLaunch(ctx, w.Manifest, o, worktreeModuleFiles(w), policy)
}

func preflightLaunch(ctx context.Context, manifest devcontract.WorkspaceManifest, o LaunchOptions, read moduleFileSource, policy devsdk.Policy) LaunchPreflight {
	report := LaunchPreflight{Issues: []*devcontract.Error{}}
	if o.LinkEvidence.Protocol == "" {
		report.Issues = append(report.Issues, devcontract.Fail(launchPrerequisiteExit, linkEvidenceRequiredCode, "provide --link-evidence with the actual successful pinned protocol probe report"))
	} else if err := o.LinkEvidence.validate(); err != nil {
		report.Issues = append(report.Issues, err.(*devcontract.Error))
	}
	status, issues := inspectSDK(ctx, manifest, read, policy)
	report.SDK = &status
	report.Issues = append(report.Issues, issues...)
	if issue := inspectGoEnvironment(status); issue != nil {
		report.Issues = append(report.Issues, issue)
	}
	report.checkOptions(o, status.Mode == devsdk.ModePublished)
	return report
}

func (report *LaunchPreflight) checkOptions(o LaunchOptions, published bool) {
	if err := validateUI(o.UI); err != nil {
		report.Issues = append(report.Issues, err)
	}
	if o.Mode != browserMode && o.Mode != nativeLaunchMode {
		report.Issues = append(report.Issues, devcontract.Fail(workspaceUsageExit, "invalid_mode", "mode must be browser or native"))
	} else if published && o.Mode == nativeLaunchMode {
		report.Issues = append(report.Issues, publishedNativeUnsupported())
	}
	if o.MCP && o.Mode != nativeLaunchMode {
		report.Issues = append(report.Issues, devcontract.Fail(workspaceUsageExit, "invalid_mcp_mode", "native MCP requires --mode native"))
	}
	if err := o.validatePluginRuntime(); err != nil {
		report.Issues = append(report.Issues, err.(*devcontract.Error))
	}
	report.Ready = len(report.Issues) == 0
}

// WithInputs replaces a missing-proof finding with its actual input error.
// Only a launch with implicit evidence can defer the proof check to the probe.
func (report LaunchPreflight) WithInputs(inputErr error, derive bool) (LaunchPreflight, error) {
	var issue *devcontract.Error
	if inputErr != nil && !errors.As(inputErr, &issue) {
		return report, inputErr
	}
	proofError := issue != nil && (issue.Code == "invalid_link_evidence" ||
		issue.Code == linkEvidenceRequiredCode || issue.Code == launchProtocolUnprovedCode)
	if (derive || proofError) && len(report.Issues) > 0 {
		// Evidence is assessed first, exactly once. A blocked source plan
		// can lack a proof finding entirely.
		switch report.Issues[0].Code {
		case linkEvidenceRequiredCode, launchProtocolUnprovedCode:
			report.Issues = report.Issues[1:]
		}
	}
	if issue != nil {
		issues := make([]*devcontract.Error, 1, len(report.Issues)+1)
		issues[0] = issue
		for _, existing := range report.Issues {
			if existing.Code != issue.Code {
				issues = append(issues, existing)
			}
		}
		report.Issues = issues
	}
	report.Ready = len(report.Issues) == 0
	return report, nil
}

// Failure retains the primary exit and its details, including all independent
// findings without introducing a self-reference into the JSON error object.
func (report LaunchPreflight) Failure() error {
	if len(report.Issues) == 0 {
		return nil
	}
	primary := *report.Issues[0]
	if len(report.Issues) > 1 || len(report.BlockedChecks) != 0 {
		const extraDetails = 2 // issues and blocked checks
		primary.Details = make(map[string]any, len(primary.Details)+extraDetails)
		for k, v := range report.Issues[0].Details {
			primary.Details[k] = v
		}
		primary.Details["issues"] = report.Issues
		if len(report.BlockedChecks) != 0 {
			primary.Details["blockedChecks"] = report.BlockedChecks
		}
	}
	return &primary
}
