import React from 'react';
import { CancelledError, hashKey, useQueryClient } from '@tanstack/react-query';
import { isConnectionReadinessCurrent } from '../connection/connectionReadiness';
import { PluginContext } from '../context/plugins/PluginContext';
import { usePanelVisible } from '../context/visibility/PanelVisibilityContext';
import { parseAppError } from '../errors/parseAppError';
import { useConnectionReadiness } from '../hooks/connection/useConnectionReadiness';
import { useInResourcePrefetchScope } from '../hooks/resource/prefetchScope';
import { useConnectionGeneration } from '../hooks/resource/useConnectionGeneration';
import type { Value } from '../resource/v2/domain';
import type { HostRecord } from '../resource/v2/host';
import type { SchemaAnswer } from '../resource/v2/schema';
import type { Binding, BindingProjection, ObjectBinding, ReadBinding, ResourcesBinding, SchemaBinding } from './binding';
import { openSourceDenial } from './failure';
import { bindingOpenOf } from './open';
import { acquireView, refreshView, registryFor, releaseView, setObserverHidden, type ViewAttempt, type ViewEntry, type ViewSpec } from './registry';
import { openSchemaView } from './schemaView';
import { failedState, idleState, loadingState, type DataState } from './state';
import { openView, recordsOf, type SourceViewSnapshot, type ViewOpen } from './store';

/**
 * What a binding's data is: the records of a `resources` binding, the one record (or none) of an `object` binding, the answer (or none yet) of a `schema` binding, the output (or none yet) of the action of a `read`
 * binding, and nothing of no binding.
 */
export type BindingData<B extends Binding | undefined> = B extends ResourcesBinding ? readonly HostRecord[]
  : B extends ObjectBinding ? HostRecord | undefined
    : B extends SchemaBinding ? SchemaAnswer | undefined
      : B extends ReadBinding ? Value | undefined : undefined;

/** What a panel gets of a binding. `data` and `state` are the same objects for as long as nothing about them changes. */
export interface BindingResult<Data> {
  readonly data: Data;
  /** The one state of the binding. Map it onto the words of a list or a detail page with `listSourceStateOf` and `detailStateOf`. */
  readonly state: DataState;
  /**
   * Reads the upstream again, once for every reader of it and at most once in 5 s for an upstream. It resolves when the host has taken the request and rejects when it could not; a view that went away
   * meanwhile is no failure. A binding that is not open reads nothing.
   */
  readonly refresh: () => Promise<void>;
}

type Shown = { readonly data: readonly HostRecord[] | HostRecord | SchemaAnswer | Value | undefined; readonly state: DataState };
type Published = Shown & { readonly key: string; readonly entry: ViewEntry };

const emptyRecords: readonly HostRecord[] = [];

/** What the shared registry holds a binding's view by. A schema binding's view is the schema view's: it holds no records. */
const specOf = (open: ViewOpen, source: Binding['source']): ViewSpec => ({
  pluginID: open.pluginID, connectionID: open.connection ?? '', open: () => source === 'schema' ? openSchemaView(open) : openView(open),
});

/**
 * What a binding of a source that this hook does not read says: it is refused. The graph hub is read by the host's own sections through a hook that is not public, and never by a plugin's code, which the host's window would answer
 * with far more than the plugin may read of the graph (`ctx.history` is one plugin, one recorded connection, the fields it picks and no runs).
 */
const unsupported: DataState = Object.freeze(failedState('UNSUPPORTED', undefined, 'This binding is not read through useBinding.'));

/** The sources that `useBinding` reads. A source of a binding that is none of them is refused. */
const served: readonly string[] = ['resources', 'object', 'schema', 'read'];

const shownOf = (snapshot: SourceViewSnapshot, source: Binding['source']): Shown => ({
  data: source === 'resources' ? recordsOf(snapshot.records) : source === 'schema' ? snapshot.schema : source === 'read' ? snapshot.read : snapshot.records.values().next().value,
  state: snapshot.state,
});

/**
 * Reads a binding: the data it names and the one state it is in. The host keeps one upstream for every reader of a binding, and the reader's `projection` never changes which; a binding that is `undefined` reads nothing (the state is
 * `idle`), so that a panel opens its data once it knows what it names. The binding opens once its connection is ready, and again when the connection is replaced. A plugin's own pages read the data of their own plugin, as `useResources`
 * does: the plugin of the page is the plugin of the binding.
 *
 * Views of `resources`, `object` and `schema` bindings linger with those of `useResources` (one whose source failed or was denied does not), so a quick remount can show what it already holds. A `read` view closes when its
 * last reader leaves.
 * The host is told whether the panel is shown: a view that nobody holds, and one whose every panel is hidden (`PanelVisibility`), is hidden. The host closes the view of a panel that stays hidden for 5 s and its upstream
 * with its last view (30 s later, for a source of resources), so a forgotten tab holds no watch of a plugin. A panel that is shown after that keeps the rows it held, as stale, until the host's current snapshot arrives.
 * An equal delivery changes nothing: the data and the state are the same objects, and nothing renders.
 */
