package devworkspace

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devoutputs"
)

const packageBuildScript = "build"

// RestoreRepositoryOutputs runs only after the controller has stopped all owned
// producers and acquired its existing lifecycle/profile guards. It restores the
// current committed source, never a historic worktree snapshot.
func RestoreRepositoryOutputs(ctx context.Context, w Workspace) error {
	return devoutputs.Restore(ctx, w.ResolvedWorkspace)
}
func ValidateRepositoryOutputs(ctx context.Context, w Workspace) error {
	return devoutputs.Validate(ctx, w.ResolvedWorkspace)
}

func abortRepositoryStages(ctx context.Context, stages []*devoutputs.Stage) error {
	var result error
	for i := len(stages) - 1; i >= 0; i-- {
		result = errors.Join(result, stages[i].Abort(context.WithoutCancel(ctx)))
	}
	return result
}

func (g *BuildGraph) buildBindings(ctx context.Context, n BuildNode) (resultErr error) {
	before, err := g.verifySDK(ctx, n.Directory)
	if err != nil {
		return err
	}
	stage, err := devoutputs.Prepare(ctx, g.workspace.ResolvedWorkspace, n.Directory, devoutputs.Bindings)
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if !published && !errors.Is(resultErr, errOwnedCommandUncertain) {
			resultErr = errors.Join(resultErr, stage.Abort(context.WithoutCancel(ctx)))
		}
	}()
	if g.options.Bindings != nil {
		err = g.options.Bindings(ctx, n.Directory, stage.Directory)
	} else {
		_, err = g.run(ctx, n.Directory, "task", bindingsNode, "DEV=true", "BINDINGS_OUTPUT_DIRECTORY="+stage.Directory, "GO_BUILD_CACHE_DIRECTORY="+g.options.GoBuildCacheDirectory)
	}
	if err != nil {
		return err
	}
	if err = requireProducerFiles(stage.Directory); err != nil {
		return err
	}
	if err = g.verifyUnchangedSDK(ctx, n.Directory, before); err != nil {
		return err
	}
	if err = devoutputs.Publish(ctx, stage); err != nil {
		return err
	}
	published = true
	if g.options.OnEvent != nil {
		g.recordOutput(n.ID, string(devoutputs.Bindings)+"="+stage.PublicationDigest())
	}
	g.recordBuilt(n.ID, before)
	return nil
}

// checkLiveFrontend uses the same cache ownership as a production build.
// It must not publish or adopt new outputs.
func (g *BuildGraph) checkLiveFrontend(ctx context.Context, host BuildNode) (resultErr error) {
	if err := devcompose.CheckInputs(*g.plan.Composition); err != nil {
		return err
	}
	writer, err := devoutputs.BeginVite(ctx, g.workspace.ResolvedWorkspace, host.Directory)
	if err != nil {
		return err
	}
	defer func() {
		if !errors.Is(resultErr, errOwnedCommandUncertain) {
			resultErr = errors.Join(resultErr, writer.Finish(context.WithoutCancel(ctx)))
		}
	}()
	args := []string{runScriptCommand, "typecheck:live"}
	for _, entry := range writer.Environment {
		if cache, ok := strings.CutPrefix(entry, "OMNIVIEW_VITE_CACHE_DIRECTORY="); ok {
			args = append(args, "--incremental", "--tsBuildInfoFile", filepath.Join(cache, "host-live.tsbuildinfo"))
			break
		}
	}
	if _, err = g.runProducer(ctx, host.Directory, writer.Environment, "pnpm", args...); err != nil {
		return err
	}
	// Validate the original producer's outputs, not the check-only action.
	host.Kind = javascriptKind
	if !g.matchesPublication(ctx, host) {
		return errors.New("host distribution or YAML worker changed during live feedback")
	}
	return devcompose.CheckInputs(*g.plan.Composition)
}

