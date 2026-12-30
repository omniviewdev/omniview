package devworkspace

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/omniviewdev/omniview/internal/devcompose"
	"github.com/omniviewdev/omniview/internal/devcontract"
	"github.com/omniviewdev/omniview/internal/devcontrol"
	"github.com/omniviewdev/omniview/internal/devoutputs"
	"github.com/omniviewdev/omniview/internal/devsession"
	"github.com/omniviewdev/omniview/internal/themepack"
	sdkconfig "github.com/omniviewdev/plugin-sdk/pkg/config"
	sdktypes "github.com/omniviewdev/plugin-sdk/pkg/types"
)

const (
	nativeDarwinOS = "darwin"
)

const nativeLaunchMode = "native"

type childOutput struct {
	mu     sync.Mutex
	text   string
	output io.Writer
}

func (w *childOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.text += string(p)
	if len(w.text) > 128<<10 {
		w.text = w.text[len(w.text)-(128<<10):]
	}
	if w.output != nil {
		return w.output.Write(p)
	}
	return len(p), nil
}
func (w *childOutput) contains(value string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return strings.Contains(w.text, value)
}

var errOwnedBindFailure = errors.New("owned listener reported its exact assigned port bind failure")

func (w *childOutput) failedBind(port int) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	needle := strconv.Itoa(port)
	for _, line := range strings.Split(strings.ToLower(w.text), "\n") {
		failure := strings.Contains(line, "address already in use") || strings.Contains(line, "eaddrinuse") || strings.Contains(line, "already in use")
		if !failure {
			continue
		}
		for _, field := range strings.FieldsFunc(line, func(r rune) bool { return r < '0' || r > '9' }) {
			if field == needle {
				return true
			}
		}
	}
	return false
}

func (s *workspaceSupervisor) reserve(ctx context.Context, role string) (devsession.Lease, error) {
	if lease, ok := s.leases[role]; ok {
		return lease, nil
	}
	key := devsession.ServiceKey{WorkspaceID: s.workspace.Manifest.WorkspaceID, Role: role}
	lease, err := s.registry.Reserve(ctx, devsession.LeaseRequest{Key: key, Owner: s.owner, Strict: s.workspace.Manifest.Ports.Policy == "strict", Override: s.workspace.Manifest.Ports.Overrides[role]})
	if err == nil {
		s.leases[role] = lease
	}
	return lease, err
}
func (s *workspaceSupervisor) retryBind(ctx context.Context, role string, lease devsession.Lease) (devsession.Lease, error) {
	if err := s.registry.BindFailed(ctx, lease.Key, s.generation, lease.Port); err != nil {
		return lease, err
	}
	next, err := s.registry.Reallocate(ctx, lease.Key, s.generation)
	if err == nil {
		s.leases[role] = next
	}
	return next, err
}
func (s *workspaceSupervisor) addChild(role string, child *ownedChild) {
	s.mu.Lock()
	s.children[role] = child
	if role == managedHostTarget {
		s.lastHost = child
		if s.hostCaptureReady != nil {
			close(s.hostCaptureReady)
		}
	}
	s.mu.Unlock()
}
func (s *workspaceSupervisor) launch(ctx context.Context) error {
	deadline, cancel := context.WithTimeout(ctx, s.options.Timeout)
	defer cancel()
	cache, err := prepareWorkspaceBuildCache(deadline, s.workspace, s.manager.options.Home, s.generation)
	if err != nil {
		return err
	}
	s.goBuildCache = cache
	initialChange := WatchChange{Nodes: []string{"host-backend"}}
	if err := s.beginFeedback(deadline, initialChange); err != nil {
		return err
	}
	// Seeding precedes A11's stopped-profile root lock, which may create .lock.
	// Never remove an existing lock inode or replace initialized state to seed.
	if err := s.seed(deadline); err != nil {
		return err
	}
	s.setPhase("linking", nil)
	graph, err := s.graph(deadline)
	if err != nil {
		return err
	}
	s.graphInstance = graph
	graph.rebuildEmbeddedFrontend = !s.options.LiveFrontend
	graph.liveBrowser = s.options.LiveFrontend && s.options.Mode == browserMode
	s.setPhase("building", nil)
	if err = graph.Bootstrap(deadline); err != nil {
		return err
	}
	hostSource, err := s.workspace.RepositoryPath("omniview")
	if err != nil {
		return err
	}
	if _, err = devcompose.Installed(s.workspace.ResolvedWorkspace, hostSource); err != nil {
		return fmt.Errorf("supervisor preparation did not complete the aggregate install and recursive peer transaction: %w", err)
	}
	if s.options.LiveFrontend && s.options.Mode == nativeLaunchMode {
		if err = graph.trackEmbeddedConsent(hostSource); err != nil {
			return err
		}
	}
	if s.options.LiveFrontend {
		s.setPhase("starting-frontend", nil)
		if err = s.startVite(deadline); err != nil {
			return err
		}
	}
	s.setPhase("starting-host", nil)
	if err = s.startHost(deadline); err != nil {
		return err
	}
	s.setPhase("starting-plugins", nil)
	if err = s.startPlugins(deadline); err != nil {
		return err
	}
	s.noteLaunchWait("host-control")
	client, descriptor, err := ConnectWorkspaceControl(deadline, s.workspace, s.manager.options.Home, s.generation)
	if err != nil {
		return err
	}
	client.Close()
	s.noteLaunchWait("host-identity")
	s.mu.Lock()
	host := s.children[managedHostTarget]
	if host == nil || descriptor.Process != host.identity {
		s.mu.Unlock()
		return devcontract.Fail(workspaceConflictExit, "stale_target", "final ready descriptor is not the exact captured host child")
	}
	s.status.Instance = &descriptor
	s.mu.Unlock()
	s.noteLaunchWait("")
	if err := s.commitFeedback(deadline, initialChange); err != nil {
		return err
	}
	s.startSourceWatcher(ctx)
	s.monitorChildren(ctx)
	return nil
}

