import {
  AttachStreamAction, CancelStreamAction, ListenStreamAction, StreamAction,
  callHostAction, startResourceAction, valueToJSONText, withHostActionConnectionReady,
  type ActionSnapshot, type HostActionRequest,
} from '@omniviewdev/runtime';
import { parseAppError, type Value } from '@omniviewdev/runtime/ui/v2';
import { emptyParameters, needsParameters } from './parameters';
import type { ActionStore } from './store';
import type { ActionItemV1 } from './types';

type RunOptions = { readonly current?: () => boolean; readonly input?: Value };

type DialogBase = { readonly id: number };
type ActionDialog = DialogBase & (
  | { readonly kind: 'parameters'; readonly item: ActionItemV1; readonly submit: (input: Value) => void; readonly dismiss: () => void }
  | { readonly kind: 'running'; readonly label: string; readonly dismiss: (() => void) | undefined }
  | { readonly kind: 'result'; readonly label: string; readonly message: string; readonly text: string | undefined; readonly dismiss: () => void }
  | { readonly kind: 'failure'; readonly message: string; readonly dismiss: () => void }
);

export type ActionRunner = {
  readonly runAction: (item: ActionItemV1, options?: RunOptions) => Promise<void>;
  readonly subscribe: (listener: () => void) => () => void;
  readonly getSnapshot: () => ActionDialog | null;
  readonly dispose: () => void;
};

const stale = 'This action is no longer available for the current target.';
const failed = 'The action could not be completed.';
const unknown = 'The action outcome is unknown.';
const cancelled = 'The action was cancelled.';
const resultLimit = 8192;

class RunIssue extends Error {
  constructor(message: string, readonly show: boolean = true) {
    super(message);
  }
}

/** For void event handlers. Direct callers receive the same fixed failure shown in the window. */
export function triggerAction(runner: ActionRunner, item: ActionItemV1, options?: RunOptions): void {
  void runner.runAction(item, options).catch((error: unknown) => {
    if (!(error instanceof RunIssue)) throw error;
  });
}

function publicIssue(error: unknown): RunIssue {
  if (error instanceof RunIssue) return error;
  switch (parseAppError(error).code) {
    case 'CANCELLED': return new RunIssue(cancelled);
    case 'RESET_REQUIRED': return new RunIssue(stale);
    default: return new RunIssue(failed);
  }
}

function requestFor(item: ActionItemV1, input: Value): HostActionRequest {
  const { action, target } = item.ref;
  const base = { route: target.route, action, input, expectedDescriptor: item.descriptor };
  if (target.reference !== undefined) return { ...base, reference: target.reference };
  if (target.typeTarget !== undefined) return { ...base, typeTarget: target.typeTarget };
  return base;
}

type NativeCall = { cancel: () => unknown };

function stopNative(call: NativeCall | undefined): void {
  if (call !== undefined) void Promise.resolve(call.cancel()).catch(() => undefined);
}

/** Stop waiting immediately, but still drain any reply so a late handle can be released. */
function untilAbort<T>(work: Promise<T>, signal: AbortSignal): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const abort = () => reject(signal.reason);
    if (signal.aborted) abort();
    else signal.addEventListener('abort', abort, { once: true });
    void work.then(resolve, reject).finally(() => signal.removeEventListener('abort', abort));
  });
}

async function nativeUntilSettled<T>(call: Promise<T> & NativeCall, signal: AbortSignal): Promise<T> {
  const stop = () => stopNative(call);
  signal.addEventListener('abort', stop, { once: true });
  try {
    return await call;
  } finally {
    signal.removeEventListener('abort', stop);
  }
}

function releaseStream(handle: string): void {
  // A closed window or changed epoch can already have released this owner-bound handle.
  void Promise.resolve(CancelStreamAction(handle)).catch(() => undefined);
}

async function terminalSnapshot(handle: string, signal: AbortSignal): Promise<Value | undefined> {
  let stop: (() => void) | undefined;
  let attaching: NativeCall | undefined;
  try {
    const terminal = new Promise<Value | undefined>((resolve, reject) => {
      const receive = ({ terminal, event }: ActionSnapshot) => {
        if (!terminal) return;
        switch (event.type) {
          case 'complete': resolve(event.data); break;
          case 'cancelled': reject(new RunIssue(cancelled)); break;
          case 'error': reject(new RunIssue(failed)); break;
          default: reject(new RunIssue(unknown)); break;
        }
      };
      // Subscribe before the first attach so the attach/event race cannot miss completion.
      stop = ListenStreamAction(handle, receive);
      const initial = AttachStreamAction(handle);
      attaching = initial;
      void initial.then(
        snapshot => { attaching = undefined; receive(snapshot); },
        () => { attaching = undefined; reject(new RunIssue(unknown)); },
      );
    });
    return await untilAbort(terminal, signal);
  } finally {
    stop?.();
    stopNative(attaching);
  }
}

