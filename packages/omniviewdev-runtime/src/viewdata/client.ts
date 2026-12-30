import { Call, type CancellablePromise } from '@wailsio/runtime';
import type { ViewDataBatch, ViewDataOpened } from '../resource/v2/host';

/**
 * The calls of the host's one service for the data of a window's panels (`viewdata.Service`). Nothing exports this module: `@omniviewdev/runtime/api` shares `resource/v2/client` with the
 * plugins' UI, and the pull of a page of a browser is the right of the view's opener alone, so the binding store (`store.ts`) is the only caller.
 */
const service = 'github.com/omniviewdev/omniview/backend/pkg/viewdata.Service';

function invoke<T>(method: string, ...args: unknown[]): CancellablePromise<T> {
  return Call.ByName(`${service}.${method}`, ...args);
}

/** Names this document of the window: another after a reload, under the same window. */
export const DOCUMENT = `${Date.now().toString(36)}-${Math.random().toString(36).slice(2)}`;

/** What a window asks to open. */
export interface OpenRequest {
  /** The binding as text: the JSON value `omniview.binding/v1`. */
  binding: string;
  /** The document that asks ({@link DOCUMENT}): the host retires the views that a window opened from the document before. */
  document?: string;
  /** What the reader takes of each record, as the text of a JSON value. Absent names nothing: the reader takes whole records. */
  projection?: string;
  /**
   * The label that the records of the view carry, for a reader that already holds a resolved target and compares the label of a record with its target's. Absent lets the
   * host make one. The label moves from each record to the view with the record's envelope, and this member goes with it.
   */
  targetId?: string;
  /**
   * The provider and authority of the target that the reader resolved, for a reader that holds one. The binding names neither, and the host resolves it again when it opens the view: a view that
   * the host would open for another provider or authority is refused as `RESET_REQUIRED`, so that the reader resolves its target again and never reads one authority's rows under the label of a
   * target of another.
   */
  expectedProvider?: string;
  expectedAuthority?: string;
  /** The plugin that the view is lent to, where a contributed view reads the plugin whose page it is on (`lent.ts`). */
  contributor?: string;
}

/**
 * Opens a view of a binding. The events of the view come on the window's topic, once it is asked to sync. `signal` ends the call at the host too: the host stops what it does for it, and an answer that was already on its way
 * is lost with it, so the host closes a view that nobody asks to sync.
 */
export function Open(request: OpenRequest, signal?: AbortSignal): Promise<ViewDataOpened> {
  const call = invoke<ViewDataOpened>('Open', request);
  signal?.addEventListener(
    'abort',
    () => {
      void call.cancel();
    },
    { once: true },
  );
  return call;
}
/** Asks the host to tell the window the snapshot of one of its views again. */
export const Sync = (viewId: string) => invoke<void>('Sync', viewId);
/** Reads the upstream of one of the window's views again, once for every reader of it. */
/** Answers the mark of the request (HostSourceStatus.answers), zero for a view whose verdicts carry none. */
export const Refresh = (viewId: string) => invoke<number>('Refresh', viewId);
/** Gives an open list of several connections other ones: `binding` is its binding as text, of the same type, scope and representation. Those that stay are not read again; those that gave no rows are tried again. */
export const Change = (viewId: string, binding: string) => invoke<void>('Change', viewId, binding);
/** Closes one of the window's views. */
export const Close = (viewId: string) => invoke<void>('Close', viewId);
/** Tells the host that the panel of one of the window's views is shown or hidden. */
export const Visible = (viewId: string, visible: boolean) =>
  invoke<void>('Visible', viewId, visible);
/**
 * What the host holds for this page of the events of the views it names, answered once. A page of a browser pulls because the host cannot address it, and a pull acknowledges what it reads: the host holds
 * a batch until the next pull presents the cursor that came with it, and answers a pull that repeats the earlier cursor with the same events again (at least once).
 */
export const Pull = (viewIds: readonly string[], since: Readonly<Record<string, string>>) =>
  invoke<ViewDataBatch>('Pull', viewIds, since);