func (s *workspaceSupervisor) monitorChildren(ctx context.Context) {
	s.mu.Lock()
	children := map[string]*ownedChild{}
	for role, child := range s.children {
		children[role] = child
	}
	s.mu.Unlock()
	for role, child := range children {
		role, child := role, child
		child.monitorOnce.Do(func() {
			go func() {
				select {
				case <-ctx.Done():
					return
				case <-child.done:
				}
				// Replacement and removal use the same authority. Recheck the
				// exact handle after joining either operation.
				if err := s.runMu.LockContext(ctx); err != nil {
					return
				}
				defer s.runMu.Unlock()
				s.mu.Lock()
				current := s.children[role] == child
				_, exited := s.exitedServiceLocked()
				confirmed := child.nativeQuit && exited == child && s.status.Phase == buildReadyPhase && s.status.Instance != nil &&
					s.status.Instance.Process == child.identity && child.identity.Generation == s.generation &&
					child.identity.WorkspaceID == s.workspace.Manifest.WorkspaceID
				s.mu.Unlock()
				child.mu.Lock()
				stopping := child.stopping
				child.mu.Unlock()
				if !current || stopping || s.sessionCanceled() {
					return
				}
				if role == managedHostTarget && confirmed && s.options.Mode == nativeLaunchMode && child.outcome().kind == "clean" {
					s.requestRetirement(nil)
					return
				}
				s.requestRetirement(s.childFailure(role, child))
			}()
		})
	}
}

func (s *workspaceSupervisor) startVite(ctx context.Context) error {
	if err := s.checkFeedback(); err != nil {
		return err
	}
	host, err := s.workspace.RepositoryPath("omniview")
	if err != nil {
		return err
	}
	composition, err := devcompose.Installed(s.workspace.ResolvedWorkspace, host)
	if err != nil {
		return err
	}
	node, script, err := resolveViteCommand(ctx, host)
	if err != nil {
		return err
	}
	lease, err := s.reserve(ctx, viteServiceRole)
	if err != nil {
		return err
	}
	allowed, err := s.graphInstance.ViteEnvironment()
	if err != nil {
		return err
	}
	for {
		// Resolve the environment before opening the output writer: a failure
		// here must not leave an unfinished Vite output transaction behind.
		baseEnvironment, err := s.environment()
		if err != nil {
			return err
		}
		writer, err := devoutputs.BeginVite(ctx, s.workspace.ResolvedWorkspace, host)
		if err != nil {
			return err
		}
		env := append(baseEnvironment, allowed...)
		if s.kitHMREnabled() {
			env = append(env, kitHMREnvironment+"=1")
		}
		env = append(env, devcompose.RootEnvironment+"="+composition.Root, "WAILS_VITE_PORT="+strconv.Itoa(lease.Port))
		env = append(env, writer.Environment...)
		output := &childOutput{output: s.output}
		child, err := startOwnedChild(s.childContext, host, env, output, devsession.ProcessOwner{WorkspaceID: s.workspace.Manifest.WorkspaceID, Generation: s.generation, Role: viteServiceRole, Source: host}, func() error { return writer.Finish(context.WithoutCancel(ctx)) }, node, script, "--host", "127.0.0.1", "--port", strconv.Itoa(lease.Port), "--strictPort")
		if child != nil {
			s.addChild(viteServiceRole, child)
		}
		if err != nil {
			return s.childStartFailure(viteServiceRole, err)
		}
		address := "http://127.0.0.1:" + strconv.Itoa(lease.Port)
		var hmrAddress string
		err = s.waitForService(ctx, viteServiceRole, child, func(ctx context.Context) error {
			s.noteLaunchWait("vite-listener")
			if output.failedBind(lease.Port) {
				return errOwnedBindFailure
			}
			// The owned strict Vite process must itself acknowledge this exact URL.
			if !output.contains(address) {
				return fmt.Errorf("owned Vite has not acknowledged its assigned URL")
			}
			s.noteLaunchWait("vite-hmr")
			hmrAddress, err = devsession.ProbeViteHMR(ctx, address)
			if err != nil {
				return err
			}
			observed, err := url.Parse(hmrAddress)
			if err != nil || observed.Host != "127.0.0.1:"+strconv.Itoa(lease.Port) {
				return fmt.Errorf("actual HMR listener differs from the owned assigned Vite port")
			}
			return nil
		})
		if err == nil {
			if err = s.registry.ConfirmBound(ctx, lease.Key, s.generation, lease.Port, child.identity); err != nil {
				return err
			}
			s.mu.Lock()
			if s.status.Services == nil {
				s.status.Services = map[string]ServiceStatus{}
			}
			s.status.Services[viteServiceRole] = ServiceStatus{URL: address, HMR: hmrAddress, Process: child.identity, Ready: true}
			s.mu.Unlock()
			s.persist()
			return nil
		}
		if stopErr := child.stop(context.Background()); stopErr != nil {
			return errors.Join(err, stopErr)
		}
		if !output.failedBind(lease.Port) {
			return err
		}
		lease, err = s.retryBind(ctx, viteServiceRole, lease)
		if err != nil {
			return err
		}
	}
}

