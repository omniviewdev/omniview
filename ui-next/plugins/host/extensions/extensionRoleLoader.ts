import type { ReactElement } from 'react';
import {
  isPlacementOf,
  offerExports,
  PLACEMENTS,
  placementTakes,
  type PlacementOf,
} from '@omniviewdev/runtime/internal/extensions-v2';
import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import { SHARED_V1, UI_RUNTIME_V2 } from '../../loader/shared';
import { EXTENSION_ROLE_IMPORTS_V1 } from '../../loader/specifiers';
import type { ExtensionAuthority, ExtensionBinding, ExtensionDemand } from './extensionAuthority';
import { inPart } from './extensionContract';
import type { LinkedV2 } from '@omniviewdev/runtime/ui/extensions/v2';
import type { ExtensionInput } from './extensionProjection';
import { messageOf } from './extensionDiagnostics';
import { contributorRuntime } from './extensionRuntime';

/** The placements a view is drawn at: the catalogue's, not a list of this file's. */
type Surface = PlacementOf<'view'>;
type Role = 'features' | 'views';
type Callable = (...args: never[]) => unknown;
/** A feature as the contributor wrote it: a card and an information item are given a signal, a command the host's context (`CommandContextV1`), and the `watch` of an item of a bar its `emit` and then its signal. */
export type Feature = (input: ExtensionInput, second: unknown, third?: unknown) => unknown;
export type ExtensionBody = (props: {
  readonly input: ExtensionInput;
  readonly linked?: LinkedV2;
}) => ReactElement | null;
export const EXTENSION_DEADLINE_MS = 5000;
export const EXTENSION_TIMEOUT = Symbol('extension deadline');
const MAX_BYTES = 1 << 20;

/** A role that was withdrawn or that does not fit what the host checks. Only a host check throws it: nothing a plugin threw is an instance. */
class Unavailable extends Error {
  constructor() {
    super('Extension unavailable');
  }
}

/** Every demand waiting for the role was withdrawn: not the contributor's fault. */
class Withdrawn extends Unavailable {}

/** A role that did not load because of what the contributor shipped: what to say of it, and what was thrown, if anything. Each demand that waited for the role records it for its own binding. */
class LoadFailure extends Error {
  constructor(
    readonly sentence: string,
    readonly thrown?: unknown,
    readonly unread = false,
  ) {
    super('Extension unavailable');
  }
}

/** The host did not give the module's file, as it does not once a newer build has arrived: none of the plugin's code ran, so it is not code that failed. */
export const neverRead = (error: unknown): boolean => error instanceof LoadFailure && error.unread;

const unavailable = () => new Unavailable();

// The ordinary page runtime and its URL/import map are deliberately not part of this linker. A role module links only the
// names the generated role table gives its role, and the curated runtime entry is never linked to the shared module: only
// to the copy that `contributorRuntime` makes for the contributor of the binding.
type Specifier = (typeof EXTENSION_ROLE_IMPORTS_V1)[Role][number];
const IMPORTS: Readonly<Record<Role, ReadonlySet<string>>> = {
  views: new Set(EXTENSION_ROLE_IMPORTS_V1.views),
  features: new Set(EXTENSION_ROLE_IMPORTS_V1.features),
};
type Publish = (name: string | Record<string, unknown>, value?: unknown) => unknown;
type Declare = (publish: Publish) => {
  readonly setters?: ReadonlyArray<(module: Record<string, unknown>) => void>;
  readonly execute: () => void;
};
type Registration = { readonly dependencies: readonly Specifier[]; readonly declare: Declare };
type Exports = ReadonlyMap<string, Callable>;

/** The one anonymous `System.register` of a role module's text, linked only to the shared names and to the contributor's copy of the runtime. ReadExtensionAsset answered these bytes
 * for the generation of the binding while that load of the plugin was current. Never call this on a URL. */
