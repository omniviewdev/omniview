import { replaceEqualDeep } from '@tanstack/react-query';
import { parseAppError } from '../errors/parseAppError';
import { observeEventsLink, onEventsReconnect } from '../eventsReconnect';
import type { ViewDataEvent, ViewDataOpened } from '../resource/v2/host';
import type { GraphRead } from './binding';
import * as ViewData from './client';
import { openSourceDenial } from './failure';
import { freshAnswers } from './freshness';
import { busyWait, retryWait } from './retry';
import {
  failedState,
  loadingState,
  ownState,
  refusedState,
  withdraws,
  type DataState,
} from './state';
import { closeHostView, listenToView, viewVisibility } from './store';

/** What a graph view holds now: the answer (a feed's `{ first, deltas }`), and the one state of its binding. An equal delivery is the same object. */
export interface GraphSnapshot {
  readonly data: unknown;
  readonly state: DataState;
  /**
   * How many fresh answers the host has delivered to this view: an `answer` event (and for a feed each `delta`) that replaces the data with another object, or that is told after any status-only event since the last fresh
   * answer (loading, replaced, reset, failed, unavailable, denied, not found, a view opened again), even if it equals the data held. An equal answer told while the view is steadily `ready` changes nothing. A status alone and an
   * answer that the host withholds are none. It is 0 before the first.
   */
  readonly answers: number;
}

export interface GraphViewClient {
  subscribe(listener: () => void): () => void;
  getSnapshot(): GraphSnapshot;
  /** A graph panel is shown only while both its surface and its window are shown. */
  visible(shown: boolean): Promise<void>;
  /** Reads the upstream again, at most once in 5 s for an upstream; a view that failed, or that the host no longer holds, is opened again. */
  refresh(): Promise<void>;
  /** Closes the view and answers when the host has. It never rejects: the host retires the views of a window with the window. */
  close(): Promise<void>;
}

/** The deltas a feed keeps for its reader. More than that are not kept: the view asks for the first page again, as it does for a gap. */
const MAX_DELTAS = 256;
/** At most this many gap resyncs in `RESYNC_WINDOW_MS`: past it the view fails. */
const MAX_RESYNCS = 3;
const RESYNC_WINDOW_MS = 10_000;

/** The states in which the host tells nothing of what it withheld: what the view held is no longer the reader's to hold. */
const withholds = (state: DataState): boolean =>
  state.phase === 'denied' || state.phase === 'not-found';

/**
 * Opens a view of a graph binding at the host and keeps what it tells: the answer of the read, in full each time it differs from the last, or for a feed its first page and then each delta of the watch, in order. The view is built in generations, as a
 * view of a source session is: an event that opens a generation has the sequence `1`, and each later one the next; an event out of order asks the host for the view again (`Sync`, at most 3 in 10 s), and a `reset` waits for the next generation. The
 * events come on the one topic of the window, told apart by the id of the view, through the one listener of the window (`listenToView`). What a state of the host withholds (a denial, a subject that is gone) clears what the view holds, and the
 * panel's visibility is told to the host (`Visible`): the host closes the view of a window that stays hidden for 5 s, and the view is opened again when the window is shown.
 */