func (s *workspaceSupervisor) waitForService(ctx context.Context, role string, child *ownedChild, probe func(context.Context) error) error {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	var last error
	for {
		select {
		case <-child.done:
			return s.childFailure(role, child)
		default:
		}
		probeContext, cancel := context.WithTimeout(ctx, 3*time.Second)
		last = probe(probeContext)
		cancel()
		if errors.Is(last, errOwnedBindFailure) {
			return last
		}
		if last == nil {
			return s.confirmServiceReady(role, child)
		}
		// A parent deadline cutting through the next attempt must not replace
		// the last completed observation. Never project raw transport errors.
		s.mu.Lock()
		if ctx.Err() == nil && !s.sessionCanceled() {
			reason := "not ready"
			if errors.Is(last, context.DeadlineExceeded) {
				reason = "probe timed out"
			}
			s.status.LastProbeFailure = s.status.WaitStage + ": " + reason
		}
		stage, previous := s.status.WaitStage, s.status.LastProbeFailure
		s.mu.Unlock()
		select {
		case <-ctx.Done():
			failure := devcontract.Fail(launchTimeoutExit, "timeout", fmt.Sprintf("%s readiness interrupted at %s; inspect private log %s", role, stage, launchPath(s.workspace, "supervisor.log")))
			if previous != "" {
				failure.Message += "; last failed check: " + previous
				failure.Details = map[string]any{"lastProbeFailure": previous, "waitStage": stage}
			}
			return errors.Join(failure, ctx.Err())
		case <-child.done:
			return s.childFailure(role, child)
		case <-ticker.C:
		}
	}
}

func (s *workspaceSupervisor) confirmServiceReady(role string, child *ownedChild) error {
	select {
	case <-child.done:
		return s.childFailure(role, child)
	default:
		s.mu.Lock()
		s.status.LastProbeFailure = ""
		if !s.sessionCanceled() {
			s.status.WaitStage = ""
		}
		s.mu.Unlock()
		return nil
	}
}

