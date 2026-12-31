import React from 'react';
import { CancelledError, hashKey, useQueryClient } from '@tanstack/react-query';
import {
  isConnectionReadinessCurrent,
  requireConnectionReady,
} from '../connection/connectionReadiness';
import { onConnectionReturned } from '../connection/returned';
import { parseAppError } from '../errors/parseAppError';
import { useOwnerPluginId } from '../hooks/boundPlugin';
import { useConnectionReadiness } from '../hooks/connection/useConnectionReadiness';
import { useInResourcePrefetchScope } from '../hooks/resource/prefetchScope';
import { useConnectionGeneration } from '../hooks/resource/useConnectionGeneration';
import { useOldAnswer } from '../signals/live';
import type { Value } from '../resource/v2/domain';
import type { HostRecord } from '../resource/v2/host';
import type { SchemaAnswer } from '../resource/v2/schema';
import type {
  Binding,
  BindingProjection,
  CountsAnswer,
  CountsBinding,
  GraphAnswers,
  GraphFeed,
  GraphFeedRead,
  HandleBinding,
  LentBinding,
  ObjectBinding,
  PluginGraphBinding,
  PluginGraphRead,
  ProblemsAnswer,
  ProblemsBinding,
  ReadBinding,
  ResourcesBinding,
  SchemaBinding,
} from './binding';
import { openAnswerView } from './answerView';
import { openSourceDenial } from './failure';
import { hiddenPausePassed } from './limits';
import { bindingOpenOf, dataOf, isComplete, UNREADABLE, type ConnectionBinding } from './open';
import {
  acquireView,
  holdBinding,
  refreshView,
  registryFor,
  releaseView,
  useViewObserver,
  type ViewAttempt,
  type ViewEntry,
  type ViewSpec,
} from './registry';
import { RefusedToldContext } from './listStanding';
import { handleRefused, useOpenedHandle } from './handleBinding';
import { LentReaderContext, lentLoaded } from './lentReader';
import {
  failedState,
  idleState,
  loadingState,
  ownState,
  refusedState,
  type DataState,
} from './state';
import { openView, recordsOf, type SourceViewSnapshot, type ViewOpen } from './store';
import { openingTraces, tracedState } from './trace';
import { useWindowBinding } from './useGraphBinding';

/**
 * What a binding's data is: the records of a `resources` binding, the one record (or none) of an `object` binding, the answer (or none yet) of a `schema` or a `counts` binding, the output (or none yet) of the action of a `read`
 * binding, the rows of the list (none yet until the host answers) of a `problems` binding, the answer of a plugin page's `graph` binding, or for `history` and `changes` its first page and deltas (none yet until the host answers), and nothing of no binding.
 */
export type BindingData<B extends Binding | PluginGraphBinding | undefined> =
  B extends PluginGraphBinding
    ? | {
          readonly [Read in PluginGraphRead]: Read extends GraphFeedRead
            ? GraphFeed<Read>
            : GraphAnswers[Read];
        }[B['read']]
      | undefined
    : B extends ResourcesBinding
      ? readonly HostRecord[]
      : B extends ObjectBinding | HandleBinding
        ? HostRecord | undefined
        : B extends SchemaBinding
          ? SchemaAnswer | undefined
          : B extends CountsBinding
            ? CountsAnswer | undefined
            : B extends ProblemsBinding
              ? ProblemsAnswer | undefined
              : B extends ReadBinding
                ? Value | undefined
                : undefined;