export async function openGraphView(
  request: ViewData.OpenRequest,
  read: GraphRead,
  signal: AbortSignal,
): Promise<GraphViewClient> {
  const feed = read === 'changes' || read === 'history';
  const asking: ViewData.OpenRequest = { ...request, document: ViewData.DOCUMENT };
  let opened: ViewDataOpened = await ViewData.Open(asking, signal);
  let unsubscribe: (() => void) | undefined;
  let closed = false;
  let failed = false;
  let denied = false;
  let closing: Promise<void> | undefined;
  /** The view waits for the first event of a generation. */
  let awaiting = true;
  let generation: string | undefined;
  let sequence = BigInt(0);
  let first: unknown;
  let deltas: unknown[] = [];
  let hostState: DataState | undefined;
  let resyncs: number[] = [];
  /** The events connection went down since the view was last built: the host may have said things that were not heard. */
  let behind = false;
  let snapshot: GraphSnapshot = { data: undefined, state: loadingState, answers: 0 };
  const fresh = freshAnswers();
  let recovery: Promise<void> | undefined;
  /** How often in a row the host was too busy to read, and the wait before it is asked again. */
  let busyReads = 0;
  let askingAgain: ReturnType<typeof setTimeout> | undefined;
  const listeners = new Set<() => void>();

  const dataNow = (): unknown =>
    first === undefined ? undefined : feed ? { first, deltas } : first;
  const stateNow = (): DataState => {
    if (failed) return failedState('INTERNAL', hostState ?? loadingState);
    if (closed) return ownState('idle', hostState);
    if (awaiting || askingAgain !== undefined) return ownState('loading', hostState);
    if (behind && hostState?.freshness === 'live') return { ...hostState, freshness: 'stale' };
    return hostState ?? loadingState;
  };
  /**
   * Tells what changed to the readers. A generation that opens gives its first answer as it is, and not as the object the reader holds when it says the same: the host builds a view again when what a
   * reader follows may be stale in ways the answer does not hold (a reset of a feed), and a reader that is given the same object would never know.
   */
  function publish(opens = false, delivered = false) {
    const data = opens ? dataNow() : replaceEqualDeep(snapshot.data, dataNow());
    const state = replaceEqualDeep(snapshot.state, stateNow());
    const next: GraphSnapshot = {
      data,
      state,
      answers: fresh.applied({
        accepted: delivered,
        changed: data !== snapshot.data,
        phase: state.phase,
      }),
    };
    if (
      next.data === snapshot.data &&
      next.state === snapshot.state &&
      next.answers === snapshot.answers
    )
      return;
    snapshot = next;
    for (const listener of [...listeners]) listener();
  }

  function fail() {
    if (closed || failed || denied) return;
    failed = true;
    publish();
  }

  /** A host that was too busy to read is asked again by itself, and the reader keeps what it holds meanwhile. It is told once the host has been busy for too long. */
  function askAgainWhenBusy(state: DataState) {
    clearTimeout(askingAgain);
    askingAgain = undefined;
    const wait = state.error?.class === 'busy' ? busyWait(busyReads++) : undefined;
    if (wait === undefined) {
      if (state.phase === 'ready') busyReads = 0;
      return;
    }
    const view = opened;
    askingAgain = setTimeout(() => {
      ViewData.Refresh(view.viewId).catch(() => {
        if (view !== opened) return;
        askingAgain = undefined;
        publish();
      });
    }, wait);
  }

  function stopView(): Promise<void> {
    clearTimeout(askingAgain);
    askingAgain = undefined;
    if (unsubscribe) {
      visibility.detach();
      unsubscribe();
      unsubscribe = undefined;
      closing = closeHostView(opened);
    }
    return closing ?? Promise.resolve();
  }

  const visibility = viewVisibility(() => reopen());
  let panelShown = true;
  const visibilityChanged = () =>
    visibility.visible(panelShown && (typeof document === 'undefined' || !document.hidden));
  if (typeof document !== 'undefined')
    document.addEventListener('visibilitychange', visibilityChanged);

  function resync() {
    if (closed || failed || !unsubscribe) return;
    awaiting = true;
    const now = Date.now();
    resyncs = resyncs.filter((time) => now - time < RESYNC_WINDOW_MS);
    if (resyncs.length >= MAX_RESYNCS) {
      fail();
      return;
    }
    resyncs.push(now);
    publish();
    const asked = opened;
    void ViewData.Sync(asked.viewId).catch((error: unknown) => {
      if (closed || denied || asked !== opened || !unsubscribe) return;
      if (parseAppError(error).code === 'NOT_FOUND') void reopen();
      else fail();
    });
  }

  function deny(state: DataState) {
    denied = true;
    awaiting = failed = false;
    hostState = state;
    first = undefined;
    deltas = [];
    void stopView();
    publish();
  }

  function accept(event: ViewDataEvent) {
    if (closed || denied || event.viewId !== opened.viewId) return;
    // The host retired this view and dropped the answers ahead of its denial, possibly including sequence 1.
    if (event.kind === 'status' && event.state?.phase === 'denied') {
      deny(event.state);
      return;
    }
    if (failed) return;
    if (event.kind === 'reset') {
      awaiting = true;
      publish();
      return;
    }
    let opens = false;
    if (awaiting) {
      if (
        (event.kind !== 'answer' && event.kind !== 'status') ||
        event.sequence !== '1' ||
        !event.viewGeneration ||
        event.viewGeneration === generation
      )
        return;
      generation = event.viewGeneration;
      sequence = BigInt(0);
      awaiting = behind = false;
      first = undefined;
      deltas = [];
      opens = true;
    }
    if (
      !/^[1-9][0-9]*$/.test(event.sequence) ||
      event.viewGeneration !== generation ||
      BigInt(event.sequence) !== sequence + BigInt(1)
    ) {
      resync();
      return;
    }
    sequence = BigInt(event.sequence);
    let delivers = false;
    switch (event.kind) {
      case 'answer':
        first = event.graph?.answer;
        deltas = [];
        delivers = true;
        break;
      case 'delta':
        if (
          !feed ||
          first === undefined ||
          event.graph?.delta === undefined ||
          deltas.length >= MAX_DELTAS
        ) {
          resync();
          return;
        }
        deltas = [...deltas, event.graph.delta];
        delivers = true;
        break;
      case 'status':
        break;
      default:
        resync();
        return;
    }
    if (event.state) {
      hostState = replaceEqualDeep(hostState, event.state);
      if (withholds(event.state)) {
        first = undefined;
        deltas = [];
      }
      askAgainWhenBusy(event.state);
    }
    publish(opens, delivers && !withdraws(event.state));
  }

  function listen(view: ViewDataOpened) {
    opened = view;
    unsubscribe = listenToView(view.viewId, view.pullCursor, accept, fail, visibility.expired);
  }

  async function reopen(explicit = false): Promise<void> {
    if (
      closed ||
      denied ||
      (!explicit &&
        (failed || snapshot.state.phase === 'failed' || snapshot.state.phase === 'denied'))
    )
      return;
    recovery ??= (async () => {
      const stopped = stopView();
      failed = false;
      awaiting = true;
      resyncs = [];
      publish();
      await stopped;
      for (let attempt = 0; !closed && !denied; attempt++) {
        if (visibility.deferWhileHidden(explicit)) return;
        let replacement: ViewDataOpened | undefined;
        try {
          replacement = await ViewData.Open(asking, signal);
          if (closed) {
            void closeHostView(replacement);
            return;
          }
          generation = undefined;
          listen(replacement);
          await ViewData.Sync(replacement.viewId);
          if (!closed && !denied) visibility.attach(replacement.viewId);
          return;
        } catch (error) {
          if (closed || denied) return;
          const refusal = openSourceDenial(error);
          if (refusal) {
            deny(
              refusal.notLent
                ? refusedState(parseAppError(error), refusal)
                : failedState(refusal.cause.code, hostState),
            );
            return;
          }
          // Release this listener and its window slot before attempting another open, even on the last failure.
          await stopView();
          const delay = retryWait(
            error,
            attempt,
            !!replacement && parseAppError(error).code === 'NOT_FOUND',
          );
          if (closed || denied) return;
          if (delay === undefined) {
            fail();
            return;
          }
          awaiting = true;
          publish();
          await new Promise<void>((resolve) => {
            setTimeout(resolve, delay);
          });
        }
      }
    })().finally(() => {
      recovery = undefined;
    });
    return recovery;
  }

  listen(opened);
  visibility.attach(opened.viewId);
  void visibilityChanged();
  const stopReconnect = onEventsReconnect(() => {
    void reopen();
  });
  const stopLink = observeEventsLink((heard) => {
    if (heard !== 'down') return;
    behind = true;
    publish();
  });
  // A page that goes (a reload, a closed window) lets go of its view, and one that comes back from the page cache opens another.
  const pageGone = () => {
    void stopView();
  };
  const pageBack = (event: PageTransitionEvent) => {
    if (event.persisted) void reopen();
  };
  if (typeof window !== 'undefined') {
    window.addEventListener('pagehide', pageGone);
    window.addEventListener('pageshow', pageBack);
  }
  const stopListening = () => {
    stopReconnect();
    stopLink();
    if (typeof window !== 'undefined') {
      window.removeEventListener('pagehide', pageGone);
      window.removeEventListener('pageshow', pageBack);
    }
    if (typeof document !== 'undefined')
      document.removeEventListener('visibilitychange', visibilityChanged);
  };
  try {
    await ViewData.Sync(opened.viewId);
  } catch (error) {
    if (parseAppError(error).code === 'NOT_FOUND') await reopen();
    else if (!denied) {
      closed = true;
      stopListening();
      void stopView();
      throw error;
    }
  }
  return {
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    getSnapshot: () => snapshot,
    visible(shown) {
      panelShown = shown;
      return visibilityChanged();
    },
    async refresh() {
      denied = false;
      if (failed || recovery || !unsubscribe) return reopen(true);
      const asked = opened;
      try {
        await ViewData.Refresh(asked.viewId);
      } catch (error) {
        if (closed || denied || recovery || asked !== opened) return recovery;
        if (parseAppError(error).code === 'NOT_FOUND') return reopen(true);
        throw error;
      }
    },
    close() {
      if (!closed) {
        closed = true;
        stopListening();
        listeners.clear();
      }
      return stopView();
    },
  };
}