func (s *workspaceSupervisor) startHost(ctx context.Context) error {
	if err := s.checkFeedback(); err != nil {
		return err
	}
	host, err := s.workspace.RepositoryPath("omniview")
	if err != nil {
		return err
	}
	profile, err := profileFor(s.workspace, s.manager.options.Home, s.generation)
	if err != nil {
		return err
	}
	if s.unixSocketDirectory == nil {
		// Retain even a partial creation handle. Its durable intent must not
		// be adopted or discarded if publication or filesystem sync fails.
		s.unixSocketDirectory, err = devsession.CreateUnixSocketDirectory(profile.RuntimeRoot, s.owner)
		if err != nil {
			return err
		}
	} else if _, err := devsession.ReadUnixSocketDirectory(profile.RuntimeRoot, s.workspace.Manifest.WorkspaceID, s.generation, s.workspace.Root); err != nil {
		return err
	}
	browser := devsession.Lease{}
	mcp := devsession.Lease{}
	if s.options.Mode == browserMode {
		browser, err = s.reserve(ctx, browserMode)
		if err != nil {
			return err
		}
	}
	if s.options.MCP {
		mcp, err = s.reserve(ctx, "mcp")
		if err != nil {
			return err
		}
	}
	for {
		s.processMu.Lock()
		s.managedClosing = false
		s.processMu.Unlock()
		s.mu.Lock()
		s.hostCaptureReady = make(chan struct{})
		s.mu.Unlock()
		env, err := s.environment()
		if err != nil {
			return err
		}
		env = append(env, "OMNIVIEW_PROCESS_BRIDGE_ENDPOINT="+strings.TrimSuffix(s.record.Endpoint, "/v1/supervisor")+"/v1/process", "OMNIVIEW_PROCESS_BRIDGE_TOKEN_FILE="+s.record.TokenFile)
		if s.options.IsolatedPluginHome {
			env = append(env, "OMNIVIEW_SUPERVISOR_ISOLATED_PLUGIN_HOME=1")
		}
		allowed, err := s.graphInstance.ViteEnvironment()
		if err != nil {
			return err
		}
		env = append(env, allowed...)
		if !s.options.archiveRuntime() {
			pluginTools, err := s.pluginPNPMEnvironment(ctx)
			if err != nil {
				return err
			}
			env = append(env, pluginTools)
		}
		if s.options.Mode == browserMode {
			env = append(env, "WAILS_SERVER_HOST=127.0.0.1", "WAILS_SERVER_PORT="+strconv.Itoa(browser.Port))
		}
		if s.options.LiveFrontend {
			vite := s.leases[viteServiceRole]
			env = append(env, "FRONTEND_DEVSERVER_URL=http://127.0.0.1:"+strconv.Itoa(vite.Port), "WAILS_VITE_PORT="+strconv.Itoa(vite.Port))
		}
		if s.options.MCP {
			token, err := devsession.GenerateToken()
			if err != nil {
				return err
			}
			path := launchPath(s.workspace, "mcp-"+s.generation+".secret")
			if err = writeLaunchSecret(path, token); err != nil {
				if !os.IsExist(err) {
					return err
				}
				token, err = os.ReadFile(path)
				if err != nil {
					return err
				}
			}
			env = append(env, "WAILS_MCP_HOST=127.0.0.1", "WAILS_MCP_PORT="+strconv.Itoa(mcp.Port), "WAILS_MCP_TOKEN="+string(token))
		}
		if s.options.Mode == nativeLaunchMode && runtime.GOOS == nativeDarwinOS {
			relative, err := filepath.Rel(launchPath(s.workspace, "bin"), s.binary)
			if err != nil {
				return err
			}
			if err = saveLaunchJSON(launchPath(s.workspace, "native-profile.json"), nativeProfileUse{WorkspaceID: s.workspace.Manifest.WorkspaceID, Binary: filepath.Join("bin", relative), Generation: s.generation}); err != nil {
				return err
			}
		}
		output := &childOutput{output: s.output}
		if s.options.Mode == nativeLaunchMode && runtime.GOOS == nativeDarwinOS {
			if _, err = prepareNativeSnapshot(s.workspace); err != nil {
				return err
			}
		}
		if s.options.Mode == nativeLaunchMode && runtime.GOOS == "linux" {
			env, err = profile.NativeHostEnvironment(env)
			if err != nil {
				return err
			}
		}
		child, err := startOwnedChild(s.childContext, host, env, output, devsession.ProcessOwner{WorkspaceID: s.workspace.Manifest.WorkspaceID, Generation: s.generation, Role: managedHostTarget, Source: host}, nil, s.binary)
		if child != nil {
			s.addChild(managedHostTarget, child)
		}
		if err != nil {
			return s.childStartFailure(managedHostTarget, err)
		}
		target := devcontract.InstanceDescriptor{WorkspaceID: s.workspace.Manifest.WorkspaceID, InstanceID: s.workspace.Manifest.WorkspaceID, Generation: s.generation, StateRoot: s.workspace.StateRoot}
		err = s.waitForService(ctx, managedHostTarget, child, func(ctx context.Context) error {
			if s.options.Mode == browserMode && output.failedBind(browser.Port) || s.options.MCP && output.failedBind(mcp.Port) {
				return errOwnedBindFailure
			}
			s.noteLaunchWait("host-control")
			client, descriptor, err := ConnectWorkspaceControl(ctx, s.workspace, s.manager.options.Home, s.generation)
			if err != nil {
				return err
			}
			defer client.Close()
			s.noteLaunchWait("host-identity")
			if descriptor.Process != child.identity {
				return devcontract.Fail(workspaceConflictExit, "stale_target", "ready descriptor is not the exact captured host child")
			}
			s.noteLaunchWait("host-readiness")
			if s.options.Mode == browserMode {
				err = frontendDescriptorReady(descriptor, target)
			} else {
				err = hostDescriptorReady(descriptor, target)
			}
			if err != nil {
				return err
			}
			if s.options.Mode == browserMode {
				s.noteLaunchWait("browser-endpoint")
				expected := "http://127.0.0.1:" + strconv.Itoa(browser.Port)
				if descriptor.Endpoints.Browser == nil || strings.TrimSuffix(*descriptor.Endpoints.Browser, "/") != expected {
					return fmt.Errorf("host has not confirmed its actual assigned browser endpoint")
				}
				s.noteLaunchWait("browser-probe")
				if err = probeBrowser(ctx, expected, descriptor.BootIdentity()); err != nil {
					return err
				}
			}
			if s.options.MCP {
				s.noteLaunchWait("mcp-endpoint")
				expected := "http://127.0.0.1:" + strconv.Itoa(mcp.Port) + "/mcp"
				if descriptor.Endpoints.MCP == nil || *descriptor.Endpoints.MCP != expected {
					return fmt.Errorf("host has not confirmed authenticated assigned native MCP endpoint")
				}
			}
			s.mu.Lock()
			s.status.Instance = &descriptor
			s.mu.Unlock()
			return nil
		})
		if err == nil {
			if s.options.Mode == browserMode {
				if err = s.registry.ConfirmBound(ctx, browser.Key, s.generation, browser.Port, serviceIdentity(child, browserMode)); err != nil {
					return err
				}
			}
			if s.options.MCP {
				if err = s.registry.ConfirmBound(ctx, mcp.Key, s.generation, mcp.Port, serviceIdentity(child, "mcp")); err != nil {
					return err
				}
			}
			return nil
		}
		if stopErr := child.stop(context.Background()); stopErr != nil {
			return errors.Join(err, stopErr)
		}
		if cleanupErr := s.stopManagedProcesses(ctx); cleanupErr != nil {
			return cleanupErr
		}
		// Retry only the actual failed listener reported by the owned host. A generic
		// startup/controller failure never consumes a guessed alternative port.
		switch {
		case s.options.Mode == browserMode && output.failedBind(browser.Port):
			browser, err = s.retryBind(ctx, browserMode, browser)
		case s.options.MCP && output.failedBind(mcp.Port):
			mcp, err = s.retryBind(ctx, "mcp", mcp)
		default:
			return err
		}
		if err != nil {
			return err
		}
		if profile, e := profileFor(s.workspace, s.manager.options.Home, s.generation); e == nil {
			if store, e := devsession.OpenDiscoveryStore(profile.RuntimeRoot); e == nil {
				_ = store.Remove(ctx, s.workspace.Manifest.WorkspaceID, s.generation)
			}
		}
	}
}
func serviceIdentity(child *ownedChild, role string) devcontract.ProcessIdentity {
	identity := child.identity
	identity.Role = role
	return identity
}
func probeBrowser(ctx context.Context, address string, expected devcontract.BootIdentity) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/", nil)
	if err != nil {
		return err
	}
	transport := &http.Transport{Proxy: nil}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 3 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return err
	}
	document := string(body)
	marker := "window.__OMNIVIEW_INSTANCE__="
	start := strings.Index(document, marker)
	if response.StatusCode != 200 || start < 0 {
		return fmt.Errorf("browser document has no actual boot identity")
	}
	start += len(marker)
	end := strings.Index(document[start:], ";</script>")
	var actual devcontract.BootIdentity
	if end < 0 || json.Unmarshal([]byte(document[start:start+end]), &actual) != nil || actual != expected {
		return fmt.Errorf("browser document boot identity differs from selected workspace generation")
	}
	return nil
}
func controlMutation(ctx context.Context, client *devcontrol.Client, operation string, params any, timeout time.Duration) (devcontract.Response, error) {
	response, err := client.Call(ctx, operation, params)
	if err != nil {
		return response, err
	}
	if response.Status == "accepted" || response.Status == "running" {
		if response.OperationID == "" {
			return response, fmt.Errorf("accepted operation has no operation identity")
		}
		return client.Wait(ctx, response.OperationID, timeout)
	}
	return response, nil
}

