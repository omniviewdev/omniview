import { readDependencies } from '@omniviewdev/runtime/internal/bundle-v1';
import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import type { PluginTelemetryManifest } from '../../telemetry/pluginAttribution';
import { boundCalls } from '../boundCalls';
import { draftHook } from '../draftHook';
import { unsavedHook } from '../unsavedHook';
import { registerPluginScripts, registerSourceKinds, unregisterPluginScripts } from './attribution';
import { BundleTimeoutError, DevServerError, IncompatibleBundleError } from './failure';
import { dataOf } from '../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import { boundTo } from '../../../packages/omniviewdev-runtime/src/hooks/boundPlugin';
import { withdrawPageApply } from '../../../packages/omniviewdev-runtime/src/ui/callAction';
import { pageCreates } from '../../../packages/omniviewdev-runtime/src/ui/createObject';
import { RunLine } from '../../../packages/omniviewdev-runtime/src/ui/RunLine';
import { objectReads } from './objectReads';
import {
  runFrontAction,
  runPageApply,
} from '../../../packages/omniviewdev-runtime/src/ui/runAction';
import { mayGoWithout } from './noConnectionGate';
import { pageFront, runPageRequest, watchedRun } from './pageApplyGate';
import { pageTelemetry } from './pageTelemetry';
import { registerShared, sharedId, SHARED_V1, UI_RUNTIME_V2 } from './shared';
import { SHARED_SPECIFIERS_V1 } from './specifiers';
import { systemJs } from './systemjs';
import { atMost } from '../../shell/within';

// The one place a plugin's bundle is fetched and linked. Production: the Go host serves an installed plugin's files at `/_/plugins/<id>/assets/`
// (plugin_asset_handler.go: an allow-list, containment in the state root, `Cache-Control: no-store`); the new-UI bundle is the archive's one bundle,
// `assets/entry.js`, exactly where the old shell's is (docs/ui-next/slices/n19-plugin-seam.md, 1.2). Nothing here is specific to a plugin.
//
// Development: a plugin linked to its source tree is served by its own Vite dev server, whose Omniview preset (packages/omniviewdev-vite-plugin,
// src/extensions/dev.ts) builds the page in watch mode, as a development-mode build (it imports `react/jsx-dev-runtime`, which `shared.ts` serves), and answers it
// at `/__omniview/page/v1/`. That bundle uses SystemJS with the same host module instances and import policy as an installed one: a plugin
// in development is held to the same rules as one that is installed, and an edit of its source reaches the window as a new generation (backend/pkg/plugin/extension_dev.go).

/** How long an import may take before it counts as failed: what the old window allowed. */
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

type Registration = [dependencies: string[], declare: System.DeclareFn, metadata?: unknown[]];
type PageRegistry = typeof systemJs & {
  instantiate: (
    url: string,
    parent?: string,
    metadata?: unknown,
  ) => Registration | undefined | Promise<Registration | undefined>;
  getRegister: (url: string) => Registration | undefined;
};

type PageLoad = {
  readonly prefix: string;
  readonly registry: PageRegistry;
  readonly stop: AbortController;
  sourceManifest: PageManifestTelemetry | undefined;
  readonly unlink: (() => void) | undefined;
};

const pageLoads = new Map<string, PageLoad>();
const sharedModules = new Set(SHARED_SPECIFIERS_V1.map(sharedId));

/** Relays a live source; the load or request removes the listener when it ends. */
function forwardAbort(source: AbortSignal, target: AbortController): () => void {
  const abort = () => {
    target.abort(source.reason);
  };

  source.addEventListener('abort', abort, { once: true });
  return () => {
    source.removeEventListener('abort', abort);
  };
}

/** What a call that is bound to a page runs under: the page's load, and the signal of the request when it brings one. `release` lets go of both links when the call settles. */
function underLoad(
  load: AbortSignal,
  requested: AbortSignal | undefined,
): { readonly signal: AbortSignal; readonly release: () => void } {
  if (requested === undefined) {
    return { signal: load, release: () => undefined };
  }

  requested.throwIfAborted();
  const stop = new AbortController();
  const unlinkLoad = forwardAbort(load, stop);
  const unlinkRequested = forwardAbort(requested, stop);
  return {
    signal: stop.signal,
    release: () => {
      unlinkLoad();
      unlinkRequested();
    },
  };
}

