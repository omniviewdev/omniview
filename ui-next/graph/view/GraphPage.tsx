import { useGraphBinding } from '@omniviewdev/runtime/api';
import { visualSource, type VisualReader } from '@omniviewdev/runtime/ui/v2';
import {
  useCallback,
  useEffect,
  useMemo,
  useRef,
  useState,
  useSyncExternalStore,
  type KeyboardEvent,
  type ReactNode,
} from 'react';
import type { Params } from '../../shell/core/tabs/types';
import { type HostPageProps } from '../../shell/hostPages';
import { HOST_PLUGIN } from '../../shell/hostPages';
import { usePageMemory } from '../../shell/pageMemory';
import { followLiveStatus, type LiveStatusStore } from '../../shell/settings/model/liveStatus';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import { useDrawnPage, usePageLocation } from '../../shell/tabs/drawn';
import {
  createGraphModel,
  type GraphModel,
  type GraphModelDeps,
  type GraphSnapshot,
} from '../core/model';
import { sayOf, type Say } from '../core/present';
import type { HistoryPort, KindsPort, Timers } from '../core/types';
import { createWindowMemory, type WindowMemory } from '../core/windowMemory';
import { useRecordingActivity } from '../recordingActivity';
import { GRAPH_PAGE, requestOf } from '../route';
import { LANDMARK } from '../words';
import { Centre } from './Centre';
import { Explorer } from './Explorer';
import { ComparePane } from './Compare';
import { GraphFocus } from './GraphFocus';
import { Inspector } from './Inspector';
import styles from './Page.module.css';
import { useNarrow } from './useNarrow';
import { VersionPane } from './VersionPane';

// The Graph page: one model for each tab (`createGraphModel`), read with `useSyncExternalStore`, and three panes that draw what it says. Nothing here decides anything: the model keeps the request, reads, the states and the memory of the tab, and
// `present.ts` turns a state into the sentences and banners; the panes lay out kit parts. The page follows its tab's route (`followsRoute`): a link, Back or Forward that changes the route's parameters is handed to the model, which writes
// its own changes into the route. It follows the route of the entry it is drawn for (`usePageLocation`): once the tab is at another page, the Graph page held on screen while that page loads follows nothing and writes nothing.

/** What the page needs of the window besides the tab: the reads of the history, the names of the kinds, the graph settings and the clocks. The real ones are `body.ts`. */
export type GraphPageDeps = {
  readonly history: HistoryPort;
  /** The authority that is current for a kind, for the bindings of a resource (`GraphModelDeps.authority`). */
  readonly authority?: GraphModelDeps['authority'];
  /** Defaults to the same window store that draws resource glyphs. */
  readonly graphVisuals?: VisualReader;
  readonly kinds: KindsPort;
  /** The window's list of the connections whose history is recorded. Made when the first page opens. */
  readonly recorded: () => RecordedStore;
  /** The window's opt-in to reading status facts. Without it the page asks for none. */
  readonly liveStatus?: () => LiveStatusStore;
  readonly clock: { readonly now: () => number; readonly tick: () => number };
  readonly timers: Timers;
};

const NO_PARAMS: Params = Object.freeze({});

/** Below this width the three panes leave the graph's toolbar less than about 700 px, so the details pane starts closed. */
export const DETAILS_ROOM = 1400;

/** Below this width no pane fits beside another: they stand one above the other. A secondary window may be 640 px wide, less the shell's rail and sidebar. */
export const STACK_ROOM = 720;

/** What the pane at the end is given: it takes the focus when it is opened, Escape closes it, and the toggle takes the focus back when a pane that holds it goes. */
export type DetailsPaneProps = {
  readonly ref: (pane: HTMLElement | null) => (() => void) | undefined;
  readonly tabIndex: -1;
  readonly onKeyDown: (event: KeyboardEvent<HTMLElement>) => void;
};

/** The viewer's own time zone: what `local` means. Absent where the platform names none. */
const viewerZone = (): string | undefined => Intl.DateTimeFormat().resolvedOptions().timeZone;