// Resolve selected owners before consumers, without selecting or starting connections.
func managedPluginStartupOrder(workspace *Workspace) ([]devcontract.Plugin, error) {
	plugins := workspace.Manifest.Plugins
	selected := make(map[string]int, len(plugins))
	nodes := make([]struct {
		requires *sdkconfig.RequiresSpec
		state    uint8
	}, len(plugins))
	for index, plugin := range plugins {
		path, err := workspace.RepositoryPath(plugin.RepositoryID)
		if err != nil {
			return nil, err
		}
		metadata, err := themepack.LoadPluginMetadata(path)
		if err != nil {
			return nil, fmt.Errorf("managed plugin %s metadata: %w", plugin.ID, err)
		}
		selected[plugin.ID] = index
		nodes[index].requires = metadata.Requires
	}
	ordered := make([]devcontract.Plugin, 0, len(plugins))
	var visit func(int) error
	visit = func(index int) error {
		switch nodes[index].state {
		case 1:
			return devcontract.Fail(launchFailureExit, "plugin_dependency_cycle", "managed connection dependency cycle at "+plugins[index].ID)
		case 2:
			return nil
		}
		nodes[index].state = 1
		if requirements := nodes[index].requires; requirements != nil {
			for _, requirement := range requirements.Connections {
				if dependency, exists := selected[requirement.Plugin]; exists {
					if err := visit(dependency); err != nil {
						return err
					}
				}
			}
		}
		nodes[index].state = 2
		ordered = append(ordered, plugins[index])
		return nil
	}
	for index := range plugins {
		if err := visit(index); err != nil {
			return nil, err
		}
	}
	return ordered, nil
}
func (s *workspaceSupervisor) startPlugins(ctx context.Context) error {
	s.noteLaunchWait("plugin-metadata")
	plugins, err := managedPluginStartupOrder(&s.workspace)
	if err != nil {
		return err
	}
	if s.options.archiveRuntime() {
		return s.installPluginArchives(ctx, plugins)
	}
	s.noteLaunchWait("plugin-control")
	client, _, err := ConnectWorkspaceControl(ctx, s.workspace, s.manager.options.Home, s.generation)
	if err != nil {
		return err
	}
	defer client.Close()
	for _, plugin := range plugins {
		path, err := s.workspace.RepositoryPath(plugin.RepositoryID)
		if err != nil {
			return err
		}
		s.noteLaunchWait("plugin-link")
		if _, err = controlMutation(ctx, client, "plugin.dev.link", devcontrol.PathParams{Path: path}, s.options.Timeout); err != nil {
			return s.pluginFailure(plugin.ID, "link", workspaceError(err))
		}
		s.noteLaunchWait("plugin-readiness")
		if err = s.waitPluginReady(ctx, plugin.ID, ""); err != nil {
			return err
		}
	}
	s.noteLaunchWait("")
	s.mu.Lock()
	s.hostFrontendPort = s.leases[viteServiceRole].Port
	s.hostReplacementPending = false
	s.mu.Unlock()
	return nil
}

