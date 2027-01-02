import type * as Runtime from '@omniviewdev/runtime/ui/v2';
import { endingWith } from '../../../../packages/omniviewdev-runtime/src/hooks/boundPlugin';
import { boundCalls } from '../../boundCalls';
import { draftHook } from '../../draftHook';
import { unsavedHook } from '../../unsavedHook';
import { useOpenPage, viewParamsHook } from '../../viewParamsHook';
import { useViewTitle } from '../../viewTitleHook';

// What a contributor's code is given when it imports `@omniviewdev/runtime/ui/v2` (A29): a copy of the curated entry in which every plugin ID is the contributor's, so that a view of a contributor reads the data of the contributor's own backend and of no other plugin's, but for
// what the plugin of the page it is on lends it (`useBinding` with `of`). The
// shared entry that the owners' pages import is never handed to a contributor. Nothing here is a sandbox: a contributor is trusted code in the host's realm (R10), so this closes what the host links, not what a script can reach on `globalThis`.

/** What the host counts of the calls that one load of a contributor makes through its copy: written by the copy, read by whoever shows it (`ExtensionAuthority.backendCalls`, for the Extensions page). */
export type RuntimeCalls = {
  /** Every call of the copy: a hook counts once for each render that calls it, and a function a hook handed back, or `openLogSession`, once for each call. The pure helpers are not calls. */
  calls: number;
  /** The calls the copy refused (its load was withdrawn, or the plugin has no backend) and the failures that the runtime told the window's activity centre of for the contributor's views. A failure that a hook hands back as state (`error`, a `phase` of `error`) is the view's to show, and is not counted. */
  failed: number;
  /** The latest call, by the name the copy knows it by, and when it was made. */
  last?: { readonly call: string; readonly at: number };
};

/** The load of the contributor that a copy belongs to, as the authority knows it (`ExtensionAuthority.contributorOf`). */
export type RuntimeScope = {
  /** Ends when the window withdraws that load. The copy answers nothing after it, and what it opened is closed. */
  readonly signal: AbortSignal;
  /** False for a plugin with no process: it has nothing to read from. `undefined` when the inventory did not say, and the host answers the call. */
  readonly backend: boolean | undefined;
  /** The contributor is linked to its source tree, and each edit of it is another load. */
  readonly dev?: boolean | undefined;
  /** What the inventory calls the contributor, where it gives a name. */
  readonly name?: string | undefined;
  readonly calls: RuntimeCalls;
};

/** Pure helpers, and the window's visuals (the host resolves them for the window, not for a plugin): they take no plugin ID, so the contributor gets the entry's own. */
type Passed =
  | 'addressKey'
  | 'connectionIdentity'
  | 'connectionVisualKey'
  | 'coverageUnitsOf'
  | 'describedVisualKey'
  | 'detailStateOf'
  | 'exactAt'
  | 'exactBody'
  | 'folderVisualKey'
  | 'isCancelledError'
  | 'jsonToValue'
  | 'linkedRead'
  | 'listSourceStateOf'
  | 'readField'
  | 'parseAppError'
  | 'populationOf'
  | 'resourceVisualKey'
  | 'scopeKeyOf'
  | 'sortedScope'
  | 'typeVisualKey'
  | 'unobservedSet'
  | 'useVisual'
  | 'useWatchedVisual'
  | 'valueToJSON'
  | 'visualSource';
