import React from 'react';
import { hashKey } from '@tanstack/react-query';
import { usePanelVisible } from '../context/visibility/PanelVisibilityContext';
import { parseAppError } from '../errors/parseAppError';
import {
  BINDING_VERSION,
  type GraphAnswers,
  type GraphBinding,
  type GraphFeed,
  type GraphFeedRead,
  type ProblemsAnswer,
  type ProblemsBinding,
} from './binding';
import { openSourceDenial } from './failure';
import type { GraphSnapshot } from './graph';
import { openWhenFree } from './retry';
import { idleState, loadingState, refusedState, type DataState } from './state';
import type { BindingResult } from './useBinding';

/** What a graph binding's data is: the answer of its read, or a feed's first page and deltas; nothing until the host has answered. */
export type GraphData<B extends GraphBinding> = B['read'] extends GraphFeedRead
  ? GraphFeed<B['read']> | undefined
  : GraphAnswers[B['read']] | undefined;

/**
 * Reads a graph binding: the answer of one read of the graph hub, and the one state it is in. It is the host's own hook, and no plugin's: the answer is that of the host's window (its links, its stubs, its detail), far beyond what a plugin is told,
 * so it is not exported through `ui/v2`. A plugin's page reads six of the reads through `useBinding` (`PluginGraphBinding`), which names the page's plugin in the binding and has the host narrow it.
 *
 * The host holds one watch of the hub for every reader of the binding in a window, reads the answer again when the hub says that what it depends on changed, and tells this window only an answer that differs from the last; the runtime asks the hub
 * for nothing and holds no timer. A feed (`changes`, `history`) is told as its first page and then each delta of the watch, in order. A binding that is `undefined` reads nothing (the state is `idle`), and a window that is hidden when the
 * panel mounts opens nothing until it is shown, and one that stays hidden for 5 s has its view closed by the host and opened again when it is shown. `refresh` reads again, and opens the view again when it could not be opened.
 */
export function useGraphBinding<B extends GraphBinding>(
  binding: B | undefined,
): BindingResult<GraphData<B> | undefined> {
  return useWindowBinding(binding) as BindingResult<GraphData<B> | undefined>;
}

/** What a view of the window holds, whether its answer is a graph's or one that is told whole. */
type Held = {
  readonly data?: GraphSnapshot['data'];
  readonly answer?: unknown;
  readonly state: DataState;
  readonly answers: number;
};
type HeldClient = {
  subscribe(listener: () => void): () => void;
  getSnapshot(): Held;
  visible(shown: boolean): Promise<void>;
  refresh(): Promise<void>;
  close(): Promise<void>;
};

/** Reads a binding of no connection: a graph binding, or a problems binding, whose view is the window's own and none of the views that connections share. */
export function useWindowBinding(
  binding: GraphBinding | ProblemsBinding | undefined,
): BindingResult<unknown> {
  // The compiler's cache would only hold what the state below already holds.
  'use no memo';
  const key = binding ? hashKey([binding]) : '';
  // `read` is the graph's verb, and absent for a problems binding.
  const select = () => ({
    key,
    text: binding && JSON.stringify({ ...binding, binding: BINDING_VERSION }),
    read: binding?.source === 'graph' ? binding.read : undefined,
  });
  const [held, setHeld] = React.useState(select);
  let selection = held;
  if (held.key !== key) {
    selection = select();
    setHeld(selection);
  }
  const { text, read } = selection;
  // Another attempt opens the view again: the one that was made could not be, or the code of the view could not be loaded.
  const [attempt, setAttempt] = React.useState(0);
  // `base` is what the reader had been told before this view's own answers: a view counts from 0, and the reader's count only goes up, so a reader that is given another view carries on from where it was. A view that is closed
  // leaves its answers in `base` and no snapshot, so that a view of the same binding that opens after it (the binding came back) neither shows the old one nor counts from 0.
  const [told, setTold] = React.useState<{
    readonly key: string;
    readonly attempt: number;
    readonly snapshot: Held | undefined;
    readonly base: number;
  }>();
  const opened = React.useRef<HeldClient | undefined>(undefined);
  const panelVisible = usePanelVisible();
  const panelShown = React.useRef(panelVisible);
  React.useEffect(() => {
    panelShown.current = panelVisible;
    void opened.current?.visible(panelVisible);
  }, [panelVisible]);

  React.useEffect(() => {
    if (text === undefined) return;
    const stop = new AbortController();
    let unsubscribe = () => {};
    let view: HeldClient | undefined;
    const tell = (snapshot: Held) => {
      setTold((held) => {
        if (held?.snapshot === snapshot && held.key === key && held.attempt === attempt)
          return held;
        const base =
          held === undefined
            ? 0
            : held.key === key && held.attempt === attempt
              ? held.base
              : held.base + (held.snapshot?.answers ?? 0);
        return { key, attempt, snapshot, base };
      });
    };
    // The client of each view comes with the first binding of its kind, and not with the entry of every window: a static import would put it in the entry, which `check:ui-build` holds to a budget.
    const load = async (): Promise<() => Promise<HeldClient>> => {
      if (read !== undefined) {
        const { openGraphView } = await import('./graph');
        return () => openGraphView({ binding: text }, read, stop.signal);
      }
      const { openAnswerView } = await import('./answerView');
      return () =>
        openAnswerView(
          { request: { binding: text }, pluginID: '', resourceType: '' },
          'problems',
          stop.signal,
        );
    };
    const open = () => {
      load()
        .then(async (view) => (stop.signal.aborted ? undefined : openWhenFree(view, stop.signal)))
        .then(
          (client) => {
            if (!client) return;
            if (stop.signal.aborted) {
              void client.close();
              return;
            }
            view = opened.current = client;
            if (!panelShown.current) void client.visible(false);
            unsubscribe = client.subscribe(() => {
              tell(client.getSnapshot());
            });
            tell(client.getSnapshot());
          },
          (error: unknown) => {
            if (stop.signal.aborted) return;
            const problem = parseAppError(error);
            tell({
              data: undefined,
              state: refusedState(problem, openSourceDenial(error)),
              answers: 0,
            });
          },
        );
    };
    // A window that is hidden when its panel mounts asks the host for nothing until it is shown.
    let stopWaiting = () => {};
    if (typeof document !== 'undefined' && document.hidden) {
      const shown = () => {
        if (document.hidden) return;
        stopWaiting();
        open();
      };
      document.addEventListener('visibilitychange', shown);
      stopWaiting = () => {
        document.removeEventListener('visibilitychange', shown);
      };
    } else {
      open();
    }
    return () => {
      stop.abort();
      stopWaiting();
      unsubscribe();
      opened.current = undefined;
      void view?.close();
      setTold(
        (held) =>
          held && {
            key: '',
            attempt: -1,
            snapshot: undefined,
            base: held.base + (held.snapshot?.answers ?? 0),
          },
      );
    };
  }, [key, text, read, attempt]);

  const refresh = React.useCallback(async () => {
    const view = opened.current;
    if (view) await view.refresh();
    else setAttempt((count) => count + 1);
  }, []);
  const snapshot = told?.key === key && told.attempt === attempt ? told.snapshot : undefined;
  const generation =
    (told === undefined
      ? 0
      : told.key === key && told.attempt === attempt
        ? told.base
        : told.base + (told.snapshot?.answers ?? 0)) + (snapshot?.answers ?? 0);
  const data =
    read === undefined ? (snapshot?.answer as ProblemsAnswer | undefined) : snapshot?.data;
  return {
    data,
    state: snapshot?.state ?? (text === undefined ? idleState : loadingState),
    generation,
    refresh,
  };
}