// installPluginArchives publishes each selected plugin as a canonical archive
// built from this launch's actual outputs and installs it through the same
// operation as plugin.install-archive. No source is linked, no Vite server is
// allocated and no dependency watcher exists in this runtime.
func (s *workspaceSupervisor) installPluginArchives(ctx context.Context, plugins []devcontract.Plugin) error {
	if s.graphInstance == nil {
		return devcontract.Fail(launchFailureExit, "archive_not_ready", "archive runtime has no owned build graph")
	}
	client, _, err := ConnectWorkspaceControl(ctx, s.workspace, s.manager.options.Home, s.generation)
	if err != nil {
		return err
	}
	defer client.Close()
	cohort := make(map[string]ArchivePluginStatus, len(plugins))
	for _, plugin := range plugins {
		s.noteLaunchWait("archive-publish")
		path, receipt, err := s.graphInstance.PublishPluginArchive(ctx, plugin)
		if err != nil {
			return fmt.Errorf("archive plugin %s: %w", plugin.ID, err)
		}
		s.noteLaunchWait("archive-install")
		response, err := controlMutation(ctx, client, "plugin.install-archive", devcontrol.PathParams{Path: path}, s.options.Timeout)
		if err != nil {
			return fmt.Errorf("archive plugin %s install: %w", plugin.ID, err)
		}
		if response.Status != "succeeded" {
			return devcontract.Fail(launchFailureExit, "archive_install_failed", fmt.Sprintf("archive plugin %s install operation ended %q", plugin.ID, response.Status))
		}
		receipt.OperationID = response.OperationID
		s.noteLaunchWait("archive-readiness")
		if err = s.waitArchivePluginReady(ctx, client, plugin.ID); err != nil {
			return err
		}
		cohort[plugin.ID] = receipt
	}
	s.noteLaunchWait("")
	s.mu.Lock()
	s.status.ArchivePlugins = cohort
	s.hostReplacementPending = false
	s.mu.Unlock()
	s.persist()
	return nil
}

func readArchivePluginInfo(ctx context.Context, client *devcontrol.Client, id string) (sdktypes.PluginInfo, error) {
	var info sdktypes.PluginInfo
	response, err := client.Call(ctx, "plugin.get", devcontrol.PluginParams{ID: id})
	if err != nil {
		return info, err
	}
	err = json.Unmarshal(response.Result, &info)
	return info, err
}

func (s *workspaceSupervisor) waitArchivePluginReady(ctx context.Context, client *devcontrol.Client, id string) error {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		info, err := readArchivePluginInfo(ctx, client, id)
		if err != nil {
			return err
		}
		ready, err := archivePluginReady(info)
		if err != nil {
			return err
		}
		if ready {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("archive plugin %s was not ready (phase %q): %w", id, info.Phase, ctx.Err())
		case <-ticker.C:
		}
	}
}
func (s *workspaceSupervisor) pluginState(ctx context.Context, id string) (devcontrol.DevState, error) {
	client, _, err := ConnectWorkspaceControl(ctx, s.workspace, s.manager.options.Home, s.generation)
	if err != nil {
		return devcontrol.DevState{}, err
	}
	defer client.Close()
	return readPluginState(ctx, client, id)
}

func readPluginState(ctx context.Context, client *devcontrol.Client, id string) (devcontrol.DevState, error) {
	var state devcontrol.DevState
	response, err := client.Call(ctx, "plugin.dev.status", devcontrol.PluginParams{ID: id})
	if err != nil {
		return state, err
	}
	err = json.Unmarshal(response.Result, &state)
	return state, err
}

// Host control projects typed failures before transmission. Preserve that
// code and its public details without passing through raw transport errors.
func (s *workspaceSupervisor) pluginFailure(id, stage string, cause *devcontract.Error) *devcontract.Error {
	if stage == "" {
		stage = "readiness"
	}
	var failure *devcontract.Error
	if cause == nil {
		failure = devcontract.Fail(supervisorPluginFailureExitCode, "plugin_not_ready", "plugin is not ready")
	} else {
		failure = workspaceError(cause)
		if failure.Code == "launch_failed" {
			failure.Message = "plugin control failed"
		}
	}
	log := launchPath(s.workspace, "supervisor.log")
	failure.Message = fmt.Sprintf("managed plugin %s (%s): %s; inspect private log %s", id, stage, failure.Message, log)
	const pluginDetailCount = 3
	details := make(map[string]any, len(failure.Details)+pluginDetailCount)
	maps.Copy(details, failure.Details)
	details["pluginID"], details["pluginStage"], details["logPath"] = id, stage, log
	failure.Details = details
	return failure
}

func (s *workspaceSupervisor) waitPluginReady(ctx context.Context, id, generation string) error {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		state, err := s.pluginState(ctx, id)
		if err != nil {
			return s.pluginFailure(id, "status", workspaceError(err))
		}
		if generation != "" && state.Generation != generation {
			return devcontract.Fail(workspaceConflictExit, "stale_target", "managed plugin generation changed during readiness wait")
		}
		if stage := devcontract.FailedReadinessStage(state.BuildStatus, state.ViteStatus, state.RPCStatus, state.ControllerStatus); state.LastError != nil || stage != "" {
			return s.pluginFailure(id, stage, state.LastError)
		}
		if state.Ready && state.Generation != "" {
			return nil
		}
		select {
		case <-ctx.Done():
			return s.pluginFailure(id, "readiness", workspaceError(ctx.Err()))
		case <-ticker.C:
		}
	}
}

type remoteManagedBuild struct{ s *workspaceSupervisor }

