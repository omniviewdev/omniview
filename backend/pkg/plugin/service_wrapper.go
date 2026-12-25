package plugin

import (
	"context"
	"errors"

	"github.com/omniviewdev/omniview/backend/pkg/plugin/rail"
	"github.com/omniviewdev/omniview/backend/pkg/plugin/registry"
	plugintypes "github.com/omniviewdev/omniview/backend/pkg/plugin/types"
	"github.com/omniviewdev/omniview/internal/keycustody"
	"github.com/omniviewdev/plugin-sdk/pkg/config"
)

// ServiceWrapper exposes only the frontend-safe methods of plugin.Manager.
// Internal methods (SetDevServerChecker, SetPluginLogManager, HandlePluginCrash,
// Initialize, Run, Shutdown) are excluded to avoid binding warnings from
// interface/function-type parameters.
type ServiceWrapper struct {
	Mgr                      Manager
	AuthorizePrivateRegistry func(context.Context) bool
	AuthorizeLocalInstall    func(context.Context) bool
	// ApproveInstall asks the person before a package file is installed. A host without it installs none.
	ApproveInstall InstallApproval
	// AuthorizeMainWindow says whether the caller is the main window. A host without it has none.
	AuthorizeMainWindow func(context.Context) bool
	// PrepareEnd asks the person about the operations that the end of a plugin's process would cut off, and stops them. An error means that
	// it must not end; the returned function follows the end. verb starts the question and do ends its command. Nil asks nothing.
	PrepareEnd func(ctx context.Context, pluginID, verb, do string) (func(), error)
}

func (s *ServiceWrapper) prepareEnd(ctx context.Context, pluginID, verb, do string) (func(), error) {
	if s.PrepareEnd == nil {
		return func() {}, nil
	}
	return s.PrepareEnd(ctx, pluginID, verb, do)
}

func (s *ServiceWrapper) permitsPrivateRegistry(ctx context.Context) bool {
	return s.AuthorizePrivateRegistry != nil && s.AuthorizePrivateRegistry(ctx)
}

// The legacy host has no registry directory or per-window caller policy.
func (s *ServiceWrapper) localAccess(ctx context.Context) bool {
	return s.AuthorizePrivateRegistry == nil || s.AuthorizePrivateRegistry(ctx)
}

func (s *ServiceWrapper) allowLocalInstall(ctx context.Context) bool {
	return s.localAccess(ctx) || (s.AuthorizeLocalInstall != nil && s.AuthorizeLocalInstall(ctx))
}

var errPersonOnly = errors.New("Only Omniview's own window can do this.") //nolint:revive,staticcheck // Shown as a complete instruction to the caller.

var errLocalInstallOnly = errors.New("Installing from this computer requires a local Omniview window or loopback tool.") //nolint:revive,staticcheck // Shown as a complete instruction to the caller.
// A window's page, and so a plugin's, never names a path to install from: the person picks in the host's own dialog. A path is a first-party tool's to give.
func (s *ServiceWrapper) allowPath(ctx context.Context) bool {
	return s.AuthorizeLocalInstall != nil && s.AuthorizeLocalInstall(ctx)
}

var errPathInstall = errors.New("Omniview installs no plugin from a path that a window names. Choose the file or folder in the Plugins page.") //nolint:revive,staticcheck // Shown as a complete instruction to the caller.

type inventoryAudience struct{ local bool }

func (a inventoryAudience) info(info plugintypes.PluginInfo, err error) (plugintypes.PluginInfo, error) {
	if !a.local {
		p := &info.ArchiveProvenance
		p.RegistryID, p.RegistryName, p.RegistryURL = "", "", ""
	}
	return info, err
}

