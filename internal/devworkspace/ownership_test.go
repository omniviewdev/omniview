package devworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/stretchr/testify/require"
)

func TestSupervisedOwnershipFailureSurvivesAuthenticatedStatusTransport(t *testing.T) {
	t.Parallel()
	g := graphFixture(t, graphFixtureOptions{NoUI: true})
	g.workspace.ManifestPath = filepath.Join(g.workspace.Root, "workspace.json")
	host, err := g.workspace.RepositoryPath("omniview")
	require.NoError(t, err)
	changed := filepath.Join(host, "node_modules/private.tsbuildinfo")
	writeGraphFixture(t, changed, "private token=do-not-publish")
	s := &workspaceSupervisor{manager: &Manager{Root: filepath.Dir(filepath.Dir(g.workspace.Root)), options: Options{Home: t.TempDir()}}, workspace: g.workspace, generation: g.options.Generation, status: Status{Workspace: g.workspace, Generation: g.options.Generation, Phase: "building"}}
	g.options.OnEvent = func(event BuildEvent) {
		if event.Phase == "error" {
			s.status.LastError = supervisedBuildError(event, g.workspace)
			s.status.Phase = "build-error"
		}
	}
	var node BuildNode
	for _, n := range g.Nodes {
		if n.ID == "host-frontend" {
			node = n
		}
	}
	require.NotEmpty(t, node.ID)
	err = g.execute(context.Background(), []BuildNode{{ID: node.ID, Kind: node.Kind, Directory: node.Directory}}, nil)
	var conflict *devoutputs.Conflict
	require.True(t, errors.As(err, &conflict))
	require.NotNil(t, s.status.LastError)
	token := []byte("private-authenticated-ownership-smoke-token")
	server := httptest.NewServer(supervisorHandler(g.workspace.Manifest.WorkspaceID, g.options.Generation, token, s.execute))
	defer server.Close()
	status, err := callSupervisor(context.Background(), supervisorRecord{WorkspaceID: g.workspace.Manifest.WorkspaceID, Generation: g.options.Generation, Endpoint: server.URL + "/v1/supervisor"}, token, supervisorStatusCommand)
	require.NoError(t, err)
	require.Equal(t, "ownership_conflict", status.LastError.Code)
	raw, err := json.Marshal(status.LastError.Details["ownershipConflict"])
	require.NoError(t, err)
	var received devoutputs.Conflict
	require.NoError(t, json.Unmarshal(raw, &received))
	require.Equal(t, filepath.Join(host, "node_modules"), received.Target)
	require.Contains(t, received.ChangedPaths, changed)
	require.Equal(t, "linked", received.LifecyclePhase)
	require.Equal(t, "ownership", received.NextCommands[0][2])
	require.Equal(t, "reconcile-output", received.NextCommands[len(received.NextCommands)-1][2])
	for _, command := range received.NextCommands {
		require.NotContains(t, command, "reset-modules")
	}
	require.Equal(t, workspaceRecoveryCommand(g.workspace, "ownership"), status.RecoveryCommand)
	require.NotContains(t, string(raw), "do-not-publish")
	require.NotContains(t, string(raw), string(token))
	t.Logf("authenticated production supervisor transport: code=%s producer=%s phase=%s changedPaths=%d nextCommands=%d", status.LastError.Code, received.Producer, received.LifecyclePhase, len(received.ChangedPaths), len(received.NextCommands))
	ordinary := supervisedBuildError(BuildEvent{Error: "compiler token=secret-output"}, g.workspace)
	require.Equal(t, "build_failed", ordinary.Code)
	require.Empty(t, ordinary.Details)
	require.False(t, strings.Contains(ordinary.Message, "secret-output"))
}

