import { replaceEqualDeep } from '@tanstack/react-query';
import { parseAppError } from '../errors/parseAppError';
import { onEventsReconnect } from '../eventsReconnect';
import type { ViewDataEvent, ViewDataOpened } from '../resource/v2/host';
import type { SchemaAnswer } from '../resource/v2/schema';
import * as ViewData from './client';
import { openSourceDenial, sourceSyncFailure } from './failure';
import { lostOpens, retryWait } from './retry';
import { freshAnswers } from './freshness';
import {
  failedState,
  loadingState,
  ownState,
  refusedState,
  withdraws,
  type DataState,
} from './state';
import {
  closeHostView,
  listenToView,
  viewVisibility,
  type SourceViewClient,
  type SourceViewSnapshot,
  type ViewOpen,
} from './store';
import { addListener } from '../listen';

/** The sources whose answer is told whole. */
export type AnswerSource = 'schema' | 'counts' | 'problems' | 'organization' | 'union';

/** A host that breaks the order of a view's events more than this often in the window of time fails the view, so that it never loops. */
const MAX_RESYNCS = 3;
const RESYNC_WINDOW_MS = 10_000;

/**
 * The editor's document as a page draws it: the host renders a normalized draft-07 document whose root is a definition, and the document is rooted there with a `$ref` that stays in the same document (flattening a definition
 * would break a recursive one). A document that does not hold its root is invalid, and says so. An answer with no document (a field, an absent schema, a failure) is told as it is.
 */
function rootedAnswer(answer: SchemaAnswer): SchemaAnswer {
  if (answer.status !== 'available' || (answer.document === undefined && answer.root === undefined))
    return answer;
  const { document, root, ...observed } = answer;
  let rendered: unknown = document?.schema;
  // Some transports hand over the document as its JSON text.
  if (typeof rendered === 'string') {
    try {
      rendered = JSON.parse(rendered) as unknown;
    } catch {
      return { ...observed, status: 'invalid', code: 'INVALID_REQUEST' };
    }
  }
  const schema =
    typeof rendered === 'object' && rendered !== null && !Array.isArray(rendered)
      ? (rendered as Record<string, unknown>)
      : undefined;
  const definitions =
    typeof schema?.definitions === 'object' && schema.definitions !== null
      ? (schema.definitions as Record<string, unknown>)
      : undefined;
  const prefix = '#/definitions/';
  if (
    !document ||
    !schema ||
    !definitions ||
    !root ||
    !/^#\/definitions\/n[1-9]\d*$/.test(root) ||
    !Object.prototype.hasOwnProperty.call(definitions, root.slice(prefix.length))
  ) {
    return { ...observed, status: 'invalid', code: 'INVALID_REQUEST' };
  }
  return {
    ...answer,
    document: { documentId: document.documentId, schema: { ...schema, $ref: root } },
  };
}

/** Opens the host's view of the binding. A refusal of the caller is told as the runtime tells every refusal to read. */
async function openHostView(
  request: ViewData.OpenRequest,
  signal?: AbortSignal,
): Promise<ViewDataOpened> {
  try {
    return await ViewData.Open(request, signal);
  } catch (error) {
    throw openSourceDenial(error) ?? error;
  }
}

/** The view of an answer. */
export interface AnswerViewClient extends SourceViewClient {
  /** Goes on with another binding, of a source whose views can: a `union`. A view that is opened again is opened for it. */
  change(binding: string): Promise<void>;
}

/**
 * Opens the view of a `schema`, a `counts`, a `problems`, an `organization` or a `union` binding. The host tells it the answer whole, in events of the kind that the source names, that count up within a delivery, and the delivery starts again (a new generation, from the sequence 1) when the view is synced or
 * the host builds it again: an event out of order makes the view ask for a new delivery, at most three times in 10 s. An event that tells the answer and an event that tells only the state are told alike, and an equal one changes
 * nothing (the answer and the state are the same objects, and nothing renders), unless the view was not steadily `ready` since its last fresh answer: then an equal answer is fresh (`answers`) and tells the readers. It shares the store's one
 * listener for the window's topic, and its reopen after a reconnect.
 */