function registration(source: string, role: Role): Registration {
  if (
    typeof source !== 'string' ||
    !source.length ||
    source.length > MAX_BYTES ||
    (source.length > MAX_BYTES / 3 && new Blob([source]).size > MAX_BYTES)
  ) {
    throw unavailable();
  }

  let captured: Registration | undefined;
  const system = {
    register(dependencies: unknown, declare: unknown) {
      if (
        captured !== undefined ||
        arguments.length !== 2 ||
        !Array.isArray(dependencies) ||
        typeof declare !== 'function'
      ) {
        throw unavailable();
      }

      // The module keeps its array and may write to it after this call, so what is checked and linked is a copy, read
      // once. A longer array than the role's names cannot be distinct names of the role.
      const length = Math.min(dependencies.length, IMPORTS[role].size + 1);
      const wanted = Array.from({ length }, (_, index): unknown => dependencies[index]);
      if (
        !wanted.every((d): d is Specifier => typeof d === 'string' && IMPORTS[role].has(d)) ||
        new Set(wanted).size !== wanted.length
      ) {
        throw unavailable();
      }

      captured = { dependencies: wanted, declare: declare as Declare };
    },
  };
  // Capture the registration lexically instead of installing a global or supplying SystemJS's execution context.
  // This contributor still runs as trusted code in the host realm, not in a sandbox.
  new Function('System', `"use strict";\n${source}`)(system);
  if (!captured) {
    throw unavailable();
  }

  return captured;
}

/** Rollup emits both publish('name', fn) and publish({ name: fn }); the first returns fn for an inline initializer. */
function link(
  { dependencies, declare }: Registration,
  modules: ReadonlyArray<Record<string, unknown>>,
  names: readonly string[],
  check: () => void,
): Exports {
  const functions = new Map<string, Callable>();
  const partial = inPart.has(names);
  let publishing = true;
  const add = (name: string, value: unknown) => {
    // The code of what this version left out is never asked for.
    if (publishing && partial && !names.includes(name)) {
      return;
    }

    if (
      !publishing ||
      typeof value !== 'function' ||
      functions.size >= names.length ||
      functions.has(name)
    ) {
      throw unavailable();
    }

    functions.set(name, value as Callable);
  };

  check();
  const { setters = [], execute } = declare((name, value) => {
    if (typeof name === 'string') {
      add(name, value);
      return value;
    }

    for (const key of Reflect.ownKeys(name)) {
      const entry = Object.getOwnPropertyDescriptor(name, key);
      if (typeof key !== 'string' || !entry?.enumerable || !Object.hasOwn(entry, 'value')) {
        throw unavailable();
      }

      add(key, entry.value);
    }

    return name;
  });
  if (setters.length !== dependencies.length || typeof execute !== 'function') {
    throw unavailable();
  }

  for (const [i, setter] of setters.entries()) {
    check();
    setter(modules[i]);
  }

  check();
  try {
    execute();
  } finally {
    publishing = false;
  }

  check();
  const missing = names.find((name) => !functions.has(name));
  if (missing !== undefined) {
    throw new LoadFailure(`Its module does not export ${missing}.`);
  }

  return functions;
}

/** One copy of the curated entry for each load of a contributor in a window, whichever of its roles imports it: the key is the signal that ends with the load. */
const copies = new WeakMap<AbortSignal, Readonly<Record<string, unknown>>>();

async function runtimeOf(
  authority: ExtensionAuthority,
  binding: ExtensionBinding,
  contributor: string,
): Promise<Readonly<Record<string, unknown>>> {
  const runtime = (await SHARED_V1[UI_RUNTIME_V2]()) as typeof Runtime;
  // What a lent binding comes to is no part of the window's entry: it is here before the contributor's code runs.
  await import('../../../../packages/omniviewdev-runtime/src/viewdata/lent');
  const scope = authority.contributorOf(binding);
  if (!scope) {
    throw new Withdrawn();
  }

  let copy = copies.get(scope.signal);
  if (!copy) {
    copy = contributorRuntime(contributor, runtime, scope);
    copies.set(scope.signal, copy);
  }

  return copy;
}

