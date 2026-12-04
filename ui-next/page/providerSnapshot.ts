import { useCallback, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from 'react';

export type SnapshotRow = { readonly key: string; readonly name: string; readonly qualifier: string; readonly value: string };

type SnapshotResult = {
  readonly kind: 'ready';
  readonly rows: readonly SnapshotRow[];
  readonly count: string;
  readonly buckets: ReadonlyMap<string, string>;
  readonly missingCount: string;
  readonly nullCount: string;
  readonly otherCount: string;
  readonly truncated: boolean;
  readonly observedAt: string;
};

export type SnapshotFailure = { readonly kind: 'failed'; readonly message: string; readonly retryable: boolean };
type SnapshotAnswer = SnapshotResult | SnapshotFailure;

export type SnapshotReader = {
  readonly read: (selected: readonly string[], signal: AbortSignal, refresh: boolean) => Promise<SnapshotAnswer>;
  readonly close: () => void;
};

type AvailableSnapshot = {
  readonly contextKey: string;
  readonly scopeLabel: string;
  readonly qualifierLabel: string;
  readonly reader: () => SnapshotReader;
};

/** The host supplies this adapter. The contribution may only describe a scoped target, not make the read. */
export type ListProviderAccess = { readonly field: string } & (AvailableSnapshot | { readonly unavailable: string });

export type SnapshotRead = SnapshotAnswer | { readonly kind: 'loading' };
const LOADING: SnapshotRead = { kind: 'loading' };
const READ_FAILED: SnapshotFailure = { kind: 'failed', message: 'The scoped snapshot could not be read.', retryable: true };

const clock = new Intl.DateTimeFormat(undefined, { dateStyle: 'medium', timeStyle: 'long' });
export const snapshotTime = (observedAt: string) => clock.format(new Date(observedAt));

const noVisibilitySubscription = () => () => undefined;
const documentVisible = () => !document.hidden;

function subscribeVisibility(change: () => void) {
  document.addEventListener('visibilitychange', change);
  return () => {
    document.removeEventListener('visibilitychange', change);
  };
}

type Request = { readonly reader: SnapshotReader; readonly selected: readonly string[] };
type Active = { readonly request: Request; controller?: AbortController };
type Publication = { readonly request: Request; readonly result: SnapshotAnswer };

async function read(active: Active, replace: boolean, publish: (value: Publication | undefined) => void) {
  active.controller?.abort();
  const controller = new AbortController();
  active.controller = controller;
  const { request } = active;
  const { signal } = controller;
  publish(undefined);
  let result: SnapshotAnswer;
  try {
    result = await request.reader.read(request.selected, signal, replace);
  } catch {
    result = READ_FAILED;
  }

  if (!signal.aborted) {
    publish({ request, result });
  }
}

/** A picker and its active lens share one source. Values change only the finite window, not its acquisition. */
export function useListProviderSnapshot(access: ListProviderAccess | undefined, selected: readonly string[], wanted: boolean) {
  const visible = useSyncExternalStore(wanted ? subscribeVisibility : noVisibilitySubscription, documentVisible);
  const available = wanted && visible && access !== undefined && 'reader' in access ? access : undefined;
  const reader = useMemo(() => available?.reader(), [available]);
  const request = useMemo(() => reader === undefined ? undefined : { reader, selected }, [reader, selected]);
  const [reply, setReply] = useState<Publication>();
  const current = useRef<Active | undefined>(undefined);

  useLayoutEffect(() => () => reader?.close(), [reader]);
  useLayoutEffect(() => {
    if (request === undefined) {
      return;
    }

    const job: Active = { request };
    current.current = job;
    void read(job, false, setReply);
    // Activity also disconnects these effects when the tab is hidden.
    return () => {
      job.controller?.abort();
      current.current = undefined;
      setReply(undefined);
    };
  }, [request]);

  const ask = useCallback(async (replace: boolean) => {
    const active = current.current;
    return active === undefined ? Promise.resolve() : read(active, replace, setReply);
  }, []);
  return {
    view: request === undefined ? undefined : reply?.request === request ? reply.result : LOADING,
    ask,
  };
}