/** The members of a page's `runAction` options, each read once as own data (`dataOf`); `undefined` for an accessor, an inherited member, a trap that throws, or a signal that is not one. */
function pageRunOptions(
  options: unknown,
):
  | {
      readonly requested: unknown;
      readonly request: unknown;
      readonly requestSignal: AbortSignal | undefined;
      readonly reviewed: boolean;
    }
  | undefined {
  const members = dataOf(options, ['pluginID', 'request', 'signal', 'reviewed']);
  if (members === undefined) {
    return undefined;
  }

  const [requested, request, requestSignal, reviewed] = members;
  return requestSignal === undefined || requestSignal instanceof AbortSignal
    ? { requested, request, requestSignal, reviewed: reviewed === true }
    : undefined;
}

/** The members of a page's `createObject` options, each read once as own data, as those of `runAction` are. `undefined` for what is not such data. */
function pageCreateOptions(options: unknown): Runtime.CreateOptions | undefined {
  const members = dataOf(options, [
    'route',
    'target',
    'name',
    'object',
    'press',
    'after',
    'signal',
  ]);
  const connection = dataOf(members?.[0], ['connection'])?.[0];
  const target = dataOf(members?.[1], ['provider', 'authority', 'type', 'scope']);
  if (members === undefined || typeof connection !== 'string' || target === undefined) {
    return undefined;
  }

  const [, , name, object, press, after, signal] = members;
  const [provider, authority, type, scope] = target;
  if (typeof press !== 'string' || !(signal === undefined || signal instanceof AbortSignal)) {
    return undefined;
  }

  const read: Readonly<Record<keyof Runtime.CreateOptions, unknown>> = {
    route: { connection },
    target: { provider, authority, type, scope },
    name,
    object,
    press,
    after,
    signal,
  };
  // The host judges the rest.
  return read as Runtime.CreateOptions;
}

/** The host's create (`actions.CreateActionID` in Go), by which the window is asked whether its page is on screen. */
const CREATE_ACTION = 'omniview/resource.create.v1';

const forbidden = (what: string): Error =>
  Object.assign(new Error(`A page can ${what} only for its own plugin.`), {
    code: 'FORBIDDEN',
    title: 'Access denied',
  });

const UNDECLARED = 'Only a page that declares scope "plugin" runs an action without a connection.';
const undeclared = (): Error =>
  Object.assign(new Error(UNDECLARED), { code: 'FORBIDDEN', title: 'Access denied' });

/** The `telemetry.ui` block of the plugin's manifest as the host holds it, read while the bundle loads: undefined when the plugin declares none or it could not be read. */
export type PageManifestTelemetry = Promise<PluginTelemetryManifest | undefined>;

/** How long a page's runtime waits for its manifest's telemetry block: telemetry never holds a page up for longer, and a block that comes later is not used. */
export const MANIFEST_TELEMETRY_WAIT_MS = 2_000;

async function declaredTelemetry(
  manifestTelemetry: PageManifestTelemetry | undefined,
): Promise<PluginTelemetryManifest | undefined> {
  if (manifestTelemetry === undefined) {
    return undefined;
  }

  return atMost(
    manifestTelemetry.catch(() => undefined),
    MANIFEST_TELEMETRY_WAIT_MS,
  );
}

/** Tells the developer of a plugin, once for a load of its dev server's bundle, that a call named another plugin and was not made for it. It says nothing of which. */
function otherPluginNotice(pluginID: string, development: boolean): (said: unknown) => void {
  let told = !development;
  return (said) => {
    if (!told && said !== undefined && said !== pluginID) {
      told = true;
      console.warn(
        `[plugin ${pluginID}] A call named another plugin. It was made for this plugin, as every call of its page is.`,
      );
    }
  };
}

/**
 * The curated entry as one page load is given it: every function that reads or opens something of a plugin acts for the plugin the page belongs to, whatever it is passed (`boundCalls.ts`, and the plugin's own saved data here), and an action runs
 * only for that plugin and under the load's own signal, so that a page that was withdrawn asks nothing more and a call in flight when it is withdrawn is stopped. `telemetry` is the page's own (`pageTelemetry.ts`), issued for the plugin the
 * loader loaded, from its manifest's `telemetry.ui` block, and silent once the load is withdrawn. `telemetry()` of `@omniviewdev/runtime/ui/v2` answers it: the entry a page imports has that function replaced,
 * as it has `useUnsaved` (`unsavedHook.ts`) and `useDraft` (`draftHook.ts`).
 */