/** What a panel gets of a binding. `data` and `state` are the same objects for as long as nothing about them changes. */
export interface BindingResult<Data> {
  readonly data: Data;
  /** The one state of the binding. Map it onto the words of a list or a detail page with `listSourceStateOf` and `detailStateOf`. */
  readonly state: DataState;
  /**
   * Which delivery `data` came from, 0 before the host has answered. It goes up by one when the host delivers an answer and either that answer replaces `data` with another object, or the binding was not steadily `ready` on that
   * data when it came: any status-only event (loading, replaced, reset, failed, unavailable, denied, not found, a view opened again) since the last answer counts, and then an answer that equals `data` is fresh too. An equal answer
   * delivered while the binding is steadily `ready` on that data changes nothing and renders nothing. An event that tells only a status, and an answer that the host withholds, never move it: the runtime keeps `data` through those.
   * After a withdrawal or any non-ready state, `data` is fresh exactly when `generation` is greater than the value you saw then. It holds for every source: the answer of a `schema` binding is delivered with each event that carries it,
   * that of a `read` binding with each run of its action that the host tells, and that of a graph binding with each answer and, for a feed, each delta. Readers that share a binding's view see the same number, and it only goes up
   * for a reader that stays: it carries on when the connection is replaced and the binding is read again.
   */
  readonly generation: number;
  /**
   * Names the snapshot that `data` is of while the host vouches for it: the same through the changes that follow the snapshot, and another at the next one, also when that one repeats the same data. Absent while nothing vouches for
   * `data`: before the first snapshot, for rows of a snapshot that is still read, and from a reset, a resynchronisation, a lapse of access or a source that no longer follows until the next snapshot. Readers of a view see the same name. A binding that
   * reads no records has none.
   */
  readonly publication?: string | undefined;
  /**
   * Reads the upstream again, once for every reader of it and at most once in 5 s for an upstream. It resolves when the host has taken the request, and for a binding that stood refused or failed
   * when the host has answered it (the binding itself says nothing new while it is read again); it rejects when the host could not take it, and a view that went away meanwhile is no failure. A binding that is not open reads nothing.
   */
  readonly refresh: () => Promise<void>;
}

type Shown = {
  readonly data:
    | readonly HostRecord[]
    | HostRecord
    | SchemaAnswer
    | CountsAnswer
    | ProblemsAnswer
    | Value
    | undefined;
  readonly state: DataState;
  readonly answers: number;
  readonly publication?: string | undefined;
  /** The source refused a part of the list. */
  readonly inPart?: boolean;
};
type Published = Shown & { readonly key: string; readonly entry: ViewEntry };

const emptyRecords: readonly HostRecord[] = [];

/** What the shared registry holds a binding's view by. The view of a schema or a counts binding holds one answer and no records. */
const specOf = (
  open: ViewOpen,
  source: ConnectionBinding['source'],
  bindingKey: string,
): ViewSpec => ({
  pluginID: open.pluginID,
  connectionID: open.connection ?? '',
  open: (signal) =>
    source === 'schema' || source === 'counts'
      ? openAnswerView(open, source, signal)
      : openView(open, signal),
  bindingKey,
});

/**
 * What a binding of a source that this hook does not read says: it is refused. A graph binding is served only under a plugin's page (`PluginGraphBinding`): the host's own sections read the whole graph through a hook that is not public.
 */
const unsupported: DataState = Object.freeze(
  failedState('UNSUPPORTED', undefined, 'This binding is not read through useBinding.'),
);

/** The sources that `useBinding` reads through a session, the catalog or the action hub. The graph, under a plugin's page only, and the problems are read apart (`useWindowBinding`). A source of a binding that is none of them is refused. */
const served: readonly string[] = ['resources', 'object', 'schema', 'read', 'counts'];

const shownOf = (snapshot: SourceViewSnapshot, source: ConnectionBinding['source']): Shown => ({
  data:
    source === 'resources'
      ? recordsOf(snapshot.records)
      : source === 'schema' || source === 'counts'
        ? snapshot.answer
        : source === 'read'
          ? snapshot.read
          : snapshot.records.values().next().value,
  state: snapshot.state,
  answers: snapshot.answers,
  publication: snapshot.readableGeneration,
  inPart: source === 'resources' && !!snapshot.status?.refused,
});

/** The denial that a reader is told in place of a list of which a part was refused, one for each state of it. */
const denials = new WeakMap<DataState, DataState>();
function deniedInPart(state: DataState): DataState {
  let denial = denials.get(state);
  if (!denial) denials.set(state, (denial = Object.freeze(failedState('FORBIDDEN', state))));
  return denial;
}

