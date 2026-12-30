import { brandMarkOfIconName, type PluginRoleOwner } from '@omniviewdev/kit';
import { readIncompatibility } from '../../loader/failure';
import type { ExtensionSource } from '../extensions/extensionContract';
import { categoryGlyphOf } from '../../../shell/pluginRail';
import type { PluginDescriptor } from '../../loader/pluginStore';

// What the window reads of the host's inventory of plugins (`PluginManager.ListPlugins`, read by `useInstalledPlugins`): which plugins have an interface to load, under what name, which the host already holds as failed, and which it
// refused because their process speaks a plugin protocol this Omniview does not run (`incompatible`: two numbers). The phase is read and nothing else of the plugin's state: the inventory carries the text of its last error
// (`lastError`), which is the plugins page's to show and never this window's, so no word of a plugin or of its process reaches a page by this way.

/**
 * The members of an inventory entry (`PluginInfo`) that the window reads. `incompatible` is read as numbers or not at all (`readIncompatibility`). `devMode` is a plugin linked to its source tree: its dev server serves its interface, and its
 * `extension.generation` changes with each edit of its source (backend/pkg/plugin/extension_dev.go).
 */
export type InstalledPlugin = {
  readonly id: string;
  readonly origin: string;
  readonly enabled: boolean;
  readonly phase: string;
  readonly devMode?: boolean;
  readonly hasPage?: boolean | null;
  readonly extension?: {
    readonly generation: string;
    readonly manifest?: string;
    readonly error?: string;
  } | null;
  /**
   * `capabilities` is what the manifest DECLARES (`PluginMeta.capabilities`: `ui` for a plugin that has an interface, and the backend's kinds), known as soon as the plugin is installed, whether or not its process runs. `null` or absent: the
   * inventory says nothing of it.
   */
  readonly metadata: {
    readonly name: string;
    readonly version?: string;
    /** The icon the manifest names (`icon:` of plugin.yaml): a React Icons name, which the window draws only where the kit has a brand mark for it (`brandMarkOfIconName`). */
    readonly icon?: string;
    /** The category the manifest declares (`category:` of plugin.yaml): free text, drawn by a glyph only where the host has one for it (`categoryGlyphOf`). */
    readonly category?: string;
    readonly capabilities?: readonly string[] | null;
    readonly roles?: PluginRoleOwner['roles'] | null;
    /** `requires.connections` of the manifest. Go sends a missing list as null. */
    readonly requires?: ExtensionSource['requires'];
  };
  /**
   * What the plugin's process DETECTED at its start (`PluginInfo.capabilities`, `loader.go`): the kinds the backend serves, `ui` never among them (a bundle is not a provider), and `null` until the process has started and again once it stopped.
   * Used for backend contributions and action discovery. Whether a plugin has an interface still comes from its manifest (`declaredCapabilities`).
   */
  readonly capabilities?: readonly string[] | null;
  readonly incompatible?: unknown;
  readonly unfit?: unknown;
  /**
   * Set when the host refused the plugin because its id breaks the plugin id rule (`PluginInfo.idRefused`, backend/pkg/plugin/types/plugin_record.go). Nothing of it is loaded here: the plugins page words the refusal from the same entry, and the window
   * holds no interface for the plugin, so the rail offers no Retry for what the same id would refuse again.
   */
  readonly idRefused?: unknown;
  /** Where the host serves the plugin's own icon (`PluginInfo.iconUrl`): an address on the window's origin, made by the host from the image the manifest names, and absent for a plugin that declares none. The window draws it and resolves nothing. */
  readonly iconUrl?: string | undefined;
  /** The host started with every extension turned off (`OMNIVIEW_DISABLE_UI_EXTENSIONS`): it publishes no source for any plugin, whatever the settings say. The Extensions page says so. */
  readonly extensionsOff?: boolean;
};

/**
 * The phases in which the host holds a plugin as failed: its load failed (a process that did not start, files that did not validate) or its build did. A window that was not open when the load failed was told nothing (the host's events reach
 * the windows that are open), so the inventory is how it learns: the plugin is shown as failed from the first, with a Retry that asks the host.
 */
const FAILED_PHASES: ReadonlySet<string> = new Set(['Failed', 'BuildFailed']);

/**
 * A plugin linked to its source tree whose dev server has not answered yet: the host says it has no page and gives no extension source, which is what a link says until its dev server's first answer
 * (backend/pkg/plugin/extension_dev.go). Nothing is known of its page: the window holds it as loading and imports nothing. Another plugin that says it has no page and no source is one whose update is not yet durable.
 */
const waitingForItsDevServer = (plugin: InstalledPlugin): boolean =>
  plugin.devMode === true && plugin.hasPage === false && !plugin.extension;

/**
 * No load of the plugin's extension files is served now: of a package that has them the host says it has a page and gives no source, and of a link whose process does not run it says neither. With the extensions turned off no plugin has a source,
 * which says nothing of its process.
 */
const isUnserved = (plugin: InstalledPlugin): boolean =>
  !plugin.extension &&
  plugin.extensionsOff !== true &&
  (plugin.hasPage === true || (plugin.devMode === true && plugin.phase !== 'Running'));