async function ownerRuntime(
  pluginID: string,
  signal: AbortSignal,
  manifestTelemetry: PageManifestTelemetry | undefined,
  development: boolean,
): Promise<typeof Runtime> {
  const [runtime, declared] = await Promise.all([
    SHARED_V1[UI_RUNTIME_V2]() as Promise<typeof Runtime>,
    manifestTelemetry,
  ]);
  signal.throwIfAborted();
  const callAction: typeof Runtime.callAction = async ({
    pluginID: requested,
    request,
    signal: requestSignal,
  }) => {
    signal.throwIfAborted();
    if (requested !== pluginID) {
      throw forbidden('run actions');
    }

    // Read once: the connection that is judged is the one that is sent.
    const { connection } = request.route;
    if (!mayGoWithout(pluginID, connection)) {
      throw undeclared();
    }

    const own = { ...request, route: { connection } };
    // A read of one incarnation is what the host may keep a person's yes for, until a page is left.
    if ('reference' in own && own.reference?.incarnation !== undefined) {
      objectReads.asked = true;
    }

    const bound = underLoad(signal, requestSignal);
    try {
      return await runtime.callAction({
        pluginID,
        request: own as typeof request,
        signal: bound.signal,
      });
    } finally {
      bound.release();
    }
  };

  // A page's run is for its own plugin too. Another plugin's id is a denial, answered as the host answers a refusal before dispatch, and a page that was withdrawn starts nothing: its run is cancelled.
  // The call is read once, as own data (`pageApplyGate.ts`): what is classified is what is sent, and the host's apply is sent only as the window built it, for the record the page on screen shows.
  const runAction: typeof Runtime.runAction = async (options) => {
    const asked = pageRunOptions(options);
    if (asked === undefined) {
      return { status: 'denied' };
    }

    const { requested, request, requestSignal, reviewed } = asked;
    if (signal.aborted || requestSignal?.aborted === true) {
      return { status: 'cancelled', unchanged: true };
    }

    if (requested !== pluginID) {
      return { status: 'denied' };
    }

    const bound = underLoad(signal, requestSignal);
    try {
      return await runPageRequest(pluginID, request, bound.signal, {
        run: async (sent, sending) => {
          if (!mayGoWithout(pluginID, sent.route.connection)) {
            return { status: 'error', code: 'FORBIDDEN', message: UNDECLARED, unchanged: true };
          }

          const options = { pluginID, request: sent, signal: sending };
          const ask = pageFront(pluginID, sent, sending);
          return watchedRun(pluginID, sent.route.connection, async () =>
            ask === undefined
              ? runtime.runAction(options)
              : runFrontAction(options, { ask, reviewed }),
          );
        },
        apply: async (sent, sending, hooks) => {
          const options = { pluginID, request: sent, signal: sending };
          const ask = pageFront(pluginID, sent, sending);
          // A yes given after the page moved sends nothing.
          return watchedRun(pluginID, sent.route.connection, async () =>
            ask === undefined
              ? runPageApply(options, hooks)
              : runPageApply(options, hooks, {
                  ask: async (question) => (await ask(question)) && hooks.current(),
                }),
          );
        },
        withdraw: async (sent) => withdrawPageApply(pluginID, sent),
      });
    } finally {
      bound.release();
    }
  };

  // A create has no plugin in its options: it is the page's own. The host asks in its own window, always; what this side holds is that the page is on screen, in the connection it names.
  const create = pageCreates(pluginID, signal);
  const createObject: typeof Runtime.createObject = async (options) => {
    const asked = pageCreateOptions(options);
    if (asked === undefined) {
      return { status: 'denied' };
    }

    const { route, target, object } = asked;
    const request = { route, action: CREATE_ACTION, input: object, typeTarget: target };
    return watchedRun(pluginID, route.connection, async () =>
      create(asked, () => pageFront(pluginID, request, signal) !== undefined),
    );
  };

  const handle = pageTelemetry(pluginID, declared, signal);
  const telemetry: typeof Runtime.telemetry = () => handle;
  const named = otherPluginNotice(pluginID, development);
  // A page has its own plugin's saved data. A contributor has none of it (`host/extensions/extensionRuntime.ts`).
  const pluginData: typeof Runtime.pluginData = ({ pluginID: said, key }) => {
    named(said);
    return runtime.pluginData({ pluginID, key });
  };

  // What the window holds of a run is the page's own plugin's, whichever it names.
  const useActionRun: typeof Runtime.useActionRun = (options) => {
    named(options.pluginID);
    return runtime.useActionRun({ ...options, pluginID });
  };
  const useUnsaved = unsavedHook(pluginID, signal, development);
  const useDraft = draftHook(pluginID, signal, development);
  return Object.freeze({
    ...runtime,
    ...boundCalls(pluginID, runtime, named),
    callAction,
    runAction,
    createObject,
    useRun: boundTo(pluginID, runtime.useRun),
    useRuns: boundTo(pluginID, runtime.useRuns),
    RunLine: boundTo(pluginID, RunLine),
    telemetry,
    pluginData,
    useActionRun,
    useUnsaved,
    useDraft,
  });
}