func (r remoteManagedBuild) SetDependencyWatching(id, generation string, enabled bool) error {
	ctx, cancel := context.WithTimeout(r.s.sessionContext, 30*time.Second)
	defer cancel()
	client, _, err := ConnectWorkspaceControl(ctx, r.s.workspace, r.s.manager.options.Home, r.s.generation)
	if err != nil {
		return err
	}
	defer client.Close()
	_, err = controlMutation(ctx, client, "plugin.dev.dependencies", devcontrol.DependenciesParams{ID: id, Generation: generation, Enabled: enabled}, 30*time.Second)
	return err
}
func (r remoteManagedBuild) RebuildPluginGeneration(ctx context.Context, id, generation string) error {
	client, _, err := ConnectWorkspaceControl(ctx, r.s.workspace, r.s.manager.options.Home, r.s.generation)
	if err != nil {
		return err
	}
	defer client.Close()
	_, err = controlMutation(ctx, client, "plugin.dev.rebuild", devcontrol.RebuildParams{ID: id, Generation: generation}, r.s.options.Timeout)
	return err
}
func (s *workspaceSupervisor) watchHooks() WatchHooks {
	return WatchHooks{BeginFeedback: s.beginFeedback, CommitFeedback: s.commitFeedback, Managed: remoteManagedBuild{s: s}, Generations: func(ctx context.Context) (map[string]string, error) {
		generations := map[string]string{}
		for _, plugin := range s.workspace.Manifest.Plugins {
			state, err := s.pluginState(ctx, plugin.ID)
			if err != nil {
				return nil, err
			}
			// A08 has no Go watcher for frontend-only or stopped instances.
			// Keep capability readiness separate from dependency ownership.
			if state.Mode != "managed" || state.BuildStatus == "n/a" {
				continue
			}
			if state.Generation == "" {
				return nil, fmt.Errorf("managed plugin has no current generation")
			}
			generations[plugin.ID] = state.Generation
		}
		return generations, nil
	}, WaitPluginReady: s.waitPluginReady, HostRebuildAndWait: func(ctx context.Context, request HostBuildRequest) (map[string]bool, error) {
		if err := s.runMu.LockContext(ctx); err != nil {
			return nil, err
		}
		defer s.runMu.Unlock()
		if err := s.replaceHost(ctx, &request); err != nil {
			return nil, err
		}
		s.monitorChildren(s.sessionContext)
		ready := map[string]bool{}
		for _, plugin := range s.workspace.Manifest.Plugins {
			ready[plugin.ID] = true
		}
		return ready, nil
	}, RefreshConsumers: func(ctx context.Context, change WatchChange) error {
		if err := s.runMu.LockContext(ctx); err != nil {
			return err
		}
		defer s.runMu.Unlock()
		hostRebuilt := feedbackReplacesHost(change)
		if !hostRebuilt && !feedbackRestartsConsumers(change) {
			// Source-only host/plugin components and CSS retain their existing
			// Vite document and Fast Refresh state; no Node restart is needed.
			return nil
		}
		s.mu.Lock()
		hostFrontendPort := s.hostFrontendPort
		hostReplacementPending := s.hostReplacementPending
		s.mu.Unlock()
		frontendRebindPending := s.options.LiveFrontend && (hostReplacementPending || hostFrontendPort != s.leases[viteServiceRole].Port)
		// Embedded host replacement already restarted the selected plugins and
		// awaited their actual readiness. Do not restart those consumers twice.
		// Pending replacements own plugin startup and may have no live host
		// control endpoint after an earlier failed launch.
		if !frontendRebindPending && (s.options.LiveFrontend || !hostRebuilt) {
			if err := s.refreshManagedConsumers(ctx, change); err != nil {
				return err
			}
		}
		restartVite := change.RestartHostVite
		if restartVite && change.verifiedKitReuse && !hostRebuilt && !frontendRebindPending && len(change.RestartPlugins) == 0 {
			restartVite = !s.prepareKitHMR(ctx)
		}
		if s.options.LiveFrontend && (hostRebuilt || restartVite || frontendRebindPending) {
			if err := s.restartFrontend(ctx); err != nil {
				return err
			}
			if hostReplacementPending || s.leases[viteServiceRole].Port != hostFrontendPort {
				if err := s.replaceHost(ctx, nil); err != nil {
					return err
				}
			}
		}
		s.monitorChildren(s.sessionContext)
		client, descriptor, err := ConnectWorkspaceControl(ctx, s.workspace, s.manager.options.Home, s.generation)
		if err != nil {
			return err
		}
		client.Close()
		s.mu.Lock()
		s.status.Instance = &descriptor
		s.mu.Unlock()
		return nil
	}}
}

func (s *workspaceSupervisor) restartFrontend(ctx context.Context) error {
	s.mu.Lock()
	old := s.children[viteServiceRole]
	s.mu.Unlock()
	if old != nil {
		if err := old.stop(ctx); err != nil {
			return err
		}
	}
	s.mu.Lock()
	if s.children[viteServiceRole] == old {
		delete(s.children, viteServiceRole)
	}
	s.mu.Unlock()
	if err := s.releaseRole(ctx, viteServiceRole); err != nil {
		return err
	}
	return s.startVite(ctx)
}

// replaceHost runs under runMu. Both compiled replacements and frontend
// rebindings retain the same disposal, lease, discovery, and readiness ordering.
func (s *workspaceSupervisor) replaceHost(ctx context.Context, build *HostBuildRequest) error {
	s.mu.Lock()
	s.hostReplacementPending = true
	s.mu.Unlock()
	if err := s.stopManagedPlugins(ctx); err != nil {
		return err
	}
	if err := s.stopManagedProcesses(ctx); err != nil {
		return err
	}
	s.mu.Lock()
	old := s.children[managedHostTarget]
	s.status.Instance = nil
	s.mu.Unlock()
	if old != nil {
		if err := old.stop(ctx); err != nil {
			return err
		}
	}
	s.mu.Lock()
	if s.children[managedHostTarget] == old {
		delete(s.children, managedHostTarget)
	}
	s.mu.Unlock()
	if err := s.stopManagedProcesses(ctx); err != nil {
		return err
	}
	if err := s.releaseRole(ctx, browserMode); err != nil {
		return err
	}
	if err := s.releaseRole(ctx, "mcp"); err != nil {
		return err
	}
	if err := s.clearHostDiscovery(ctx); err != nil {
		return err
	}
	if build != nil {
		if err := s.buildHost(ctx, *build); err != nil {
			return err
		}
	}
	if err := s.startHost(ctx); err != nil {
		return err
	}
	return s.startPlugins(ctx)
}