/**
 * Reads a binding: the data it names and the one state it is in. The host keeps one upstream for every reader of a binding, and the reader's `projection` never changes which; a binding that is `undefined` reads nothing (the state is
 * `idle`), so that a panel opens its data once it knows what it names. The binding opens once its connection is ready, and again when the connection is replaced. A plugin's own pages read the data of their own plugin:
 * the plugin of the page is the plugin of the binding.
 *
 * Views of `resources`, `object`, `schema` and `counts` bindings linger (one whose source failed or was denied does not), so a quick remount can show what it already holds. A `read` view closes when its
 * last reader leaves.
 * The host is told whether the panel is shown: a view that nobody holds, and one whose every panel is hidden (`PanelVisibility`), is hidden. The host closes the view of a panel that stays hidden for 5 s and its upstream
 * with its last view. A source of resources stays, with no view, for as long as the host has the memory for it. A panel that is shown after that keeps the rows it held, as stale, until the host's current snapshot arrives.
 * An equal delivery changes nothing: the data and the state are the same objects, and nothing renders, unless the binding was not steadily `ready` (see `generation`), when the answer is fresh and renders once.
 *
 * The binding and the projection are taken as data alone (`dataOf`), and one that lacks what its open reads is refused. The plugin of a binding is the one the render is for (`useOwnerPluginId`), over what the binding says, so that the code of a
 * plugin's bundle, which the loader binds to it, learns from an answer nothing of another plugin's types. What the plugin of a contributed view's page lends it is read with `usePageObject`, `useObject` and `useObjects` (`lentHooks.ts`).
 */
export function useBinding<B extends Binding | PluginGraphBinding | undefined>(
  binding: B,
  projection?: BindingProjection,
): BindingResult<BindingData<B>> {
  return useRead(binding, projection, false) as BindingResult<BindingData<B>>;
}

/** A binding that names `of` is of another plugin's data, and only the hooks of a contributed view write one: by hand it is refused, with the words that say what to write. */
const byHand: DataState = Object.freeze(
  failedState(
    'UNSUPPORTED',
    undefined,
    "useBinding reads your own plugin. Read what the page's plugin lends with usePageObject, useObject or useObjects.",
  ),
);