/**
 * What a dev server says when it has no page to give: a failed build carries its sentence, as `{ error }` (the page's or the extension files'), and anything else is the status it answered.
 * A dev server of a project that does not use the preset answers 404.
 */
async function devServerRefusal(response: Response): Promise<DevServerError> {
  if (response.status === 500) {
    const body: unknown = await response.json().catch(() => undefined);
    const text: unknown =
      typeof body === 'object' && body !== null ? Reflect.get(body, 'error') : undefined;
    if (typeof text === 'string' && text !== '') {
      return new DevServerError(text);
    }
  }

  if (response.status === 404) {
    return new DevServerError(
      "The plugin's dev server does not serve its page: add omniviewBundleV1() to its vite.config.",
    );
  }

  if (response.status === 503) {
    return new DevServerError("The plugin's page is still building.");
  }

  return new DevServerError(
    `The plugin's dev server answered ${String(response.status)} ${response.statusText}.`,
  );
}

/** One registry per load. Neither cached modules nor a pending fetch can be handed to a different owner or generation. */
function pageRegistry(
  pluginID: string,
  prefix: string,
  signal: AbortSignal,
  telemetry: PageManifestTelemetry | undefined,
): PageRegistry {
  const Constructor = systemJs.constructor as new () => PageRegistry;
  const registry = new Constructor();
  const development = !prefix.startsWith(root(pluginID));
  registerShared(registry, ownerRuntime.bind(undefined, pluginID, signal, telemetry, development));
  const instantiate = registry.instantiate.bind(registry);
  registry.instantiate = async (url, parent, metadata) => {
    signal.throwIfAborted();
    if (sharedModules.has(url)) {
      return instantiate(url, parent, metadata);
    }

    const asset = new URL(url);
    if (!asset.href.startsWith(prefix)) {
      throw new IncompatibleBundleError(['an asset outside this plugin']);
    }

    const response = await fetch(asset.href, {
      credentials: 'same-origin',
      redirect: 'error',
      signal,
    });
    signal.throwIfAborted();
    if (!response.ok) {
      if (development) {
        throw await devServerRefusal(response);
      }

      throw new Error(`${String(response.status)} ${response.statusText}, loading ${asset.href}`);
    }

    const contentType = response.headers.get('content-type');
    if (!contentType || !/^(text|application)\/(x-)?javascript(;|$)/.test(contentType)) {
      throw new Error(`Unknown Content-Type "${contentType}", loading ${asset.href}`);
    }

    const source = await response.text();
    signal.throwIfAborted();
    const unserved = (readDependencies(source) ?? []).filter((dependency) => {
      try {
        const resolved = registry.resolve(dependency, asset.href);
        return !sharedModules.has(resolved) && !new URL(resolved).href.startsWith(prefix);
      } catch {
        return true;
      }
    });
    if (unserved.length > 0) {
      throw new IncompatibleBundleError(unserved);
    }

    // Register against this load, not the global System used by SystemJS's default indirect eval.
    new Function(
      'System',
      source.includes('//# sourceURL=') ? source : `${source}\n//# sourceURL=${asset.href}`,
    )(registry);
    return registry.getRegister(url);
  };

  return registry;
}