/**
 * The capabilities the plugin's manifest declares (`metadata.capabilities`), or `undefined` when the inventory says nothing of them: a list that is absent, `null` or empty. This is the one place the window learns what a plugin has to draw: the top-level
 * `capabilities` of an entry is the set its process detected, which never holds `ui` and is empty until the process runs.
 */
export function declaredCapabilities(plugin: InstalledPlugin): readonly string[] | undefined {
  const declared = plugin.metadata.capabilities;
  return Array.isArray(declared) && declared.length > 0 ? declared : undefined;
}

/**
 * A plugin whose manifest lists its capabilities and not `ui` (`HasUICapabilities`, the SDK's): a backend with nothing to draw, which has no bundle, so that reading one is not a load that failed. A plugin whose manifest the inventory does not give is not this:
 * its interface is loaded as it always was.
 */
const withoutInterface = (plugin: InstalledPlugin): boolean =>
  declaredCapabilities(plugin)?.includes('ui') === false;

function resourceProviderOf(plugin: InstalledPlugin): boolean | undefined {
  // Enabling a plugin can expose its page before the backend registers its providers.
  if (plugin.phase !== 'Running') {
    return false;
  }

  const declared = declaredCapabilities(plugin)?.includes('resource');
  if (declared === false) {
    return false;
  }

  return Array.isArray(plugin.capabilities) ? plugin.capabilities.includes('resource') : declared;
}

/**
 * The plugins whose interface the window should load, in the order the host lists them. A plugin with no interface has no entry, in any phase: it has nothing to open, and no bundle that could fail to load; the Plugins page, which reads the host's phase, says how
 * it runs.
 */
export function describePlugins(plugins: readonly InstalledPlugin[]): readonly PluginDescriptor[] {
  return (
    plugins
      // Product-owned frontends and plugins the user turned off have no bundle to load here.
      .filter(
        (plugin) =>
          plugin.origin !== 'builtin' &&
          plugin.enabled &&
          plugin.idRefused == null &&
          !withoutInterface(plugin) &&
          (plugin.hasPage !== false || waitingForItsDevServer(plugin)),
      )
      .map((plugin): PluginDescriptor => {
        const incompatible = readIncompatibility(plugin.incompatible, plugin.unfit);
        const brand = brandMarkOfIconName(plugin.metadata.icon);
        const categoryGlyph = categoryGlyphOf(plugin.metadata.category);
        const resourceProvider = resourceProviderOf(plugin);
        return {
          id: plugin.id,
          ...(resourceProvider === undefined ? {} : { resourceProvider }),
          ...(plugin.hasPage === true && plugin.extension
            ? { generation: plugin.extension.generation }
            : {}),
          name: plugin.metadata.name === '' ? plugin.id : plugin.metadata.name,
          ...(plugin.iconUrl === undefined || plugin.iconUrl === ''
            ? {}
            : { iconUrl: plugin.iconUrl }),
          ...(brand === undefined ? {} : { brand }),
          ...(categoryGlyph === undefined ? {} : { categoryGlyph }),
          ...(plugin.devMode === true ? { dev: true } : {}),
          ...(waitingForItsDevServer(plugin) ? { pending: true } : {}),
          ...(isUnserved(plugin) ? { unserved: true } : {}),
          ...(FAILED_PHASES.has(plugin.phase) ? { failed: true } : {}),
          ...(incompatible === undefined ? {} : { incompatible }),
        };
      })
  );
}

/**
 * The plugins whose load the host says is current and has no page of its own: a package that ships extension files and no page, or a development link whose project has none. Whatever the window holds of an interface of one
 * is dropped (`PluginStore.retract`).
 */
export function pluginsWithoutPage(plugins: readonly InstalledPlugin[]): readonly string[] {
  return plugins
    .filter((plugin) => plugin.hasPage === false && plugin.extension)
    .map((plugin) => plugin.id);
}

/** The installed plugins that are not turned off, one with no interface too: it can offer actions. */
export const pluginsOn = (plugins: readonly InstalledPlugin[]): ReadonlySet<string> =>
  new Set(plugins.filter(({ enabled }) => enabled).map(({ id }) => id));

/** What every installed plugin is called, one that is turned off too. */
export const pluginNames = (plugins: readonly InstalledPlugin[]): ReadonlyMap<string, string> =>
  new Map(plugins.map(({ id, metadata: { name } }) => [id, name === '' ? id : name]));

const noRoleOwners: readonly PluginRoleOwner[] = [];

/** A role lives with its running plugin, independently of whether it has a page. */
export function themeRoleOwners(plugins: readonly InstalledPlugin[]): readonly PluginRoleOwner[] {
  let owners: PluginRoleOwner[] | undefined;
  for (const {
    id,
    enabled,
    phase,
    incompatible,
    metadata: { roles },
  } of plugins) {
    if (enabled && phase === 'Running' && incompatible == null && roles?.length) {
      (owners ??= []).push({ id, roles });
    }
  }

  return owners ?? noRoleOwners;
}
