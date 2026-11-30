import { BundleTimeoutError, DevServerError, IncompatibleBundleError } from './failure';
import { unservedImports } from './preflight';
import { registerShared } from './shared';
import { SHARED_SPECIFIERS_V1 } from './specifiers';
import { systemJs } from './systemjs';

// The one place a plugin's bundle is fetched and linked. Production: the Go host serves an installed plugin's files at `/_/plugins/<id>/assets/`
// (plugin_asset_handler.go: an allow-list, containment in the state root, `Cache-Control: no-store`); the new-UI bundle is the archive's one bundle,
// `assets/entry.js`, exactly where the old shell's is (docs/ui-next/slices/n19-plugin-seam.md, 1.2). Nothing here is specific to a plugin.
//
// Development: a plugin linked to its source tree is served by its own Vite dev server, whose Omniview preset (packages/omniviewdev-vite-plugin,
// src/extensions/dev.ts) builds the page in watch mode, as a development-mode build (it imports `react/jsx-dev-runtime`, which `shared.ts` serves), and answers it
// at `/__omniview/page/v1/`. That bundle goes through the same SystemJS, the same shared registry and the same refusal of other imports as an installed one: a plugin
// in development is held to the same rules as one that is installed, and an edit of its source reaches the window as a new generation (backend/pkg/plugin/extension_dev.go).

/** What the old shell allows an import (ui/features/plugins/core/types.ts: `importTimeoutMs`). */
export const IMPORT_TIMEOUT_MS = 30_000;

const origin = (): string => window.location.origin;
const root = (id: string): string => `${origin()}/_/plugins/${encodeURIComponent(id)}/`;

/** The URL of a plugin's bundle. */
export const entryUrl = (id: string): string => `${root(id)}assets/entry.js`;

/** A dev server of this machine, as the host leases one (backend/pkg/plugin/extension_dev.go, `devLease`): the loopback address and a port, never a name. */
const DEV_ORIGIN = /^http:\/\/127\.0\.0\.1:[0-9]{1,5}$/;
const devRoot = (devOrigin: string): string => `${devOrigin}/__omniview/page/v1/`;

/** The URL of the bundle a dev server builds of a plugin's page. */
export const devEntryUrl = (devOrigin: string): string => `${devRoot(devOrigin)}assets/entry.js`;

/** Where each plugin in development was last imported from. The loader fetches the files of a bundle from here and under `/_/plugins/`, and from nowhere else. */
const devRoots = new Map<string, string>();

function isDevFile(url: string): boolean {
  return [...devRoots.values()].some((prefix) => url.startsWith(prefix));
}

type SystemHooks = {
  shouldFetch: (url: string) => boolean;
  fetch: (url: string, init?: RequestInit) => Promise<Response>;
};

let configured = false;

/**
 * What a dev server says when it has no page to give: a failed build carries its sentence, as `{ error }` (the page's or the extension files'), and anything else is the status it answered.
 * A dev server of a project that does not use the preset answers 404.
 */
async function devServerRefusal(response: Response): Promise<DevServerError> {
  if (response.status === 500) {
    const body: unknown = await response.json().catch(() => undefined);
    const text: unknown = typeof body === 'object' && body !== null ? Reflect.get(body, 'error') : undefined;
    if (typeof text === 'string' && text !== '') {
      return new DevServerError(text);
    }
  }

  if (response.status === 404) {
    return new DevServerError('The plugin\'s dev server does not serve its page: add omniviewExtensionsV1() to its vite.config.');
  }

  if (response.status === 503) {
    return new DevServerError('The plugin\'s page is still building.');
  }

  return new DevServerError(`The plugin's dev server answered ${String(response.status)} ${response.statusText}.`);
}

/**
 * Registers the shared names and routes every plugin file through `fetch`, where the host reads what a bundle imports before it evaluates it.
 * SystemJS loads a file with a script tag unless `shouldFetch` says to fetch it; fetched, it is evaluated only after this returns it.
 */
function configure(): void {
  if (configured) {
    return;
  }

  configured = true;
  registerShared(systemJs);
  const hooks = systemJs as unknown as SystemHooks;
  const plugins = `${origin()}/_/plugins/`;
  hooks.shouldFetch = (url) => url.startsWith(plugins) || isDevFile(url);
  hooks.fetch = async (url, init) => {
    const response = await fetch(url, init);
    if (!response.ok) {
      if (isDevFile(url)) {
        throw await devServerRefusal(response);
      }

      return response;
    }

    const unserved = unservedImports(await response.clone().text(), SHARED_SPECIFIERS_V1);
    if (unserved.length > 0) {
      throw new IncompatibleBundleError(unserved);
    }

    return response;
  };
}

/** A promise that rejects when the time is up, and the way to stop its clock. */
function deadline(milliseconds: number): { readonly expired: Promise<never>; readonly cancel: () => void } {
  let cancel = (): void => undefined;
  const expired = new Promise<never>((_resolve, reject) => {
    const timer = setTimeout(() => {
      reject(new BundleTimeoutError(milliseconds));
    }, milliseconds);
    cancel = () => {
      clearTimeout(timer);
    };
  });
  return { expired, cancel };
}

async function within<Value>(work: Promise<Value>, milliseconds: number): Promise<Value> {
  const { expired, cancel } = deadline(milliseconds);
  try {
    return await Promise.race([work, expired]);
  } finally {
    cancel();
  }
}

/** Fetches, links and evaluates a plugin's bundle and answers its exports. Rejects with the loader's own errors or whatever the bundle threw. */
export async function importBundle(id: string, timeoutMs: number = IMPORT_TIMEOUT_MS): Promise<unknown> {
  configure();
  return within(systemJs.import(entryUrl(id)), timeoutMs);
}

/**
 * `importBundle` for a plugin linked to its source tree: the bundle its dev server builds, fetched from `devOrigin`, where the host leased that dev server
 * (`DevServerState.viteURL`). Anything but a loopback address and a port is refused, so a dev server is the one place outside `/_/plugins/` a bundle is read from.
 */
export async function importDevBundle(id: string, devOrigin: string, timeoutMs: number = IMPORT_TIMEOUT_MS): Promise<unknown> {
  if (!DEV_ORIGIN.test(devOrigin)) {
    throw new DevServerError('The plugin\'s dev server is not a server of this machine.');
  }

  configure();
  const previous = devRoots.get(id);
  if (previous !== undefined && previous !== devRoot(devOrigin)) {
    dropModules(previous);
  }

  devRoots.set(id, devRoot(devOrigin));
  return within(systemJs.import(devEntryUrl(devOrigin)), timeoutMs);
}

function dropModules(prefix: string): void {
  for (const [url] of [...systemJs.entries()]) {
    if (url.startsWith(prefix)) {
      systemJs.delete(url);
    }
  }
}

/**
 * Drops every module of a plugin from the registry: its entry and each chunk, whether it was imported from its install or from its dev server. Chunk names are
 * stable across versions, so a chunk that survived an upgrade would be linked to the new entry's imports (docs/ui-next/optimisations.md HSH-11; the old shell does
 * the same, adapters/clearPlugin.ts).
 */
export function clearBundle(id: string): void {
  dropModules(root(id));
  const development = devRoots.get(id);
  if (development !== undefined) {
    dropModules(development);
  }
}