func (s *ServiceWrapper) SetPluginEnabled(ctx context.Context, id string, enabled bool) (plugintypes.PluginInfo, error) {
	if !enabled {
		release, err := s.prepareEnd(ctx, id, "Disable plugin", "disable")
		if err != nil {
			return plugintypes.PluginInfo{}, err
		}
		defer release()
	}
	return (inventoryAudience{s.localAccess(ctx)}).info(s.Mgr.SetPluginEnabled(id, enabled))
}
func (s *ServiceWrapper) InstallInDevMode(ctx context.Context) (*config.PluginMeta, error) {
	if !s.allowLocalInstall(ctx) {
		return nil, errLocalInstallOnly
	}
	return s.Mgr.InstallInDevMode()
}
func (s *ServiceWrapper) InstallDevPluginFromPath(ctx context.Context, path string) (plugintypes.PluginInfo, error) {
	if !s.allowLocalInstall(ctx) {
		return plugintypes.PluginInfo{}, errLocalInstallOnly
	}
	if !s.allowPath(ctx) {
		return plugintypes.PluginInfo{}, errPathInstall
	}
	return s.Mgr.InstallDevPluginFromPath(path)
}
func (s *ServiceWrapper) UnlinkDevPlugin(ctx context.Context, id string) (plugintypes.PluginInfo, error) {
	release, err := s.prepareEnd(ctx, id, "Unlink plugin", "unlink")
	if err != nil {
		return plugintypes.PluginInfo{}, err
	}
	defer release()
	return (inventoryAudience{s.localAccess(ctx)}).info(s.Mgr.UnlinkDevPlugin(id))
}
func (s *ServiceWrapper) InstallFromPathPrompt(ctx context.Context) (*config.PluginMeta, error) {
	if !s.allowLocalInstall(ctx) {
		return nil, errLocalInstallOnly
	}
	return s.Mgr.InstallFromPathPrompt(ctx, s.ApproveInstall)
}
func (s *ServiceWrapper) InstallPluginFromPath(ctx context.Context, path string) (*config.PluginMeta, error) {
	if !s.allowLocalInstall(ctx) {
		return nil, errLocalInstallOnly
	}
	if !s.allowPath(ctx) {
		return nil, errPathInstall
	}
	return s.Mgr.InstallPluginFromPath(path)
}
func (s *ServiceWrapper) InstallPluginVersion(ctx context.Context, pluginID, version string) (*config.PluginMeta, error) {
	release, err := s.prepareEnd(ctx, pluginID, "Update plugin", "update")
	if err != nil {
		return nil, err
	}
	defer release()
	if pm, ok := s.Mgr.(*pluginManager); ok {
		return pm.installPluginVersion(pluginID, version, s.permitsPrivateRegistry(ctx), keycustody.ByAPerson())
	}
	return s.Mgr.InstallPluginVersion(pluginID, version)
}
func (s *ServiceWrapper) InstallRegistryRelease(ctx context.Context, pluginID string, selection RegistryRelease) (*config.PluginMeta, error) {
	release, err := s.prepareEnd(ctx, pluginID, "Update plugin", "update")
	if err != nil {
		return nil, err
	}
	defer release()
	if pm, ok := s.Mgr.(*pluginManager); ok {
		return pm.installRegistryRelease(pluginID, selection, s.permitsPrivateRegistry(ctx), keycustody.ByAPerson())
	}
	return s.Mgr.InstallRegistryRelease(pluginID, selection)
}
func (s *ServiceWrapper) PickNewLocalPlugin(ctx context.Context) (*LocalPluginPreview, error) {
	if !s.allowLocalInstall(ctx) {
		return nil, errLocalInstallOnly
	}
	return s.Mgr.PickNewLocalPlugin()
}
func (s *ServiceWrapper) InstallNewLocalPlugin(ctx context.Context, token string) error {
	if !s.allowLocalInstall(ctx) {
		return errLocalInstallOnly
	}
	return s.Mgr.InstallNewLocalPlugin(token)
}
func (s *ServiceWrapper) LoadPlugin(ctx context.Context, id string, opts *LoadPluginOptions) (plugintypes.PluginInfo, error) {
	if opts != nil && (opts.DevMode || opts.DevModePath != "") && !s.allowLocalInstall(ctx) {
		return plugintypes.PluginInfo{}, errLocalInstallOnly
	}
	if opts != nil && opts.DevModePath != "" && !s.allowPath(ctx) {
		return plugintypes.PluginInfo{}, errPathInstall
	}
	if opts == nil || !opts.DevMode {
		if err := s.Mgr.WindowLoadRefusal(id); err != nil {
			return plugintypes.PluginInfo{}, err
		}
	}
	return (inventoryAudience{s.localAccess(ctx)}).info(s.Mgr.LoadPlugin(id, opts))
}
func (s *ServiceWrapper) ReloadPlugin(ctx context.Context, id string) (plugintypes.PluginInfo, error) {
	release, err := s.prepareEnd(ctx, id, "Reload plugin", "reload")
	if err != nil {
		return plugintypes.PluginInfo{}, err
	}
	defer release()
	return (inventoryAudience{s.localAccess(ctx)}).info(s.Mgr.ReloadPlugin(id))
}
func (s *ServiceWrapper) RetryFailedPlugin(ctx context.Context, id string) (plugintypes.PluginInfo, error) {
	return (inventoryAudience{s.localAccess(ctx)}).info(s.Mgr.RetryFailedPlugin(id))
}
func (s *ServiceWrapper) UninstallPlugin(ctx context.Context, id string) (plugintypes.PluginInfo, error) {
	release, err := s.prepareEnd(ctx, id, "Uninstall plugin", "uninstall")
	if err != nil {
		return plugintypes.PluginInfo{}, err
	}
	defer release()
	return (inventoryAudience{s.localAccess(ctx)}).info(s.Mgr.UninstallPlugin(id))
}
func (s *ServiceWrapper) ResolveInterruptedInstall(ctx context.Context, id string, restore bool) (plugintypes.PluginInfo, error) {
	if !s.localAccess(ctx) {
		return plugintypes.PluginInfo{}, errPersonOnly
	}
	return (inventoryAudience{s.localAccess(ctx)}).info(s.Mgr.ResolveInterruptedInstall(id, restore))
}

