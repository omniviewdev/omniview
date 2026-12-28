import { declarationsOf, type PluginTelemetryManifest } from '../../telemetry/pluginAttribution';
import { isPluginId } from '../../telemetry/registry';

// Which plugin a script belongs to (plans/04 section 2.7): the window's long-frame sampler (a LoAF script entry) and its error reporter (a frame of a stack)
// name a script by URL, and this is the one place the URL becomes a plugin id. Only the loader's own record counts: a plugin is attributed while its page is
// loaded (`importBundle.ts` registers it as the page loads and withdraws it when the page unloads), and only for the two places the loader reads a bundle from.
//   - an installed plugin: `<app origin>/_/plugins/<id>/...` (plugin_asset_handler.go);
//   - a plugin linked to its source tree: `<dev lease origin>/__omniview/page/v1/...`, the dev server the host leased to that plugin (backend/pkg/plugin/extension_dev.go).
// Anything else (another origin, a path the URL does not keep under the prefix, an id that is not a plugin id or not loaded) is not a plugin: the host's own code.

const INSTALLED_PREFIX = '/_/plugins/';
const DEV_PREFIX = '/__omniview/page/v1/';

const sourceKinds = new Map<
  string,
  { aliases: ReadonlyMap<string, string>; fallback: string | undefined; signal: AbortSignal }
>();

/** Never interpret a type key or use it as a telemetry value. */
export function sourceTelemetryKind(pluginId: string, resourceType: string): string | undefined {
  const kinds = sourceKinds.get(pluginId);
  return kinds && !kinds.signal.aborted
    ? (kinds.aliases.get(resourceType) ?? kinds.fallback)
    : undefined;
}

function dataProperty(target: unknown, key: string): unknown {
  const descriptor = Object.getOwnPropertyDescriptor(target, key);
  return descriptor && Object.hasOwn(descriptor, 'value') ? descriptor.value : undefined;
}

/** Snapshot only own data properties. An invalid optional export disables attribution, not the page. */
export function registerSourceKinds(
  pluginId: string,
  bundle: unknown,
  manifest: PluginTelemetryManifest,
  signal: AbortSignal,
): void {
  if (signal.aborted || !loaded.has(pluginId) || !bundle || typeof bundle !== 'object') {
    return;
  }

  try {
    const record = dataProperty(bundle, 'resourceTelemetryKinds');
    if (!record || typeof record !== 'object' || Array.isArray(record)) {
      return;
    }

    const keys = Reflect.ownKeys(record);
    if (keys.length === 0 || keys.length > 1024 || !Object.isFrozen(record)) {
      return;
    }

    const kind = declarationsOf(manifest)
      .spans.get('source_view.sync')
      ?.attributes.get('plugin.resource.kind');
    if (kind?.type !== 'enum') {
      return;
    }

    const aliases = new Map<string, string>();
    for (const key of keys) {
      if (typeof key !== 'string' || !key || key.length > 1024) {
        return;
      }

      const alias = dataProperty(record, key);
      if (typeof alias !== 'string' || !kind.values.includes(alias)) {
        return;
      }

      aliases.set(key, alias);
    }

    if (!signal.aborted) {
      sourceKinds.set(pluginId, {
        aliases,
        signal,
        fallback: kind.values.includes('other') ? 'other' : undefined,
      });
    }
  } catch {
    // Reflecting on a plugin-provided proxy can throw.
  }
}

const loaded = new Set<string>();
const leased = new Map<string, string>(); // dev lease origin → plugin id

/** A plugin's page is loading from the host's own `/_/plugins/` (no `devOrigin`) or from the dev server leased at `devOrigin`. Returns nothing: `unregisterPluginScripts` withdraws it. */
export function registerPluginScripts(pluginId: string, devOrigin?: string): void {
  if (!isPluginId(pluginId)) {
    return;
  }

  loaded.add(pluginId);
  if (devOrigin !== undefined) {
    leased.set(devOrigin, pluginId);
  }
}

/** The plugin's page is unloaded: its scripts are no longer a plugin's. */
export function unregisterPluginScripts(pluginId: string): void {
  loaded.delete(pluginId);
  sourceKinds.delete(pluginId);
  for (const [origin, id] of leased) {
    if (id === pluginId) {
      leased.delete(origin);
    }
  }
}

/** The loaded plugin a script URL belongs to, or undefined for host code, an unknown origin or any URL that is not a script of a loaded plugin. */
export function pluginOfScript(scriptUrl: string): string | undefined {
  let url: URL;
  try {
    url = new URL(scriptUrl);
  } catch {
    return undefined;
  }

  // The URL parser has resolved `.` and `..` (and their `%2e` forms) by now, so a path that names a plugin's directory is under it.
  const dev = leased.get(url.origin);
  if (dev !== undefined) {
    return url.pathname.startsWith(DEV_PREFIX) ? dev : undefined;
  }

  if (url.origin !== window.location.origin || !url.pathname.startsWith(INSTALLED_PREFIX)) {
    return undefined;
  }

  const rest = url.pathname.slice(INSTALLED_PREFIX.length);
  const slash = rest.indexOf('/');
  if (slash <= 0) {
    return undefined;
  }

  let id: string;
  try {
    id = decodeURIComponent(rest.slice(0, slash));
  } catch {
    return undefined;
  }

  return isPluginId(id) && loaded.has(id) ? id : undefined;
}