export function useBinding<B extends Binding | undefined>(binding: B, projection?: BindingProjection): BindingResult<BindingData<B>> {
  // The compiler's cache would only hold what the state below already holds, in the bytes of every window's entry.
  'use no memo';
  const queryClient = useQueryClient();
  const speculative = useInResourcePrefetchScope();
  const context = React.useContext(PluginContext);
  // A value that is no binding of a source that a session, the catalog or the action hub answers (a plugin's code is not held to the types) is refused, whatever it names: the graph's among them. The hooks below read nothing for it.
  const refused = binding !== undefined && !served.includes(binding.source);
  const sessionBinding = refused ? undefined : binding;
  const named = sessionBinding && { ...sessionBinding, plugin: context?.pluginId ?? sessionBinding.plugin };
  const key = named ? hashKey([named, projection ?? null]) : '';
  /** What the first render of a key held: the open that its binding says. */
  const select = () => ({ key, source: named?.source, open: named && bindingOpenOf(named, projection) });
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
  // Whether the panel is shown, as the host surface around it says (`PanelVisibility`), and the function that tells the registry when it changes: the one of the view that this reader holds now.
  const panelVisible = usePanelVisible();
  const panelShown = React.useRef(panelVisible);
  const tellPanel = React.useRef<(shown: boolean) => void>(undefined);

  React.useEffect(() => {
    if (!registry || !open || !source || generation === undefined) return;
    const entry = acquireView(registry, viewKey, specOf(open, source), generation, speculative);
    let hidden = !panelShown.current;
    if (hidden) setObserverHidden(entry, true);
    tellPanel.current = (shown) => {
      if (hidden === !shown) return;
      hidden = !shown;
      setObserverHidden(entry, hidden);
    };
    let active = true;
    let unsubscribe = () => {};
    const publish = (shown: Shown) => { setPublished({ key: viewKey, entry, ...shown }); };
    const observe = (attempt: ViewAttempt) => {
      unsubscribe();
      const current = () => active && entry.attempt === attempt && isConnectionReadinessCurrent(pluginID, connectionID, generation);
      void attempt.client.then((client) => {
        if (!current()) return;
        let last: Shown | undefined;
        const update = () => {
          if (!current()) return;
          const next = shownOf(client.getSnapshot(), source);
          // Avoid dispatching even an equal state: React may render once before bailing out.
          if (last && last.data === next.data && last.state === next.state) return;
          publish(last = next);
        };
        unsubscribe = client.subscribe(update);
        update();
      }, (error: unknown) => {
        if (!current()) return;
        const problem = parseAppError(error);
        publish({ data: source === 'resources' ? emptyRecords : undefined, state: failedState(openSourceDenial(error)?.cause.code ?? problem.code, loadingState, problem.detail) });
      });
    };
    entry.listeners.add(observe);
    observe(entry.attempt);
    return () => { active = false; tellPanel.current = undefined; entry.listeners.delete(observe); unsubscribe(); releaseView(registry, viewKey, entry, source, hidden); };
  }, [registry, open, source, generation, viewKey, pluginID, connectionID, speculative]);

  // After the effect that holds the view, so that a reader that leaves releases the view before this effect has anything to say of its panel.
  React.useEffect(() => {
    panelShown.current = panelVisible;
    tellPanel.current?.(panelVisible);
  }, [panelVisible]);

  const entry = registry?.views.get(viewKey);
  const told = published?.key === viewKey && published.entry === entry ? published : undefined;
  // A view that stayed open since its last reader left shows its rows in the first commit of the next, once it has read them all.
  const snapshot = told ? undefined : entry?.attempt.view?.getSnapshot();
  const shown = told ?? (snapshot?.complete && source ? shownOf(snapshot, source) : undefined);
  const refresh = React.useCallback(async () => {
    const live = registry?.views.get(viewKey);
    if (!registry || !open || !source || !live || generation === undefined) return;
    await refreshView(registry, viewKey, live, specOf(open, source), generation).catch((error: unknown) => {
      if (!(error instanceof CancelledError)) throw error;
    });
  }, [registry, open, source, viewKey, generation]);
  if (refused) return { data: undefined, state: unsupported, refresh: async () => undefined } as BindingResult<BindingData<B>>;
  return {
    data: shown?.data ?? (source === 'resources' ? emptyRecords : undefined), state: shown?.state ?? (registry ? loadingState : idleState), refresh,
  } as BindingResult<BindingData<B>>;
}