/** Graph helpers and deeply frozen presets grant no graph access. */
const GRAPH = [
  'axisChangesOf',
  'defaultVersionRow',
  'gapSpansOf',
  'ghostOf',
  'graphAttributes',
  'graphHintAttributes',
  'graphLensChoices',
  'graphLenses',
  'hueOf',
  'idOfEdge',
  'instantOfVersionRow',
  'joinTail',
  'joinVersions',
  'membersOf',
  'notedGroups',
  'offeredGraphLenses',
  'projectGraph',
  'recordedOfVersion',
  'roleOf',
  'sameNeighbourhood',
  'sceneOf',
  'settledMillis',
  'versionAt',
  'versionDetailOf',
  'versionRowsOf',
  'versionsCompare',
  'visualOf',
  'withGhost',
] as const satisfies ReadonlyArray<keyof typeof Runtime>;
type PassedGraph = (typeof GRAPH)[number];
/** Given as a frozen copy: the entry's own object is shared by every plugin and by the host. */
type Copied = 'ErrorTypes';
/** `useFindings` and `useConnectionFindings` (a contributor is given no handle to read through), native roots, owner data and the running of a backend's action (`callAction`, `runAction`), and a create with its runs (`createObject`, `newPress`, `useRun`, `useRuns`, `RunLine`) are capabilities of a plugin's own pages, not its contributions: the copy a contributor is given is made for reads, and an action changes or reveals something on a person's press. Opening a resource moves the window to another page, which a person's press does and a contributor's background code does not: a Body draws a link to a row it was given (`to={{ linked: handle }}`), and the host opens what the row names, or one to a view of its own plugin (`to={{ page, params }}`, `useOpenPage`); its other links open nothing. */
type Withheld =
  | 'actionRunResultOf'
  | 'RunLine'
  | 'callAction'
  | 'createObject'
  | 'extensionRootOf'
  | 'newPress'
  | 'openResource'
  | 'pluginData'
  | 'runAction'
  | 'telemetry'
  | 'useActionRun'
  | 'useConnectionFindings'
  | 'useFindings'
  | 'useRun'
  | 'useRuns';
/** Every other export reads or opens something of a plugin, so each is bound. A name added to the entry does not build here until it is classified. */
type Bound = Exclude<keyof typeof Runtime, Passed | PassedGraph | Copied | Withheld>;

/**
 * The curated entry as one contributor sees it: every plugin-ID parameter is the contributor's, whatever the caller passes or omits, and a call made after its load was withdrawn, or for a plugin with no process, is refused with a sentence. A log session that it opens
 * is closed when the load ends, and a function that a hook handed back is refused from then on too. Every call is counted in `scope.calls`. The copy has no prototype and is frozen, so that nothing of the entry is reached through it and nothing in it can be replaced.
 */
