package devworkspace

import (
	"context"
	"errors"
	"time"

	"github.com/omniviewdev/omniview/internal/devoutputs"
)

// A live check may read the previous kit's declarations while the new kit is
// staged. The host also checks kit sources, so generation must finish first.
// A result belongs to one batch and cannot cross a change in the type surface.
type kitHostCheck struct {
	host    BuildNode
	before  string
	started bool
	elapsed time.Duration
	err     error
}

func (g *BuildGraph) planKitHostCheck(ctx context.Context, change WatchChange, nodes []BuildNode) *kitHostCheck {
	if !g.liveBrowser || !change.RestartHostVite || feedbackReplacesHost(change) ||
		len(nodes) != 4 || nodes[3].ID != hostFrontendNode || len(change.RestartPlugins) != 0 {
		return nil
	}
	kit, host := nodes[0], nodes[3]
	direct := make(map[string]bool)
	for _, path := range change.Paths {
		g.selectSourceOwners(direct, host.Directory, path)
	}
	if direct[host.ID] {
		return nil
	}
	pkg, err := readLinkPackage(kit.Directory)
	if err != nil {
		return nil
	}
	scripts, _ := pkg["scripts"].(map[string]any)
	generate, _ := scripts["generate"].(string)
	build, _ := scripts["build:generated"].(string)
	if generate == "" || build == "" || scripts["build:checked"] != generate+" && "+build {
		return nil
	}
	for _, script := range []string{"build:checked", "generate", "build:generated"} {
		if scripts["pre"+script] != nil || scripts["post"+script] != nil {
			return nil
		}
	}
	if ctx.Err() != nil {
		return nil
	}
	pkg, err = readLinkPackage(host.Directory)
	if err != nil {
		return nil
	}
	scripts, _ = pkg["scripts"].(map[string]any)
	if scripts["typecheck:live"] != "tsc -p tsconfig.app.json --noEmit" || scripts["pretypecheck:live"] != nil || scripts["posttypecheck:live"] != nil {
		return nil
	}
	before, err := devoutputs.PublishedTogether(ctx, g.workspace.ResolvedWorkspace, []devoutputs.Publication{
		{Consumer: kit.Directory, Kind: devoutputs.Distribution, DeclarationsOnly: true},
	})
	if err != nil || before[0] == "" || !g.matchesPublication(ctx, host) {
		return nil
	}
	return &kitHostCheck{host: host, before: before[0], started: false, elapsed: 0, err: nil}
}

func (check *kitHostCheck) run(ctx context.Context, g *BuildGraph, dir string, env []string) error {
	if _, err := g.runProducer(ctx, dir, env, "pnpm", runScriptCommand, "generate"); err != nil {
		return err
	}
	// Keep the old distribution in place until both owned processes and
	// their descendants have exited, even on cancellation or a failed build.
	check.started = true
	g.emit(check.host.ID, buildingPhase, nil)
	done := make(chan error, 1)
	go func() {
		started := time.Now()
		err := g.checkLiveFrontend(ctx, check.host)
		check.elapsed = time.Since(started)
		done <- err
	}()
	_, buildErr := g.runProducer(ctx, dir, env, "pnpm", runScriptCommand, "build:generated")
	checkErr := <-done
	if errors.Is(checkErr, errOwnedCommandUncertain) || ctx.Err() != nil {
		return errors.Join(buildErr, checkErr, ctx.Err())
	}
	check.err = checkErr
	return buildErr
}

func (check *kitHostCheck) valid(ctx context.Context, g *BuildGraph, kit string) bool {
	after, err := devoutputs.PublishedTogether(ctx, g.workspace.ResolvedWorkspace, []devoutputs.Publication{
		{Consumer: kit, Kind: devoutputs.Distribution, DeclarationsOnly: true},
	})
	return err == nil && after[0] == check.before && g.matchesPublication(ctx, check.host)
}