/** [useBinding], and for the hooks of a contributed view (`lends`) also of what the page's plugin lends it (`lent.ts`), which the Go host decides. */
export function useRead(
  binding: Binding | LentBinding | PluginGraphBinding | undefined,
  projection: BindingProjection | undefined,
  lends: boolean,
): BindingResult<unknown> {
  // The compiler's cache would only hold what the state below already holds, in the bytes of every window's entry.
  'use no memo';
  const queryClient = useQueryClient();
  const speculative = useInResourcePrefetchScope();
  // The plugin is the host's: the bound one of a bundle's code, else the context of a page that has one.
  const owner = useOwnerPluginId();
  // The host's too: who reads another plugin's data, where the render is of a contributed view.
  const lent = React.useContext(LentReaderContext);
  const refusedTold = React.useContext(RefusedToldContext);
  // The caller's values are read here once. What is decided, hashed and sent below is these copies of their data, never the values themselves.
  const taken = dataOf(binding);
  const cut = dataOf(projection);
  const unreadable = taken === UNREADABLE || cut === UNREADABLE;
  const asked = unreadable ? undefined : (taken as Binding | PluginGraphBinding | undefined);
  // A graph binding is read through the graph's own view, under a plugin's page only, with the plugin of the page written into it. Outside a plugin's page it is refused, and reads nothing.
  const isGraph = asked?.source === 'graph';
  const graphBinding =
    isGraph && owner !== undefined
      ? ({
          source: 'graph' as const,
          read: (asked as PluginGraphBinding).read,
          request: (asked as PluginGraphBinding).request,
          plugin: owner,
        } as PluginGraphBinding & { readonly plugin: string })
      : undefined;
  // A problems binding is of no connection either. Under a plugin's page the plugin of the page is written into it, whatever it says.
  const isProblems = asked?.source === 'problems';
  const apart = useWindowBinding(
    isProblems
      ? { ...(asked as ProblemsBinding), plugin: owner ?? (asked as ProblemsBinding).plugin }
      : graphBinding,
  );
  // A value that is no binding of a source that a session, the catalog or the action hub answers (a plugin's code is not held to the types) is refused, whatever it names, and so is one that lacks what its open reads. The hooks below read nothing
  // for it.
  // A binding that names `of` is of another plugin's data: a contributor's reader says what it comes to, and no other reader has one.
  const ofAnother = typeof asked === 'object' && asked !== null && 'of' in asked;
  const lending =
    ofAnother && lends && lent ? lentLoaded.select?.(asked as object, lent) : undefined;
  const unserved =
    unreadable ||
    (ofAnother && !lending) ||
    (asked !== undefined && !isGraph && !isProblems && !served.includes(asked?.source as string));
  const sessionBinding =
    unserved || isGraph || isProblems ? undefined : (asked as ConnectionBinding | undefined);
  const written = lending
    ? lending.binding
    : sessionBinding && { ...sessionBinding, plugin: owner ?? sessionBinding.plugin };
  const contributor = lending?.contributor;
  // An object binding by handle is that of the subject the host says the handle names, once it has said.
  // Only the handle is replaced: what else the binding says (`require`, `representation`) goes to the host with the subject. A handle that is no text names nothing, and the binding is refused as incomplete.
  const { handle: given, ...rest } = (
    written?.source === 'object' && !('subject' in written) ? written : {}
  ) as Partial<HandleBinding>;
  const handle = typeof given === 'string' ? given || undefined : undefined;
  // A lent row's handle is opened as the contributor that was given it, for a row of the plugin that lends it, in the connection of the page alone.
  const opened = useOpenedHandle(
    queryClient,
    contributor ?? written?.plugin,
    handle,
    written?.plugin,
  );
  const elsewhere =
    lending && opened?.subject && opened.subject.route.connection !== lending.connection;
  const candidate =
    handle === undefined
      ? written
      : elsewhere
        ? undefined
        : opened?.subject && {
            ...(rest as Omit<HandleBinding, 'handle'>),
            subject: opened.subject,
          };
  const refused =
    unserved ||
    (candidate !== undefined && !isComplete(candidate)) ||
    (isGraph && owner === undefined);
  const named = refused ? undefined : candidate;
  const taking = cut as BindingProjection | undefined;
  // A lent view is its own: it is never the view of the owner's page, or of another contributor.
  const key = named
    ? hashKey(
        contributor === undefined ? [named, taking ?? null] : [named, taking ?? null, contributor],
      )
    : '';
  /** What the first render of a key held: the open that its binding says. */
  const select = () => ({
    key,
    source: named?.source,
    open: named && bindingOpenOf(named, taking, contributor),
  });
  const [held, setHeld] = React.useState(select);
  let selection = held;
  if (held.key !== key) {
    selection = select();
    setHeld(selection);
  }
  const { open, source } = selection;
  // A plugin to name keeps the readiness hook from reading the page's context for none, and a binding that is not open reads no readiness.
  const pluginID = open?.pluginID ?? 'none';
  const connectionID = open?.connection ?? '';
  const { phase } = useConnectionReadiness({ pluginID, connectionID, enabled: open !== undefined });
  const generation = useConnectionGeneration(pluginID, connectionID, open !== undefined);
  const registry = open && phase === 'connected' ? registryFor(queryClient) : undefined;
  const viewKey = open && generation !== undefined ? hashKey([key, generation]) : '';
  const [published, setPublished] = React.useState<Published>();
  const observer = useViewObserver();
  const reads = open !== undefined;

  // The binding is held for as long as this reader reads it, through the views of every connection generation, so that the count of its fresh answers is kept for the view that replaces one.
  React.useEffect(
    () => (reads ? holdBinding(registryFor(queryClient), key) : undefined),
    [queryClient, key, reads],
  );

  React.useEffect(() => {
    if (!registry || !open || !source || generation === undefined) return;
    const panel = observer.current;
    const entry = acquireView(
      registry,
      viewKey,
      specOf(open, source, key),
      generation,
      speculative,
      panel,
    );
    let active = true;
    let unsubscribe = () => {};
    const publish = (shown: Shown) => {
      setPublished({ key: viewKey, entry, ...shown });
    };
    const observe = (attempt: ViewAttempt) => {
      unsubscribe();
      const current = () =>
        active &&
        entry.attempt === attempt &&
        isConnectionReadinessCurrent(pluginID, connectionID, generation);
      void attempt.client.then(
        (client) => {
          if (!current()) return;
          let last: Shown | undefined;
          const update = () => {
            if (!current()) return;
            const next = shownOf(client.getSnapshot(), source);
            // Avoid dispatching even an equal state: React may render once before bailing out.
            if (
              last &&
              last.data === next.data &&
              last.state === next.state &&
              last.answers === next.answers &&
              last.publication === next.publication &&
              last.inPart === next.inPart
            )
              return;
            publish((last = next));
          };
          unsubscribe = client.subscribe(update);
          update();
        },
        (error: unknown) => {
          if (!current()) return;
          const problem = parseAppError(error);
          const state = refusedState(problem, openSourceDenial(error));
          publish({
            data: source === 'resources' ? emptyRecords : undefined,
            state: tracedState(state, openingTraces.get(attempt.opening)),
            answers: 0,
          });
        },
      );
    };
    entry.listeners.add(observe);
    observe(entry.attempt);
    return () => {
      active = false;
      entry.listeners.delete(observe);
      unsubscribe();
      releaseView(registry, viewKey, panel, source);
    };
  }, [
    registry,
    open,
    source,
    generation,
    viewKey,
    key,
    pluginID,
    connectionID,
    speculative,
    observer,
  ]);

  const entry = registry?.views.get(viewKey);
  const told = published?.key === viewKey && published.entry === entry ? published : undefined;
  // A view that stayed open since its last reader left shows its rows in the first commit of the next, once it has read them all.
  const snapshot = told ? undefined : entry?.attempt.view?.getSnapshot();
  const listed = told ?? (snapshot?.complete && source ? shownOf(snapshot, source) : undefined);
  const shown: Shown | undefined =
    listed?.inPart && (named as ResourcesBinding).type !== refusedTold
      ? { data: emptyRecords, state: deniedInPart(listed.state), answers: listed.answers }
      : listed;
  const again = opened?.again;
  const failed = shown?.state.phase === 'failed' || shown?.state.phase === 'unavailable';
  const refresh = React.useCallback(async () => {
    again?.();
    const live = registry?.views.get(viewKey);
    if (!registry || !open || !source || !live || generation === undefined) return;
    // A failed read asks first whether the connection is still there. The host may have ended it without this window hearing, and a page offers to connect again only for a connection it knows to be gone. One that is not there rejects the refresh: the host took none.
    if (failed) {
      await requireConnectionReady(pluginID, connectionID);
    }
    await refreshView(registry, viewKey, live, specOf(open, source, key), generation).catch(
      (error: unknown) => {
        if (!(error instanceof CancelledError)) throw error;
      },
    );
  }, [registry, open, source, viewKey, generation, key, again, failed, pluginID, connectionID]);
  // A server that answers again keeps its sources current by itself: what is read only once is read again here.
  const once =
    source === 'schema' ||
    source === 'counts' ||
    source === 'read' ||
    (named as ResourcesBinding | undefined)?.updates === 'none';
  React.useEffect(
    () =>
      once
        ? onConnectionReturned((plugin, connection) => {
            if (plugin === pluginID && connection === connectionID)
              void refresh().catch(() => undefined);
          })
        : undefined,
    [once, pluginID, connectionID, refresh],
  );
  // The count is the view's, added to what the binding's readers had before the view opened, so every reader of the view reports the same number. With no view (the connection is not ready) a reader reports what it last told.
  const answered = entry
    ? entry.base + (shown?.answers ?? 0)
    : published
      ? published.entry.base + published.answers
      : 0;
  // What is shown of a server that does not answer is old, and the page says since when.
  const kept = Array.isArray(shown?.data) ? shown.data.length > 0 : shown?.data !== undefined;
  useOldAnswer(
    kept && shown?.state.phase === 'unavailable' && shown.state.asOf !== undefined
      ? Date.parse(shown.state.asOf)
      : undefined,
  );
  // A list's data is a list whatever is wrong with its binding.
  const stopped =
    lending?.refused ??
    (elsewhere
      ? ownState('not-found', loadingState)
      : ofAnother && !lends
        ? byHand
        : refused
          ? unsupported
          : undefined);
  if (stopped)
    return {
      data: asked?.source === 'resources' ? emptyRecords : undefined,
      state: stopped,
      generation: 0,
      refresh: async () => undefined,
    };
  if (isGraph || isProblems) return apart as BindingResult<unknown>;
  // A row of another plugin's says where it is, as the view may link to it.
  const data =
    contributor === undefined
      ? shown?.data
      : lentLoaded.targets?.(
          shown?.data,
          lending!,
          lent!,
          shown !== undefined && shown.state.phase !== 'loading',
        );
  return {
    data: data ?? (source === 'resources' ? emptyRecords : undefined),
    state:
      shown?.state.phase === 'ready' && hiddenPausePassed(entry?.hiddenAt)
        ? ownState('loading', shown.state)
        : (shown?.state ??
          (opened?.error
            ? handleRefused(opened.error)
            : registry || (handle && !named)
              ? loadingState
              : idleState)),
    generation: answered,
    publication: shown?.publication,
    refresh,
  };
}