export function contributorRuntime(
  contributor: string,
  runtime: typeof Runtime,
  scope: RuntimeScope,
): Readonly<Record<string, unknown>> {
  // `lent`: the call reads what the page's plugin lends (`usePageObject`, `useObject`, `useObjects`), which needs that plugin's backend and none of the contributor's.
  const ready = (call: string, lent = false): void => {
    const { calls } = scope;
    calls.calls++;
    calls.last = { call, at: Date.now() };
    const refusal = scope.signal.aborted
      ? 'Its load was withdrawn, so it can read nothing more.'
      : scope.backend === false && !lent
        ? 'It has no backend, so it has no data to read.'
        : undefined;
    if (refusal !== undefined) {
      calls.failed++;
      throw new Error(refusal);
    }
  };

  // The log sessions that the copy opened: the end of the load closes them, and so does the close of the store, which lets it go. They are held strongly. Nothing in a store refers to the object that the copy hands back, so a weak
  // reference would be collected with the contributor's last use of it, and the topics of its session would stay subscribed while the host's session went on streaming for a view that nobody shows.
  const stores = new Set<{ readonly close: () => Promise<void> }>();
  scope.signal.addEventListener(
    'abort',
    () => {
      for (const store of stores) {
        try {
          void store.close().catch(() => undefined);
        } catch {
          /* A store that cannot be closed costs no other its close. */
        }
      }

      stores.clear();
    },
    { once: true },
  );

  /** Keeps a store that the copy opened until it is closed or the load ends, and hands back its members with a close that lets it go. */
  const track = <Store extends { readonly close: () => Promise<void> }>(store: Store): Store => {
    stores.add(store);
    /* oxlint-disable typescript/promise-function-async -- the answer is the store's own promise, the same one for every call, as its close gives it */
    return Object.freeze({
      ...store,
      close: () => {
        stores.delete(store);
        return store.close();
      },
    });
    /* oxlint-enable typescript/promise-function-async */
  };

  // A function that a hook hands back (`connect`, `retry`, `refresh`, `refetch`) is the runtime's own and outlives the call, so what fences the call fences it: a result is wrapped as far as its members' members, and each function in it has a twin that is counted and refused once
  // the load is withdrawn. The twin of a function, and the wrapper of an object, is the same for as long as the original is.
  const twins = new WeakMap<WeakKey, unknown>();
  const fence = <T>(value: T, call: string, depth = 0, lent = false): T => {
    if (typeof value === 'function') {
      let twin = twins.get(value);
      if (!twin) {
        twin = function (this: unknown, ...args: unknown[]) {
          ready(call, lent);
          return Reflect.apply(value, this, args);
        };

        twins.set(value, twin);
      }

      return twin as T;
    }

    // Only a plain object is wrapped: a class instance, an error, a date or a map has state that a proxy cannot reach.
    if (
      depth === 2 ||
      typeof value !== 'object' ||
      value === null ||
      ![Object.prototype, null].includes(Reflect.getPrototypeOf(value))
    ) {
      return value;
    }

    let twin = twins.get(value);
    if (!twin) {
      twin = new Proxy(value, {
        get: (target, key) =>
          fence(Reflect.get(target, key), `${call}.${String(key)}`, depth + 1, lent),
      });
      twins.set(value, twin);
    }

    return twin as T;
  };

  // Every plugin ID of a call is the contributor's, as a page's is its plugin's (`boundCalls.ts`).
  const own = boundCalls(contributor, runtime);
  const bound = {
    // It reads nothing of anyone, so it is neither counted nor refused: a form that is drawn once more as its load ends must not throw.
    useUnsaved: unsavedHook(contributor, scope.signal, scope.dev === true, scope.name),
    useViewTitle,
    useViewParams: viewParamsHook(contributor, scope.dev === true),
    useOpenPage,
    useDraft: draftHook(contributor, scope.signal, scope.dev === true, scope.name),
    useConnectionReadiness: (options) => {
      ready('useConnectionReadiness');
      return fence(own.useConnectionReadiness(options), 'useConnectionReadiness');
    },
    useConnectionMetadata: (options) => {
      ready('useConnectionMetadata');
      return fence(own.useConnectionMetadata(options), 'useConnectionMetadata');
    },
    useConnections: (options) => {
      ready('useConnections');
      return fence(own.useConnections(options), 'useConnections');
    },
    useResourceTypes: (options) => {
      ready('useResourceTypes');
      return fence(own.useResourceTypes(options), 'useResourceTypes');
    },
    useResolvedResourceTarget: (options) => {
      ready('useResolvedResourceTarget');
      return fence(own.useResolvedResourceTarget(options), 'useResolvedResourceTarget');
    },
    // The binding is rebuilt from what the caller wrote, once, with the contributor's plugin last, so that what it reads is the contributor's own plugin's. One that names `of` the runtime refuses, with the words that say what to write.
    useBinding: <B extends Runtime.Binding | Runtime.PluginGraphBinding | undefined>(
      binding: B,
      projection?: Runtime.BindingProjection,
    ) => {
      // What the caller wrote is read once, and everything below is decided on what was read: a member that answers another value the next time is not asked twice.
      const taken: { of?: unknown; plugin?: string } | undefined = binding && {
        ...(binding as { of?: unknown; plugin?: string }),
      };
      // One that names `of` needs no backend of the contributor's to be refused, with the words that say what to write.
      ready('useBinding', typeof taken?.of === 'string');
      if (taken) {
        taken.plugin = contributor;
      }

      const copied = taken as unknown as Exclude<B, undefined>;
      // Like callAction, an action needs a person's press, and a contributor reads no graph: the entry's `useBinding` serves a graph binding to the page of a plugin only (`PluginGraphBinding`), and a contributor is
      // not that page. Check the copy we pass on and refuse serialization hooks that could substitute another source.
      const source: unknown = copied?.source;
      if (
        copied &&
        (source === 'read' ||
          source === 'graph' ||
          (source !== undefined && typeof source !== 'string') ||
          'toJSON' in copied)
      ) {
        scope.calls.failed++;
        throw new Error(
          source === 'graph'
            ? 'Extension views cannot read the graph.'
            : 'Extension views cannot open read actions.',
        );
      }

      return fence(own.useBinding(copied, projection), 'useBinding') as Runtime.BindingResult<
        Runtime.BindingData<B>
      >;
    },
    // What the page's plugin lends is read by the entry's own hooks, which take the plugin and the connection from the page and the Go host's decision: under the contributor's bound calls every hook inside would ask about the contributor's connection.
    usePageObject: (projection) => {
      ready('usePageObject', true);
      return fence(runtime.usePageObject(projection), 'usePageObject', 0, true);
    },
    useObject: (row, projection) => {
      // A linked row may be of the contributor's own plugin, and then it is its backend that is asked.
      const lent = !(row && 'plugin' in row && row.plugin === contributor);
      ready('useObject', lent);
      return fence(runtime.useObject(row, projection), 'useObject', 0, lent);
    },
    // The type is checked by the runtime and the host, not by the copy: what a contributor's types say of it are its own project's (`requires.gen.ts`).
    useObjects: ((type: never, options?: Runtime.ObjectsOptions) => {
      ready('useObjects', true);
      return fence(runtime.useObjects(type, options), 'useObjects', 0, true);
    }) as typeof Runtime.useObjects,
    // A session that a signal hook opens ends with the load, though the view that asked may still stand.
    useSignalCatalog: (subject) => {
      ready('useSignalCatalog');
      return fence(
        endingWith(scope.signal, () => own.useSignalCatalog(subject)),
        'useSignalCatalog',
      );
    },
    useSignalQuery: (options) => {
      ready('useSignalQuery');
      return fence(
        endingWith(scope.signal, () => own.useSignalQuery(options)),
        'useSignalQuery',
      );
    },
    useTableSignalDemand: (options) => {
      ready('useTableSignalDemand');
      return fence(
        endingWith(scope.signal, () => own.useTableSignalDemand(options)),
        'useTableSignalDemand',
      );
    },
    useSignalEvents: (options) => {
      ready('useSignalEvents');
      return fence(
        endingWith(scope.signal, () => own.useSignalEvents(options)),
        'useSignalEvents',
      );
    },
    // The imperative twin of `useConnections`, for a command: asked once, as the contributor's plugin, and refused once its load is withdrawn. The copy is fenced per LOAD and not per run of a command, because it cannot tell which run a call comes from: after a command's deadline, its offer turned off
    // or the connection to the host lost its `signal` aborts and `openPage` and `copyText` refuse, but a call that its code goes on to make here is refused only when the contributor's load is withdrawn (`extension-api-v1.md`, "Commands", "Your backend").
    // oxlint-disable-next-line typescript/promise-function-async -- a refused call throws, as every other function of the copy does, and does not reject: async would change what the table of the copy's refusals says
    listConnections: (options) => {
      ready('listConnections');
      return own.listConnections(options);
    },
    openLogSession: (request, options) => {
      ready('openLogSession');
      return track(own.openLogSession(request, options));
    },
    openSignalLogs: (request, options) => {
      ready('openSignalLogs');
      return track(own.openSignalLogs(request, options));
    },
  } satisfies { readonly [K in Bound]: (typeof Runtime)[K] };

  const graph = Object.fromEntries(GRAPH.map((name) => [name, runtime[name]]));

  const {
    addressKey,
    connectionIdentity,
    connectionVisualKey,
    coverageUnitsOf,
    describedVisualKey,
    detailStateOf,
    exactAt,
    exactBody,
    folderVisualKey,
    isCancelledError,
    jsonToValue,
    linkedRead,
    listSourceStateOf,
    readField,
    parseAppError,
    populationOf,
    resourceVisualKey,
    scopeKeyOf,
    sortedScope,
    typeVisualKey,
    unobservedSet,
    useVisual,
    useWatchedVisual,
    valueToJSON,
    visualSource,
  } = runtime;
  return Object.freeze(
    Object.assign(Object.create(null) as Record<string, unknown>, bound, {
      addressKey,
      connectionIdentity,
      connectionVisualKey,
      coverageUnitsOf,
      describedVisualKey,
      detailStateOf,
      exactAt,
      exactBody,
      folderVisualKey,
      isCancelledError,
      jsonToValue,
      linkedRead,
      listSourceStateOf,
      parseAppError,
      populationOf,
      readField,
      resourceVisualKey,
      scopeKeyOf,
      sortedScope,
      typeVisualKey,
      unobservedSet,
      useVisual,
      useWatchedVisual,
      valueToJSON,
      visualSource,
      ErrorTypes: Object.freeze({ ...runtime.ErrorTypes }),
      ...graph,
    }),
  );
}