/** The pane at the end: the details of what is selected in the graph, or of the version chosen in the list of versions. */
function Details({
  model,
  state,
  say,
  timeZone,
  pane,
}: {
  readonly model: GraphModel;
  readonly state: GraphSnapshot;
  readonly say: Say;
  readonly timeZone: string | undefined;
  readonly pane: DetailsPaneProps;
}) {
  if (state.request.view === 'history') {
    return <VersionPane model={model} state={state} say={say} timeZone={timeZone} pane={pane} />;
  }

  if (state.request.compare !== undefined) {
    return (
      <aside
        {...pane}
        className={styles.details}
        data-ov-area="content"
        aria-label={LANDMARK.inspector}
      >
        <ComparePane model={model} state={state} timeZone={timeZone} />
      </aside>
    );
  }

  return <Inspector model={model} state={state} say={say} pane={pane} />;
}

type BodyProps = HostPageProps & { readonly deps: GraphPageDeps; readonly shared: WindowMemory };

function GraphPageBody({ tabs, tabId, connections, openSettings, deps, shared }: BodyProps) {
  // The route of the entry this page was drawn for: a page the tab left, held on screen while the page it moved to loads, keeps its own and follows nothing.
  const location = usePageLocation(tabs, tabId);
  const route = location?.route;
  const params = route === undefined || route.kind === 'extension-view' ? NO_PARAMS : route.params;
  const memory = usePageMemory(tabs, tabId);
  const drawn = useDrawnPage();
  // The request the route says: the model takes it in an effect after the page is drawn for a route, so for a moment the model holds another.
  const routed = useMemo(() => requestOf(params).request, [params]);
  const [model] = useState(() =>
    createGraphModel(
      {
        history: deps.history,
        ...(deps.authority === undefined ? {} : { authority: deps.authority }),
        graphVisuals: deps.graphVisuals ?? visualSource,
        kinds: deps.kinds,
        connections: connections?.store,
        recorded: deps.recorded(),
        // A change the person makes is written into the route: the entry stays for what refines the view (the time, the steps) and is a new one for what moves it (another resource), so Back goes where they were; another connection is another tab, and this page stays. A page the tab has left writes
        // nothing: the route is the page's the tab is at.
        writeRoute: (written, how) => {
          if (drawn !== null && !drawn.current()) {
            return false;
          }

          const next = { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params: written };
          const result =
            how === 'replace'
              ? tabs.replace(tabId, next)
              : tabs.navigate(
                  tabId,
                  { route: next },
                  { history: 'push', source: 'page', byPage: tabs.sameArea(tabId, next) },
                );
          return result.status === 'noop' || (result.status === 'done' && result.id === tabId);
        },
        memory,
        clock: deps.clock,
        timers: deps.timers,
        window: shared,
      },
      params,
    ),
  );
  // The route is handed to the model before it is attached: a page opened on no connection adopts one while it attaches and writes it into the route, and the render that comes of that writes it back into the model, which then finds nothing to change. The other way round, the model is handed
  // the route it was opened with after it adopted, takes it for a change of connection, forgets what it read and adopts again, with a second read of what the host records and a second interest in the connection.
  useEffect(() => {
    model.setRoute(params);
  }, [model, params]);
  // The page host releases both effects while it retains a hidden tab. The window's choice is applied as the host answers it: until then the model keeps what it held, and a tab that is shown again is not blanked for a read that comes again.
  useEffect(() => {
    const preference = deps.liveStatus?.();
    return preference === undefined ? undefined : followLiveStatus(preference, model.setLiveStatus);
  }, [deps, model]);
  useEffect(() => model.attach(), [model]);

  const state = useSyncExternalStore(model.subscribe, model.getSnapshot);
  useRecordingActivity(
    state.request.plugin,
    state.request.connection,
    'recording' in state.access ? state.access.recording : undefined,
  );

  // What keeps the page current: the model says which reads of the host's graph arm it follows (nothing while it is not attached), the host holds one watch for each in the window and tells only what is new, and what each says is handed back to the model. The page reads nothing by
  // the clock, and a page that is let go of lets go of them all.
  const { info, feed, graph, details } = state.follows;
  const { data: graphData, state: graphState, refresh: graphRefresh } = useGraphBinding(graph);
  useEffect(() => {
    model.hearGraph(graph, { data: graphData, state: graphState, refresh: graphRefresh });
  }, [model, graph, graphData, graphState, graphRefresh]);
  const { data: infoData, state: infoState } = useGraphBinding(info);
  const { data: feedData, state: feedState } = useGraphBinding(feed);
  useEffect(() => {
    model.hearInfo(info, { data: infoData, state: infoState });
  }, [model, info, infoData, infoState]);
  useEffect(() => {
    model.hearFeed(feed, { data: feedData, state: feedState });
  }, [model, feed, feedData, feedState]);

  const [timeZone] = useState(viewerZone);
  const say = useMemo(
    () => sayOf(state.ui.zone, timeZone, state.now),
    [state.ui.zone, timeZone, state.now],
  );
  // The details pane: the person's choice, or open where the page has room for it beside the graph. History is read in it, so it starts open there at any width.
  const [page, narrow] = useNarrow<HTMLDivElement>(DETAILS_ROOM);
  const [, stacked] = useNarrow(STACK_ROOM, page);
  const offered = state.access.kind === 'ready' && state.request.view !== 'query';
  const history = state.request.view === 'history';
  const chosen = history ? state.ui.historyDetails : state.ui.details;
  const open = offered && (chosen === undefined ? history || !narrow : chosen === 'open');
  // The history of the resource the inspector is on is followed only while the inspector is drawn.
  const inspected = open ? details : undefined;
  const { data: detailsData, state: detailsState } = useGraphBinding(inspected);
  useEffect(() => {
    model.hearDetails(inspected, { data: detailsData, state: detailsState });
  }, [model, inspected, detailsData, detailsState]);
  const opening = useRef(false);
  const focusToggle = useCallback(() => {
    page.current?.querySelector<HTMLElement>('[data-graph-details-toggle]')?.focus();
  }, [page]);
  const paneRef = useCallback(
    (element: HTMLElement | null) => {
      if (element === null) {
        return undefined;
      }

      if (opening.current) {
        opening.current = false;
        element.focus();
      }

      return () => {
        if (element.contains(element.ownerDocument.activeElement)) {
          focusToggle();
        }
      };
    },
    [focusToggle],
  );
  // What a closed pane would say, which its toggle says for it: a read of the details that failed, or what the person selected.
  const failed = state.details?.kind === 'failed' || state.compare.detail.kind === 'failed';
  // The map of the kinds selects apart from a graph, and only while it is what Explore shows.
  const selected =
    state.selection !== undefined || (state.schema.shown && state.schema.selected !== undefined);
  const hidden =
    !offered || open || history
      ? undefined
      : failed
        ? 'failed'
        : selected
          ? 'selection'
          : undefined;
  const setOpen = (next: boolean) => {
    // Only a pane that this opens takes the focus: one that is open already stays where it is.
    opening.current = next && !open;
    model.setDetails(next ? 'open' : 'closed');
  };

  const pane: DetailsPaneProps = {
    ref: paneRef,
    tabIndex: -1,
    onKeyDown: (event) => {
      if (event.key === 'Escape' && !event.defaultPrevented) {
        event.preventDefault();
        focusToggle();
        setOpen(false);
      }
    },
  };

  return (
    <div
      ref={page}
      className={styles.page}
      data-panes={open ? 'three' : 'two'}
      data-stacked={stacked ? '' : undefined}
    >
      <GraphFocus state={state} drawn={routed} />
      <Explorer model={model} state={state} say={say} timeZone={timeZone} />
      <Centre
        model={model}
        state={state}
        say={say}
        timeZone={timeZone}
        openSettings={openSettings}
        details={offered ? { open, setOpen, hidden } : undefined}
      />
      {open ? (
        <Details model={model} state={state} say={say} timeZone={timeZone} pane={pane} />
      ) : null}
    </div>
  );
}

/** The page that a tab draws (`HostPageDefinition.Page`, which `page.tsx` makes the definition of). Several tabs may show it, each with a model of its own. The tabs of a window share what the page learnt of its connections and the resources it centred. */
export function createGraphBody(deps: GraphPageDeps): (props: HostPageProps) => ReactNode {
  const shared = createWindowMemory();
  return (props) => <GraphPageBody {...props} deps={deps} shared={shared} />;
}