// ListKeptPluginFiles names folders of this computer, and DeleteKeptPluginFiles deletes them: both are the person's own window's.
func (s *ServiceWrapper) ListKeptPluginFiles(ctx context.Context) ([]plugintypes.KeptPluginFiles, error) {
	if !s.localAccess(ctx) {
		return nil, errPersonOnly
	}
	return s.Mgr.ListKeptPluginFiles()
}
func (s *ServiceWrapper) DeleteKeptPluginFiles(ctx context.Context, id string) error {
	if !s.localAccess(ctx) {
		return errPersonOnly
	}
	return s.Mgr.DeleteKeptPluginFiles(id)
}
func (s *ServiceWrapper) GetPlugin(ctx context.Context, id string) (plugintypes.PluginInfo, error) {
	return (inventoryAudience{s.localAccess(ctx)}).info(s.Mgr.GetPlugin(id))
}
func (s *ServiceWrapper) ListPlugins(ctx context.Context) []plugintypes.PluginInfo {
	infos := s.Mgr.ListPlugins()
	audience := inventoryAudience{local: s.localAccess(ctx)}
	if !audience.local {
		for i := range infos {
			infos[i], _ = audience.info(infos[i], nil)
		}
	}
	return infos
}
func (s *ServiceWrapper) GetRailLayout() (rail.Layout, error) {
	return s.Mgr.GetRailLayout()
}
func (s *ServiceWrapper) MoveRailEntry(id, before string) (rail.Layout, error) {
	return s.Mgr.MoveRailEntry(id, before)
}
func (s *ServiceWrapper) SetRailEntryHidden(id string, hidden bool) (rail.Layout, error) {
	return s.Mgr.SetRailEntryHidden(id, hidden)
}
func (s *ServiceWrapper) GetInstalledPluginReadme(id string, revision string) (string, error) {
	return s.Mgr.GetInstalledPluginReadme(id, revision)
}
func (s *ServiceWrapper) ReadExtensionAsset(id, generation, role string) (string, error) {
	return s.Mgr.ReadExtensionAsset(id, generation, role)
}
func (s *ServiceWrapper) GetPluginMeta(id string) (config.PluginMeta, error) {
	return s.Mgr.GetPluginMeta(id)
}
func (s *ServiceWrapper) ListPluginMetas() []config.PluginMeta {
	return s.Mgr.ListPluginMetas()
}
func (s *ServiceWrapper) GetPluginProfilingStatuses() []PluginProfilingStatus {
	return s.Mgr.GetPluginProfilingStatuses()
}
func (s *ServiceWrapper) ListAvailablePlugins() ([]registry.AvailablePlugin, error) {
	return s.Mgr.ListAvailablePlugins()
}
func (s *ServiceWrapper) SearchPlugins(query, category, sort string) ([]registry.AvailablePlugin, error) {
	return s.Mgr.SearchPlugins(query, category, sort)
}
func (s *ServiceWrapper) GetPluginReadme(pluginID string) (string, error) {
	return s.Mgr.GetPluginReadme(pluginID)
}
func (s *ServiceWrapper) GetPluginVersions(pluginID string) ([]registry.VersionInfo, error) {
	return s.Mgr.GetPluginVersions(pluginID)
}
func (s *ServiceWrapper) GetPluginReleaseState(pluginID string) (PluginReleaseState, error) {
	return s.Mgr.GetPluginReleaseState(pluginID)
}
func (s *ServiceWrapper) GetPluginChannelVersions(pluginID, channel string) ([]registry.VersionInfo, error) {
	return s.Mgr.GetPluginChannelVersions(pluginID, channel)
}
func (s *ServiceWrapper) InstallPluginChannelVersion(ctx context.Context, pluginID, channel, version string) (*config.PluginMeta, error) {
	if pm, ok := s.Mgr.(*pluginManager); ok {
		return pm.installPluginChannelVersion(pluginID, channel, version, s.permitsPrivateRegistry(ctx), keycustody.ByAPerson())
	}
	return s.Mgr.InstallPluginChannelVersion(pluginID, channel, version)
}
func (s *ServiceWrapper) ListPluginUpdates(ctx context.Context) PluginUpdates {
	if pm, ok := s.Mgr.(*pluginManager); ok {
		return pm.listPluginUpdates(ctx, s.permitsPrivateRegistry(ctx))
	}
	return s.Mgr.ListPluginUpdates(ctx)
}

// TakeUnreadSetups is for the main window alone, which keeps the history of notices: what is answered is not answered again.
func (s *ServiceWrapper) TakeUnreadSetups(ctx context.Context) map[string]string {
	if s.AuthorizeMainWindow == nil || !s.AuthorizeMainWindow(ctx) {
		return map[string]string{}
	}
	return s.Mgr.TakeUnreadSetups()
}
func (s *ServiceWrapper) GetPluginReviews(pluginID string, page int) ([]registry.Review, error) {
	return s.Mgr.GetPluginReviews(pluginID, page)
}
func (s *ServiceWrapper) GetPluginDownloadStats(pluginID string) (*registry.DownloadStats, error) {
	return s.Mgr.GetPluginDownloadStats(pluginID)
}
func (s *ServiceWrapper) GetPluginReleaseHistory(pluginID string) ([]registry.VersionInfo, error) {
	return s.Mgr.GetPluginReleaseHistory(pluginID)
}
func (s *ServiceWrapper) GetBuiltinRegistryReleaseHistory(ctx context.Context, pluginID, channel string, page int) (RegistryReleaseHistory, error) {
	return s.Mgr.GetBuiltinRegistryReleaseHistory(ctx, pluginID, channel, page)
}