async function streamRead(
  pluginID: string, request: HostActionRequest, signal: AbortSignal, check: () => void,
): Promise<Value | undefined> {
  let handle: string | undefined;
  try {
    const opened = await untilAbort(withHostActionConnectionReady(pluginID, request.route, async () => {
      check();
      const result = await nativeUntilSettled(StreamAction(pluginID, request), signal);
      if (signal.aborted) releaseStream(result);
      else handle = result;
      return result;
    }), signal);
    check();
    return await terminalSnapshot(opened, signal);
  } finally {
    if (handle !== undefined) releaseStream(handle);
  }
}

function displayResult(item: ActionItemV1, value: Value | undefined): { message: string; text: string | undefined } {
  const { outputSchema, hidden, confirmation } = item.descriptor;
  if (outputSchema === undefined || hidden === true || confirmation !== undefined || value === undefined || value === null) {
    return { message: 'The action finished.', text: undefined };
  }
  const text = valueToJSONText(value);
  return text.length > resultLimit
    ? { message: 'The action finished. Its result is too large to display.', text: undefined }
    : { message: 'The action finished.', text };
}

type Active = {
  readonly abort: AbortController;
  readonly current: () => boolean;
  watch: boolean;
};

/** One runner per window. The store supplies catalog-issued items with body-free targets. */
export function createActionRunner(store: ActionStore): ActionRunner {
  let dialog: ActionDialog | null = null;
  let resultCurrent: (() => boolean) | undefined;
  let active: Active | undefined;
  let disposed = false;
  let nextID = 0;
  const listeners = new Set<() => void>();

  const show = (next: ActionDialog | null) => {
    if (next === dialog) return;
    dialog = next;
    if (next?.kind !== 'result') resultCurrent = undefined;
    for (const listener of listeners) listener();
  };
  const stopWatchingStore = store.subscribe(() => {
    if (active?.watch && !active.current()) active.abort.abort(new RunIssue(stale));
    if (resultCurrent !== undefined && !resultCurrent()) show(null);
  });

  const dismiss = (id: number) => {
    if (dialog?.id === id && (dialog.kind === 'result' || dialog.kind === 'failure')) show(null);
  };
  const ask = (id: number, item: ActionItemV1, signal: AbortSignal, cancel: () => void): Promise<Value> => {
    const response = new Promise<Value>(resolve => {
      show({
        id, kind: 'parameters', item, dismiss: cancel,
        submit: value => { if (dialog?.id === id && dialog.kind === 'parameters') resolve(value); },
      });
    });
    return untilAbort(response, signal);
  };

  async function runAction(item: ActionItemV1, options?: RunOptions): Promise<void> {
    if (disposed) throw new RunIssue(cancelled, false);
    // A second press cannot replace a draft or an in-flight invocation. The active dialog remains visible.
    if (active !== undefined) throw new RunIssue('Another action is already running in this window.', false);
    const id = ++nextID;
    const abort = new AbortController();
    const { signal } = abort;
    const current = () => store.current(item) && (options?.current?.() ?? true);
    const check = () => {
      signal.throwIfAborted();
      if (!current() || item.disabledReason !== undefined) throw new RunIssue(stale);
    };
    const cancel = () => {
      if (dialog?.id === id && (dialog.kind === 'parameters' || dialog.kind === 'running')) {
        abort.abort(new RunIssue(cancelled, false));
      }
    };
    const flight: Active = { abort, current, watch: true };
    active = flight;
    try {
      check();
      const { descriptor, ref: { target: { pluginID } } } = item;
      const input = options?.input ?? (needsParameters(descriptor) ? await ask(id, item, signal, cancel) : emptyParameters(descriptor));
      check();
      const request = requestFor(item, input);
      const tracked = descriptor.effect === 'write' || descriptor.effect === 'destructive';
      flight.watch = !tracked;
      show({ id, kind: 'running', label: descriptor.label, dismiss: tracked ? undefined : cancel });
      if (tracked) {
        await untilAbort(withHostActionConnectionReady(pluginID, request.route, async () => {
          check();
          await nativeUntilSettled(startResourceAction({ pluginID, request, presentation: { title: descriptor.label } }), signal);
        }), signal);
        // Admission is not completion. The operation's host-owned activity reports its outcome.
        signal.throwIfAborted();
        show(null);
        return;
      }
      check();
      const value = descriptor.streaming
        ? await streamRead(pluginID, request, signal, check)
        : await callHostAction({ pluginID, request, signal, current });
      check();
      resultCurrent = current;
      show({ id, kind: 'result', label: descriptor.label, ...displayResult(item, value), dismiss: () => dismiss(id) });
    } catch (error) {
      const issue = publicIssue(signal.aborted ? signal.reason : error);
      if (!disposed) show(issue.show ? { id, kind: 'failure', message: issue.message, dismiss: () => dismiss(id) } : null);
      throw issue;
    } finally {
      active = undefined;
    }
  }

  return {
    runAction,
    subscribe: listener => {
      if (!disposed) listeners.add(listener);
      return () => { listeners.delete(listener); };
    },
    getSnapshot: () => dialog,
    dispose: () => {
      if (disposed) return;
      disposed = true;
      stopWatchingStore();
      active?.abort.abort(new RunIssue(cancelled, false));
      show(null);
      listeners.clear();
    },
  };
}