export async function openAnswerView(
  { request: asked }: ViewOpen,
  source: AnswerSource,
  signal?: AbortSignal,
): Promise<AnswerViewClient> {
  let request = asked;
  let opened = await openHostView(request, signal);
  let snapshot: SourceViewSnapshot = {
    records: new Map(),
    complete: false,
    state: loadingState,
    answers: 0,
  };
  const fresh = freshAnswers();
  /** What the host last said of the binding. */
  let hostState: DataState | undefined;
  let generation: string | undefined;
  let rejectedGeneration: string | undefined;
  let sequence = BigInt(0);
  /** The view waits for the first event of a delivery it has not told: a new generation, from the sequence 1. */
  let awaiting = true;
  let closed = false;
  let failed = false;
  let denied = false;
  let attempts: number[] = [];
  let unsubscribe: (() => void) | undefined;
  let recovery: Promise<void> | undefined;
  /** What a recovery that asks with another binding goes back to when that is refused: the request of before, and then what refused it. */
  let standing:
    | { readonly before: typeof asked; refused?: { readonly error: unknown } }
    | undefined;
  let closing: Promise<void> | undefined;
  const listeners = new Set<() => void>();

  /** The state of the binding now: what the host said, unless the view knows better (it was closed, its events could not be kept in order, or it waits for a delivery it has not told). */
  function stateNow(): DataState {
    const held = hostState ?? loadingState;
    const state = closed
      ? ownState('idle', held)
      : failed
        ? failedState(sourceSyncFailure, held)
        : awaiting
          ? ownState('loading', held)
          : held;
    return Object.freeze(replaceEqualDeep(snapshot.state, state));
  }

  /** `answered`: the event carries the answer, and the host does not withhold it. */
  function update(patch: Partial<SourceViewSnapshot>, answered = false) {
    const state = stateNow();
    const next = { ...snapshot, ...patch };
    const answers = fresh.applied({
      accepted: answered,
      changed: next.answer !== snapshot.answer,
      phase: state.phase,
    });
    if (
      next.answer === snapshot.answer &&
      next.complete === snapshot.complete &&
      answers === snapshot.answers &&
      state === snapshot.state
    )
      return;
    snapshot = { ...next, answers, state };
    for (const listener of listeners) listener();
  }

  function fail() {
    if (closed || failed || denied) return;
    failed = true;
    update({});
  }

  function stop(): Promise<void> {
    if (!unsubscribe) return Promise.resolve();
    visibility.detach();
    unsubscribe();
    unsubscribe = undefined;
    return closeHostView(opened);
  }

  function resync() {
    if (closed || failed || !unsubscribe) return;
    awaiting = true;
    const now = Date.now();
    attempts = attempts.filter((time) => now - time < RESYNC_WINDOW_MS);
    if (attempts.length >= MAX_RESYNCS) {
      fail();
      return;
    }
    attempts.push(now);
    update({});
    const asked = opened;
    void ViewData.Sync(asked.viewId).catch((error: unknown) => {
      if (asked !== opened || denied) return;
      if (parseAppError(error).code === 'NOT_FOUND') void reopen();
      else fail();
    });
  }

  function deny(state: DataState) {
    denied = true;
    awaiting = failed = false;
    hostState = state;
    void stop();
    update({ answer: undefined, complete: true });
  }

  function accept(event: ViewDataEvent) {
    if (closed || denied || event.viewId !== opened.viewId) return;
    // A refusal retires the view, including any events ahead of it. It is not a member of that sequence.
    if (event.kind === source && event.state?.phase === 'denied') {
      deny(event.state);
      return;
    }
    if (failed) return;
    // A reset is a control event: the host builds the view again, and tells it whole as a new delivery.
    if (event.kind === 'reset') {
      awaiting = true;
      update({});
      return;
    }
    if (event.kind !== source) {
      resync();
      return;
    }
    if (awaiting) {
      if (
        event.sequence !== '1' ||
        !event.viewGeneration ||
        event.viewGeneration === generation ||
        event.viewGeneration === rejectedGeneration
      )
        return;
      generation = event.viewGeneration;
      rejectedGeneration = undefined;
      sequence = BigInt(0);
      awaiting = false;
    }
    if (!/^[1-9][0-9]*$/.test(event.sequence)) {
      rejectedGeneration = event.viewGeneration;
      resync();
      return;
    }
    const next = BigInt(event.sequence);
    if (event.viewGeneration !== generation || next !== sequence + BigInt(1)) {
      rejectedGeneration = event.viewGeneration;
      resync();
      return;
    }
    sequence = next;
    if (event.state) hostState = replaceEqualDeep(hostState, event.state);
    // Only an as-of date confirms that a previous answer still belongs to this authority.
    const cleared =
      event.state &&
      !event.state.asOf &&
      (event.state.phase === 'unavailable' || event.state.phase === 'failed');
    const told =
      event[source] &&
      (source === 'schema' ? rootedAnswer(event[source] as SchemaAnswer) : event[source]);
    const answer = told
      ? replaceEqualDeep(snapshot.answer, told as NonNullable<SourceViewSnapshot['answer']>)
      : cleared
        ? undefined
        : snapshot.answer;
    update({ answer, complete: true }, told !== undefined && !withdraws(event.state));
  }

  function listen(view: ViewDataOpened) {
    opened = view;
    unsubscribe = listenToView(view.viewId, view.pullCursor, accept, fail, visibility.expired);
  }

  const visibility = viewVisibility(() => reopen());

  /** The host retired the view (it lost the window's socket) or does not know it: ask for another, and tell the page its answer is on the way. */
  async function recover(explicit: boolean): Promise<void> {
    void stop();
    generation = rejectedGeneration = undefined;
    awaiting = true;
    failed = false;
    attempts = [];
    lostOpens.delete(client);
    update({});
    for (let attempt = 0; !closed; attempt++) {
      if (visibility.deferWhileHidden(explicit)) return;
      let replacement: ViewDataOpened | undefined;
      try {
        // The replacement must admit the original read, not adopt an old handle.
        replacement = await ViewData.Open(request, signal);
        if (closed) {
          void closeHostView(replacement);
          return;
        }
        listen(replacement);
        await ViewData.Sync(replacement.viewId);
        if (!closed && !denied) visibility.attach(replacement.viewId);
        return;
      } catch (error) {
        if (closed || denied) return;
        const delay = retryWait(
          error,
          attempt,
          !!replacement && parseAppError(error).code === 'NOT_FOUND',
        );
        const refusal = openSourceDenial(error);
        if (standing && !standing.refused && (refusal || delay === undefined)) {
          standing.refused = { error };
          request = standing.before;
          void stop();
          attempt = -1;
          continue;
        }
        if (refusal) {
          deny(
            refusal.notLent
              ? refusedState(parseAppError(error), refusal)
              : failedState(refusal.cause.code, hostState),
          );
          return;
        }
        void stop();
        if (delay === undefined) {
          lostOpens.set(client, error);
          fail();
          return;
        }
        // The runtime targets ES2020, which does not have Promise.withResolvers.
        await new Promise<void>((resolve) => {
          setTimeout(resolve, delay);
        });
      }
    }
  }

  function reopen(explicit = false): Promise<void> {
    if (
      closed ||
      denied ||
      (!explicit &&
        (failed || snapshot.state.phase === 'failed' || snapshot.state.phase === 'denied'))
    )
      return Promise.resolve();
    recovery ??= recover(explicit).finally(() => {
      recovery = undefined;
    });
    return recovery;
  }

  /** Opens the view again with another binding. When that is refused the change is not done, and a view that stood is opened as it was, without a word of a failure between the two. */
  async function replace(binding: string) {
    const before = request;
    const turn: typeof standing = failed || denied ? undefined : { before };
    standing = turn;
    request = { ...request, binding };
    denied = false;
    await reopen(true);
    standing = undefined;
    if (closed) return;
    if (turn?.refused) throw turn.refused.error;
    if (!failed && !denied) return;
    request = before;
    throw lostOpens.get(client) ?? new Error('The view could not be opened again.');
  }

  listen(opened);
  visibility.attach(opened.viewId);
  const stopReconnect = onEventsReconnect(() => {
    void reopen().catch(() => {});
  });
  const client: AnswerViewClient = {
    get mode() {
      return opened.mode;
    },
    subscribe(listener) {
      return addListener(listeners, listener);
    },
    getSnapshot() {
      return snapshot;
    },
    recordCount() {
      return 0;
    },
    async refresh() {
      denied = false;
      if (failed || recovery || !unsubscribe) return reopen(true);
      const view = opened;
      try {
        await ViewData.Refresh(view.viewId);
      } catch (error) {
        if (closed || view !== opened || recovery) return recovery;
        if (parseAppError(error).code === 'NOT_FOUND') return reopen(true);
        throw error;
      }
    },
    async change(binding) {
      // The binding is taken once the host has: until then a recovery opens the view with the one before. Where one replaced the view meanwhile, the new view is asked, and where it failed, the view is opened with this binding.
      for (;;) {
        while (recovery) await recovery;
        if (closed) return;
        if (failed || denied || !unsubscribe) return replace(binding);
        const view = opened;
        try {
          await ViewData.Change(view.viewId, binding);
          if (closed) return;
          if (view === opened && !recovery && !failed && !denied) {
            request = { ...request, binding };
            return;
          }
        } catch (error) {
          if (closed) return;
          if (view === opened && !recovery) {
            if (parseAppError(error).code === 'NOT_FOUND') return replace(binding);
            throw error;
          }
        }
      }
    },
    visible: visibility.visible,
    close() {
      if (closing) return closing;
      closed = true;
      stopReconnect();
      listeners.clear();
      closing = stop();
      return closing;
    },
  };
  try {
    await ViewData.Sync(opened.viewId);
  } catch (error) {
    try {
      if (parseAppError(error).code === 'NOT_FOUND') await reopen();
      else throw error;
    } catch (cause) {
      void client.close();
      throw cause;
    }
  }
  return client;
}