// buildJavaScript typechecks and builds one package into exclusive staged
// outputs (dist, plus shims or the YAML worker for their owners) and
// publishes them only after they validate.
func (g *BuildGraph) buildJavaScript(ctx context.Context, n BuildNode) (resultErr error) {
	if g.plan.Composition == nil {
		return fmt.Errorf("selected dependency composition is absent")
	}
	if err := devcompose.CheckInputs(*g.plan.Composition); err != nil {
		return err
	}
	pkg, err := readLinkPackage(n.Directory)
	if err != nil {
		return err
	}
	scripts, _ := pkg["scripts"].(map[string]any)
	if _, ok := scripts[packageBuildScript]; !ok {
		return fmt.Errorf("selected frontend has no build script: %s", n.Directory)
	}
	// Register cache writers before the actual typechecker/config loader starts;
	// Finish captures their after-image on success AND actual terminal failure.
	writer, err := devoutputs.BeginVite(ctx, g.workspace.ResolvedWorkspace, n.Directory)
	if err != nil {
		return err
	}
	defer func() {
		if !errors.Is(resultErr, errOwnedCommandUncertain) {
			resultErr = errors.Join(resultErr, writer.Finish(context.WithoutCancel(ctx)))
		}
	}()
	var stages []*devoutputs.Stage
	published := false
	defer func() {
		if !published && !errors.Is(resultErr, errOwnedCommandUncertain) {
			resultErr = errors.Join(resultErr, abortRepositoryStages(ctx, stages))
		}
	}()
	prepare := func(kind devoutputs.Producer) (*devoutputs.Stage, error) {
		stage, e := devoutputs.Prepare(ctx, g.workspace.ResolvedWorkspace, n.Directory, kind)
		if e == nil {
			stages = append(stages, stage)
		}
		return stage, e
	}
	dist, err := prepare(devoutputs.Distribution)
	if err != nil {
		return err
	}
	environment := append([]string{}, writer.Environment...)
	environment = append(environment, "OMNIVIEW_BUILD_OUTPUT_DIRECTORY="+dist.Directory)
	var shims, worker *devoutputs.Stage
	if n.ID == vitePluginNode {
		shims, err = prepare(devoutputs.Shims)
		if err != nil {
			return err
		}
		environment = append(environment, "OMNIVIEW_SHIMS_OUTPUT_DIRECTORY="+shims.Directory, "OMNIVIEW_SHIMS_SOURCE_DIRECTORY="+filepath.Join(n.Directory, "shims"))
	}
	if n.ID == hostFrontendNode {
		worker, err = prepare(devoutputs.YAMLWorker)
		if err != nil {
			return err
		}
		environment = append(environment, "OMNIVIEW_YAML_WORKER_OUTPUT_FILE="+filepath.Join(worker.Directory, "yaml.worker.bundle.js"))
	}
	// New kits coordinate generation, checking and emission inside one
	// producer. Older checkouts retain the sequential check-before-build path.
	script := packageBuildScript
	build, _ := scripts[script].(string)
	if checked, _ := scripts["build:checked"].(string); n.ID == kitNode && strings.TrimSpace(checked) != "" {
		script = "build:checked"
	} else if _, ok := scripts["typecheck"]; ok && !buildRunsTypecheck.MatchString(build) {
		if _, err = g.runProducer(ctx, n.Directory, environment, "pnpm", runScriptCommand, "typecheck"); err != nil {
			return err
		}
	}
	if n.overlap != nil {
		err = n.overlap.run(ctx, g, n.Directory, environment)
	} else {
		_, err = g.runProducer(ctx, n.Directory, environment, "pnpm", runScriptCommand, script)
	}
	if err != nil {
		return err
	}
	if err = validateDistribution(pkg, dist.Directory, n.ID == hostFrontendNode); err != nil {
		return err
	}
	if shims != nil {
		if err = requireProducerFiles(shims.Directory); err != nil {
			return err
		}
	}
	if worker != nil {
		if err = requireProducerFile(filepath.Join(worker.Directory, "yaml.worker.bundle.js")); err != nil {
			return err
		}
	}
	if err = devcompose.CheckInputs(*g.plan.Composition); err != nil {
		return err
	}
	if err = devoutputs.Publish(ctx, stages...); err != nil {
		return err
	}
	published = true
	if g.options.OnEvent != nil {
		digest := string(devoutputs.Distribution) + "=" + dist.PublicationDigest()
		if shims != nil {
			digest += ";" + string(devoutputs.Shims) + "=" + shims.PublicationDigest()
		}
		if worker != nil {
			digest += ";" + string(devoutputs.YAMLWorker) + "=" + worker.PublicationDigest()
		}
		g.recordOutput(n.ID, digest)
	}
	return nil
}

var buildRunsTypecheck = regexp.MustCompile(`(^|[\s&;|(])(pnpm|npm|yarn)\s+(run\s+)?typecheck($|[\s&;|)])`)

func requireProducerFile(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		return fmt.Errorf("required producer output %s: %w", path, err)
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return fmt.Errorf("producer output is not a nonempty regular file: %s", path)
	}
	return nil
}
func requireProducerFiles(directory string) error {
	found := false
	err := filepath.WalkDir(directory, func(path string, item os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if item.IsDir() {
			return nil
		}
		if item.Name() == ".gitkeep" {
			return nil
		}
		info, err := item.Info()
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("producer output is not a regular file: %s", path)
		}
		// Compilers may legitimately emit empty auxiliary chunks. They do not,
		// by themselves, establish that the producer generated a usable output.
		if info.Size() > 0 {
			found = true
		}
		return nil
	})
	if err != nil {
		return err
	}
	if !found {
		return fmt.Errorf("producer reported success without output: %s", directory)
	}
	return nil
}
func validateDistribution(pkg map[string]any, directory string, host bool) error {
	if err := requireProducerFiles(directory); err != nil {
		return err
	}
	if host {
		return requireProducerFile(filepath.Join(directory, "index.html"))
	}
	var inspect func(any) error
	inspect = func(value any) error {
		switch value := value.(type) {
		case string:
			path := strings.TrimPrefix(value, "./")
			if !strings.HasPrefix(path, "dist/") {
				return nil
			}
			relative := strings.TrimPrefix(path, "dist/")
			if strings.ContainsAny(relative, "*?[") {
				return nil
			}
			candidate := filepath.Join(directory, filepath.FromSlash(relative))
			if !inside(directory, candidate) {
				return fmt.Errorf("package output escapes distribution: %s", value)
			}
			return requireProducerFile(candidate)
		case map[string]any:
			for _, child := range value {
				if err := inspect(child); err != nil {
					return err
				}
			}
		case []any:
			for _, child := range value {
				if err := inspect(child); err != nil {
					return err
				}
			}
		}
		return nil
	}
	for _, field := range []string{"main", "module", "types", "typings", "exports", "browser"} {
		if err := inspect(pkg[field]); err != nil {
			return err
		}
	}
	return nil
}