async function within<Value>(
  work: Promise<Value>,
  milliseconds: number,
  signal: AbortSignal,
): Promise<Value> {
  let rejectCancelled!: (reason: unknown) => void;
  const cancelled = new Promise<never>((_, reject) => {
    rejectCancelled = reject;
  });
  const abort = () => {
    rejectCancelled(signal.reason);
  };

  signal.addEventListener('abort', abort, { once: true });
  if (signal.aborted) {
    abort();
  }

  const timer = setTimeout(() => {
    rejectCancelled(new BundleTimeoutError(milliseconds));
  }, milliseconds);
  try {
    return await Promise.race([work, cancelled]);
  } finally {
    clearTimeout(timer);
    signal.removeEventListener('abort', abort);
  }
}

async function loadPage(
  pluginID: string,
  prefix: string,
  url: string,
  timeoutMs: number,
  pluginSignal: AbortSignal | undefined,
  telemetry: PageManifestTelemetry | undefined,
  devOrigin?: string,
): Promise<unknown> {
  pluginSignal?.throwIfAborted();
  let page = pageLoads.get(pluginID);
  if (page?.prefix !== prefix || page.stop.signal.aborted) {
    if (page) {
      clearBundle(pluginID);
    }

    const stop = new AbortController();
    const sourceManifest = telemetry && declaredTelemetry(telemetry);
    const registry = pageRegistry(pluginID, prefix, stop.signal, sourceManifest);
    page = {
      prefix,
      stop,
      registry,
      sourceManifest,
      unlink: pluginSignal && forwardAbort(pluginSignal, stop),
    };
    pageLoads.set(pluginID, page);
    registerPluginScripts(pluginID, devOrigin);
  }

  const { signal } = page.stop;
  try {
    const result = await within(page.registry.import(url), timeoutMs, signal);
    signal.throwIfAborted();
    // Share the runtime's bounded manifest read, without delaying pages that do not import the runtime.
    if (page.sourceManifest) {
      void page.sourceManifest.then((manifest) => {
        if (manifest) {
          registerSourceKinds(pluginID, result, manifest, signal);
        }
      });
      page.sourceManifest = undefined;
    }

    return result;
  } catch (error) {
    if (pageLoads.get(pluginID) === page) {
      clearBundle(pluginID);
    }

    throw error;
  }
}

/**
 * Fetches, links and evaluates a plugin's bundle and answers its exports. Rejects with the loader's own errors or whatever the bundle threw. `telemetry` is the `telemetry.ui` block of the plugin's
 * manifest (`PageManifestTelemetry`); without it the page's telemetry declares nothing.
 */
export async function importBundle(
  id: string,
  timeoutMs: number = IMPORT_TIMEOUT_MS,
  signal?: AbortSignal,
  telemetry?: PageManifestTelemetry,
): Promise<unknown> {
  return loadPage(id, root(id), entryUrl(id), timeoutMs, signal, telemetry);
}

/**
 * `importBundle` for a plugin linked to its source tree: the bundle its dev server builds, fetched from `devOrigin`, where the host leased that dev server
 * (`DevServerState.viteURL`). Anything but a loopback address and a port is refused, so a dev server is the one place outside `/_/plugins/` a bundle is read from.
 */
export async function importDevBundle(
  id: string,
  devOrigin: string,
  timeoutMs: number = IMPORT_TIMEOUT_MS,
  signal?: AbortSignal,
  telemetry?: PageManifestTelemetry,
): Promise<unknown> {
  if (!DEV_ORIGIN.test(devOrigin)) {
    throw new DevServerError("The plugin's dev server is not a server of this machine.");
  }

  return loadPage(
    id,
    devRoot(devOrigin),
    devEntryUrl(devOrigin),
    timeoutMs,
    signal,
    telemetry,
    devOrigin,
  );
}

/** Withdraws this generation, its owner runtime, and its entire module registry. */
export function clearBundle(id: string): void {
  const page = pageLoads.get(id);
  if (page) {
    pageLoads.delete(id);
    unregisterPluginScripts(id);
    page.unlink?.();
    page.stop.abort();
  }
}