func TestReconcileOutputUsesSelectedProducerAndRetainedComposition(t *testing.T) {
	f := newResetModulesFixture(t)
	ctx := context.Background()
	parent, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.Chmod(parent, 0700))
	dest := filepath.Join(parent, "saved")
	unselected := filepath.Join(f.host, "scratch")
	require.NoError(t, os.MkdirAll(filepath.Join(unselected, "dist"), 0700))
	require.NoError(t, os.WriteFile(filepath.Join(unselected, "package.json"), []byte(`{"name":"scratch"}`), 0600))
	_, err = f.m.ReconcileOutput(ctx, f.w.Manifest.Slug, unselected, "distribution", dest)
	require.ErrorContains(t, err, "exact selected producer")
	require.NoDirExists(t, dest)
	require.DirExists(t, filepath.Join(unselected, "dist"))

	// Drift prevents rebuilding the plan, but cannot erase recorded scope.
	require.NoError(t, os.WriteFile(filepath.Join(f.host, "package.json"), []byte(`{"name":"fixture","private":true}`), 0600))
	require.NoError(t, os.WriteFile(filepath.Join(f.host, "node_modules", "foreign"), []byte("preserve"), 0600))
	_, err = f.m.ReconcileOutput(ctx, f.w.Manifest.Slug, f.host, "modules", dest)
	require.NoError(t, err)
	raw, err := os.ReadFile(filepath.Join(dest, "foreign"))
	require.NoError(t, err)
	require.Equal(t, "preserve", string(raw))
}

func TestStoppedWorkspaceNeedsWriterRetirementBeforeCachePreservation(t *testing.T) {
	ctx := context.Background()
	f := newResetModulesFixture(t)
	writer, err := devoutputs.BeginVite(ctx, f.w.ResolvedWorkspace, f.host)
	require.NoError(t, err)
	parent, err := filepath.EvalSymlinks(t.TempDir())
	require.NoError(t, err)
	require.NoError(t, os.Chmod(parent, 0700))
	dest := filepath.Join(parent, "saved")
	cache := filepath.Join(f.host, "node_modules/.tmp/build.tsbuildinfo")
	require.NoError(t, os.WriteFile(cache, []byte("live"), 0600))
	report, err := InspectOwnership(ctx, f.w)
	require.NoError(t, err)
	require.False(t, report.Ready)
	require.Contains(t, report.ReentryGuidance, "fresh workspace")
	require.NotContains(t, report.ReentryGuidance, "reset-modules")
	for _, item := range report.Entries {
		if item.Conflict != nil {
			require.Empty(t, item.Conflict.NextCommands)
		}
	}
	_, err = f.m.ReconcileOutput(ctx, f.w.Manifest.Slug, f.host, "typescript-cache", dest)
	require.Error(t, err)
	require.NoDirExists(t, dest)
	require.NoError(t, writer.Finish(ctx))
	require.NoError(t, os.WriteFile(cache, []byte("external"), 0600))
	_, err = f.m.ReconcileOutput(ctx, f.w.Manifest.Slug, f.host, "typescript-cache", dest)
	require.NoError(t, err)
	data, err := os.ReadFile(filepath.Join(dest, "build.tsbuildinfo"))
	require.NoError(t, err)
	require.Equal(t, "external", string(data))
	require.NoError(t, devoutputs.Validate(ctx, f.w.ResolvedWorkspace))
}

func TestOwnershipPlanEnumeratesCompositionWithoutChangingReceipts(t *testing.T) {
	t.Parallel()
	g := graphFixture(t)
	report, err := InspectOwnership(context.Background(), g.workspace)
	require.NoError(t, err)
	require.True(t, report.Ready)
	require.NotContains(t, report.ReentryGuidance, "unowned")
	modules := 0
	for _, entry := range report.Entries {
		if entry.Producer == "modules" {
			modules++
		}
	}
	require.Equal(t, len(g.plan.Composition.Packages)+1, modules)
	require.NotEmpty(t, OwnershipMetadataPaths(g.workspace)["repositoryOutputs"])
}