async function readRole(
  authority: ExtensionAuthority,
  binding: ExtensionBinding,
  role: Role,
  names: readonly string[],
  signal: AbortSignal,
  check: () => void,
): Promise<Exports> {
  check();
  // Importing Wails boots its platform transport. A browser-only shell must not boot that runtime to list or restore tabs.
  const { PluginManager } = await import('@omniviewdev/runtime/api');
  check();
  const peer = binding.offer.slice(0, binding.offer.indexOf('/'));
  const read = PluginManager.ReadExtensionAsset(peer, binding.contributorGeneration, role);
  const cancel = () => {
    void read.cancel().catch(() => {
      /* The lease, not native cancellation, fences the response. */
    });
  };

  if (signal.aborted) {
    cancel();
  } else {
    signal.addEventListener('abort', cancel, { once: true });
  }

  let source: string;
  try {
    source = await read;
  } catch (error) {
    throw new LoadFailure(`Its ${role} module could not be read.`, error, true);
  } finally {
    signal.removeEventListener('abort', cancel);
  }

  check();
  const entry = registration(source, role);
  check();
  const modules = entry.dependencies.length
    ? await Promise.all(
        entry.dependencies.map(async (name) =>
          name === UI_RUNTIME_V2 ? runtimeOf(authority, binding, peer) : SHARED_V1[name](),
        ),
      )
    : [];
  return link(entry, modules, names, check);
}

type Current = () => boolean;
type Flight = {
  readonly users: Set<Current>;
  readonly stop: AbortController;
  readonly result: Promise<Exports>;
};
// Different windows and re-admissions (even of the same bytes after a disconnect) never share this weak key.
// Cache only code, not a render, selection, invocation or result. The prepared source owns the lifetime of the key.
const bySource = new WeakMap<readonly string[], Exports | Flight>();

function start(
  authority: ExtensionAuthority,
  binding: ExtensionBinding,
  role: Role,
  names: readonly string[],
): Flight {
  const users = new Set<Current>();
  const stop = new AbortController();
  const check = () => {
    if (!stop.signal.aborted) {
      for (const current of users) {
        if (current()) {
          return;
        }
      }
    }

    throw new Withdrawn();
  };

  /** What a failure of the role is to the demands waiting for it: a withdrawal is not the contributor's fault. */
  const failure = (error: unknown): Error => {
    if (error instanceof Withdrawn) {
      return error;
    }

    if (error instanceof LoadFailure) {
      return error;
    }

    return error instanceof Unavailable
      ? new LoadFailure(`Its ${role} module is not valid.`)
      : new LoadFailure(`Its ${role} module threw while loading: ${messageOf(error)}`, error);
  };

  // Reserve the shared flight before the native call or any peer evaluation can reenter the host.
  const work = Promise.resolve().then(async () => {
    try {
      const functions = await readRole(authority, binding, role, names, stop.signal, check);
      check();
      bySource.set(names, functions);
      return functions;
    } catch (error) {
      throw failure(error);
    } finally {
      clearTimeout(timer);
      if (bySource.get(names) === flight) {
        bySource.delete(names);
      }
    }
  });
  // The app targets ES2023; only the test project can use Promise.withResolvers.
  // An expired flight stays in the cache, refused to new demands, until its underlying work actually settles.
  const timer = setTimeout(() => {
    stop.abort(EXTENSION_TIMEOUT);
  }, EXTENSION_DEADLINE_MS);
  const stopped = new Promise<never>((_, reject) => {
    stop.signal.addEventListener(
      'abort',
      () => {
        clearTimeout(timer);
        reject(
          stop.signal.reason === EXTENSION_TIMEOUT
            ? new LoadFailure(
                `Its ${role} module did not load within ${String(EXTENSION_DEADLINE_MS / 1000)} s.`,
              )
            : unavailable(),
        );
      },
      { once: true },
    );
  });
  const flight: Flight = { users, stop, result: Promise.race([work, stopped]) };
  bySource.set(names, flight);
  return flight;
}

