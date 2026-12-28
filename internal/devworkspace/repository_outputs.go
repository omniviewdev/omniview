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
		return errors.New("host distribution changed during live feedback")
	}
	return devcompose.CheckInputs(*g.plan.Composition)
}

const (
	shimsOutputEnvironment  = "OMNIVIEW_SHIMS_OUTPUT_DIRECTORY"
	shimsSourceEnvironment  = "OMNIVIEW_SHIMS_SOURCE_DIRECTORY"
	workerOutputEnvironment = "OMNIVIEW_YAML_WORKER_OUTPUT_FILE"
)

// earlierOutput is a tracked output that a build writes beside its dist in a
// checkout that still holds its generator: the Vite plugin's shims (before
// 0.37.1) and the host's YAML worker (before 0.37). Built without a stage it
// would be a change of the person's.
type earlierOutput struct {
	producer    devoutputs.Producer
	target      string
	environment func(stage string) []string
}

func (n BuildNode) earlierOutput() *earlierOutput {
	var generator string
	var output earlierOutput
	switch n.ID {
	case vitePluginNode:
		generator = "scripts/generate-shims.ts"
		target := filepath.Join(n.Directory, "shims")
		output = earlierOutput{producer: devoutputs.Shims, target: target, environment: func(stage string) []string {
			return []string{shimsOutputEnvironment + "=" + stage, shimsSourceEnvironment + "=" + target}
		}}
	case hostFrontendNode:
		generator = "scripts/bundle-yaml-worker.mjs"
		target := filepath.Join(n.Directory, "ui", "providers", "monaco", "yaml.worker.bundle.js")
		output = earlierOutput{producer: devoutputs.YAMLWorker, target: target, environment: func(stage string) []string {
			return []string{workerOutputEnvironment + "=" + filepath.Join(stage, filepath.Base(target))}
		}}
	default:
		return nil
	}
	if info, err := os.Lstat(filepath.Join(n.Directory, filepath.FromSlash(generator))); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	return &output
}

// buildJavaScript typechecks and builds one package into exclusive staged
// outputs (dist, and what an earlier checkout still generates beside it) and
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
	dist, err := devoutputs.Prepare(ctx, g.workspace.ResolvedWorkspace, n.Directory, devoutputs.Distribution)
	if err != nil {
		return err
	}
	stages = append(stages, dist)
	environment := append([]string{}, writer.Environment...)
	environment = append(environment, "OMNIVIEW_BUILD_OUTPUT_DIRECTORY="+dist.Directory)
	earlier := n.earlierOutput()
	if earlier != nil {
		stage, prepareErr := devoutputs.Prepare(ctx, g.workspace.ResolvedWorkspace, n.Directory, earlier.producer)
		if prepareErr != nil {
			return prepareErr
		}
		stages = append(stages, stage)
		environment = append(environment, earlier.environment(stage.Directory)...)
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
	if earlier != nil {
		if err = requireProducerFiles(stages[1].Directory); err != nil {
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
		if earlier != nil {
			digest += ";" + string(earlier.producer) + "=" + stages[1].PublicationDigest()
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