func (s *workspaceSupervisor) releaseRole(ctx context.Context, role string) error {
	lease, exists := s.leases[role]
	if !exists {
		return nil
	}
	if err := s.registry.Release(ctx, lease.Key, s.generation); err != nil {
		return err
	}
	delete(s.leases, role)
	return nil
}

func (s *workspaceSupervisor) clearHostDiscovery(ctx context.Context) error {
	profile, err := profileFor(s.workspace, s.manager.options.Home, s.generation)
	if err != nil {
		return err
	}
	store, err := devsession.OpenDiscoveryStore(profile.RuntimeRoot)
	if err != nil {
		return err
	}
	return store.Remove(ctx, s.workspace.Manifest.WorkspaceID, s.generation)
}

func (s *workspaceSupervisor) refreshManagedConsumers(ctx context.Context, change WatchChange) error {
	if len(change.RestartPlugins) == 0 {
		return nil
	}
	client, _, err := ConnectWorkspaceControl(ctx, s.workspace, s.manager.options.Home, s.generation)
	if err != nil {
		return err
	}
	defer client.Close()
	for _, plugin := range s.workspace.Manifest.Plugins {
		if !change.RestartPlugins[plugin.ID] {
			continue
		}
		response, restartErr := controlMutation(ctx, client, "plugin.dev.restart", devcontrol.PluginParams{ID: plugin.ID}, s.options.Timeout)
		if restartErr != nil {
			return restartErr
		}
		var restarted devcontrol.DevState
		if err = json.Unmarshal(response.Result, &restarted); err != nil || restarted.ID != plugin.ID || restarted.Generation == "" {
			return devcontract.Fail(workspaceConflictExit, "stale_target", "managed restart did not identify the new generation for "+plugin.ID)
		}
		if err = s.waitPluginReady(ctx, plugin.ID, restarted.Generation); err != nil {
			return err
		}
		// The replacement owns a new Go watcher. The hold applied before
		// publication covered only the retired generation.
		if s.options.Watch && restarted.Mode == supervisorManagedMode && restarted.BuildStatus != "n/a" {
			params := devcontrol.DependenciesParams{ID: plugin.ID, Generation: restarted.Generation, Enabled: false}
			if _, err = controlMutation(ctx, client, "plugin.dev.dependencies", params, s.options.Timeout); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *workspaceSupervisor) pluginPNPMEnvironment(ctx context.Context) (string, error) {
	type command struct {
		Program       string   `json:"program"`
		Args          []string `json:"args"`
		Source        string   `json:"source"`
		WorkspaceRoot string   `json:"workspaceRoot"`
		Version       string   `json:"version"`
	}
	commands := map[string]command{}
	for _, plugin := range s.workspace.Manifest.Plugins {
		for _, node := range s.graphInstance.Nodes {
			if node.ID != "plugin-ui:"+plugin.ID {
				continue
			}
			composition, err := devcompose.Installed(s.workspace.ResolvedWorkspace, node.Directory)
			if err != nil {
				return "", err
			}
			program, args, err := s.graphInstance.PNPMCommand(ctx, node.PNPMVersion)
			if err != nil {
				return "", err
			}
			source, err := s.workspace.RepositoryPath(plugin.RepositoryID)
			if err != nil {
				return "", err
			}
			commands[plugin.ID] = command{Program: program, Args: args, Source: source, WorkspaceRoot: composition.Root, Version: composition.Version}
		}
	}
	encoded, err := json.Marshal(commands)
	if err != nil {
		return "", err
	}
	return "OMNIVIEW_PLUGIN_PNPM_COMMANDS=" + string(encoded), nil
}

func (s *workspaceSupervisor) stopManagedPlugins(ctx context.Context) error {
	s.mu.Lock()
	host := s.children[managedHostTarget]
	last := s.lastHost
	s.mu.Unlock()
	if host == nil {
		if last != nil {
			select {
			case <-last.done:
				return nil
			default:
			}
		}
		return devcontract.Fail(workspaceConflictExit, "process_conflict", "no stopped owned host is available for replacement")
	}
	select {
	case <-host.done:
		return nil
	default:
	}
	client, descriptor, err := ConnectWorkspaceControl(ctx, s.workspace, s.manager.options.Home, s.generation)
	if err != nil {
		return err
	}
	defer client.Close()
	if descriptor.Process != host.identity {
		return devcontract.Fail(workspaceConflictExit, "stale_target", "plugin stop requires the exact captured host child")
	}
	for _, plugin := range s.workspace.Manifest.Plugins {
		if _, err = controlMutation(ctx, client, "plugin.dev.stop", devcontrol.PluginParams{ID: plugin.ID}, 30*time.Second); err != nil {
			return err
		}
	}
	return nil
}