/** The export list of a prepared source is unique per source lifetime AND role; names and versions alone are not keys. `name` is the export that is wanted: one of the offer's own. */
async function load(
  authority: ExtensionAuthority,
  demand: ExtensionDemand,
  role: Role,
  name: string,
  signal: AbortSignal,
): Promise<Callable> {
  const { binding } = demand;
  const current = () =>
    !document.hidden && !signal.aborted && !demand.signal.aborted && authority.current(demand);
  if (!current()) {
    throw unavailable();
  }

  const names = role === 'views' ? binding.viewExports : binding.featureExports;

  const began = performance.now();
  const entry = bySource.get(names) ?? start(authority, binding, role, names);
  let functions: Exports;
  if ('users' in entry) {
    const flight = entry;
    flight.users.add(current);
    const abandon = () => {
      if (!flight.users.size && !flight.stop.signal.aborted && bySource.get(names) === flight) {
        // A timed-out transport may ignore abort. Refuse that generation until the original native read settles.
        if (signal.reason !== EXTENSION_TIMEOUT) {
          bySource.delete(names);
        }

        flight.stop.abort(signal.reason);
      }
    };

    let cancel!: () => void;
    const withdrawn = new Promise<never>((_, reject) => {
      cancel = () => {
        flight.users.delete(current);
        // Hand off only an uninterrupted admission. A withdrawal followed immediately by a reload/Retry cannot adopt its old read.
        if (
          signal.reason !== EXTENSION_TIMEOUT &&
          authority.point(binding.point).includes(binding)
        ) {
          queueMicrotask(abandon);
        } else {
          abandon();
        }

        reject(unavailable());
      };
    });
    signal.addEventListener('abort', cancel, { once: true });
    try {
      functions = await Promise.race([flight.result, withdrawn]);
    } catch (error) {
      if (error instanceof LoadFailure) {
        authority.diagnostics.failed(binding, 'load', error.thrown, error.sentence);
      }

      throw error;
    } finally {
      signal.removeEventListener('abort', cancel);
      flight.users.delete(current);
    }
  } else {
    functions = entry;
  }

  // The role is loaded for this binding, by its own read or from the code that a sibling's read left: the failure it had is over, and the time is the wait (none for a hit).
  authority.diagnostics.timed(binding, 'load', performance.now() - began);

  const named = functions.get(name);
  if (!named || !current()) {
    throw unavailable();
  }

  return named;
}

/** A sidebar and a ready object outlet can share code; they never share scope or props. A surface the catalogue gives no links (the sidebar) may be told facts, never a resource's links. */
export async function loadExtensionBody(
  authority: ExtensionAuthority,
  demand: ExtensionDemand,
  surface: Surface,
): Promise<ExtensionBody> {
  const { binding } = demand;
  if (
    binding.placement !== surface ||
    binding.declaration.kind !== 'view' ||
    (!PLACEMENTS[surface].linked && binding.declaration.linked !== undefined)
  ) {
    throw unavailable();
  }

  return (await load(
    authority,
    demand,
    'views',
    binding.declaration.id,
    demand.signal,
  )) as ExtensionBody;
}

/**
 * A menu that opens a view has no feature. In particular it must not load the feature role as a side effect. A command's code is in this role too, and so is the `watch` of an item of a bar. `name` is the export wanted, and it is one of the offer's own (`offerExports`): the
 * `watch` of an item is under its id and its command, where it carries one, under the name `commandExportOf` gives. A name that is not the offer's is never loaded, whatever else the module exports.
 */
export async function loadExtensionFeature(
  authority: ExtensionAuthority,
  demand: ExtensionDemand,
  name: string,
  signal: AbortSignal,
): Promise<Feature> {
  const { declaration, placement } = demand.binding;
  const runs =
    (declaration.kind === 'section' && isPlacementOf('section', placement)) ||
    (declaration.kind === 'item' &&
      isPlacementOf('item', placement) &&
      (name === declaration.id || placementTakes(placement, 'command'))) ||
    (declaration.kind === 'menu' &&
      (declaration.action.kind === 'info' || declaration.action.kind === 'command') &&
      placementTakes(placement, declaration.action.kind));
  if (!runs || !offerExports(declaration).includes(name)) {
    throw unavailable();
  }

  return (await load(authority, demand, 'features', name, signal)) as Feature;
}
