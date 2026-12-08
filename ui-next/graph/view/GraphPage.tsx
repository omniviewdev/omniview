import { useEffect, useMemo, useState, useSyncExternalStore } from 'react';
import type { Params } from '../../shell/core/tabs/types';
import { HOST_PLUGIN, type HostPageDefinition, type HostPageProps } from '../../plugins/host/hostPages';
import { pageMemoryOf } from '../../plugins/host/pageMemory';
import type { RecordedStore } from '../../shell/settings/model/recordedConnections';
import { useLocation } from '../../shell/tabs/hooks';
import { createGraphModel, TICK_MS } from '../core/model';
import { sayOf } from '../core/present';
import type { HistoryPort, KindsPort, Timers } from '../core/types';
import { GRAPH_PAGE, titleOf } from '../route';
import { PAGE } from '../words';
import { Centre } from './Centre';
import { Explorer } from './Explorer';
import { Inspector } from './Inspector';
import styles from './Page.module.css';
import { useInstantNow } from './useInstantNow';

// The Graph page: one model for each tab (`createGraphModel`), read with `useSyncExternalStore`, and three panes that draw what it says. Nothing here decides anything: the model keeps the request, reads, the states and the memory of the tab, and
// `present.ts` turns a state into the sentences and banners; the panes lay out kit parts. The page follows its tab's route (`followsRoute`): a link, Back or Forward that changes the route's parameters is handed to the model, which writes
// its own changes into the route.

/** What the page needs of the window besides the tab: the reads of the history, the names of the kinds, the setting that turns history on, and the clocks. The real ones are `index.ts`. */
export type GraphPageDeps = {
  readonly history: HistoryPort;
  readonly kinds: KindsPort;
  /** The window's list of the connections whose history is recorded. Made when the first page opens. */
  readonly recorded: () => RecordedStore;
  readonly clock: { readonly now: () => number; readonly tick: () => number };
  readonly timers: Timers;
  /** Why the page is not offered, if it is not (`HostPageDefinition.unavailable`). */
  readonly unavailable: () => string | undefined;
};

const NO_PARAMS: Params = Object.freeze({});

/** The viewer's own time zone: what `local` means. Absent where the platform names none. */
const viewerZone = (): string | undefined => Intl.DateTimeFormat().resolvedOptions().timeZone;

type BodyProps = HostPageProps & { readonly deps: GraphPageDeps };

function GraphPageBody({ tabs, tabId, connections, openSettings, deps }: BodyProps) {
  const location = useLocation(tabs, tabId);
  const route = location?.route;
  const params = route === undefined || route.kind === 'extension-view' ? NO_PARAMS : route.params;
  const [model] = useState(() =>
    createGraphModel(
      {
        history: deps.history,
        kinds: deps.kinds,
        connections: connections?.store,
        recorded: deps.recorded(),
        // A change the person makes is written into the route: the entry stays for what refines the view (the time, the steps) and is a new one for what moves it (another resource, another connection), so Back goes where they were.
        writeRoute: (written, how) => {
          const next = { plugin: HOST_PLUGIN, contribution: GRAPH_PAGE, params: written };
          if (how === 'replace') {
            tabs.replace(tabId, next);
          } else {
            tabs.navigate(tabId, { route: next }, { history: 'push', source: 'page' });
          }
        },
        memory: pageMemoryOf(tabs, tabId),
        clock: deps.clock,
        timers: deps.timers,
      },
      params,
    ),
  );
  useEffect(() => model.attach(), [model]);
  useEffect(() => {
    model.setRoute(params);
  }, [model, params]);

  const state = useSyncExternalStore(model.subscribe, model.getSnapshot);
  const now = useInstantNow(TICK_MS);
  const [timeZone] = useState(viewerZone);
  const say = useMemo(() => sayOf(state.ui.zone, timeZone, now), [state.ui.zone, timeZone, now]);
  const three = state.access.kind === 'ready';
  return (
    <div className={styles.page} data-panes={three ? 'three' : 'two'}>
      <Explorer model={model} state={state} say={say} />
      <Centre model={model} state={state} say={say} now={now} timeZone={timeZone} openSettings={openSettings} />
      {three ? <Inspector model={model} state={state} say={say} /> : null}
    </div>
  );
}

/** The page's definition for the window: registered with `registerHostPage`. Several tabs may show it, each with a model of its own; it is offered in a build that has a history, and a tab of it is named for the resource it shows. */
export function createGraphPage(deps: GraphPageDeps): HostPageDefinition {
  return {
    id: GRAPH_PAGE,
    title: PAGE,
    icon: 'network',
    singleton: false,
    layout: 'split',
    followsRoute: true,
    titleOf,
    unavailable: deps.unavailable,
    Page: (props) => <GraphPageBody {...props} deps={deps} />,
  };
}
