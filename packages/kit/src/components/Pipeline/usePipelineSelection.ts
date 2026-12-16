import { useReducer } from 'react';

/** Controlled selection for the views of one run. Follow is independent of playback or data freshness. */
export type PipelineSelection = {
  /** The pinned step, or the current step supplied by the owner. */
  readonly selectedId: string;
  readonly following: boolean;
  /** Pin a step (including the current one). Clear with undefined to resume following. */
  readonly onSelect: (id: string | undefined) => void;
  /** Resume following or hold the current selection. Connect this directly to FollowLive. */
  readonly onFollowingChange: (following: boolean) => void;
};

/**
 * Share one selection across views of a run. The caller supplies `currentId` from its own data or playback cursor
 * and owns the rows, clock and `live` state. Stopping follow holds the selection, not the data or playback.
 *
 * Pass `selectedId` and `onSelect` to `Pipeline`, `PipelineTree`, `Timeline` or a node-only `GraphCanvas`, and
 * `following` and `onFollowingChange` to `FollowLive`. Both callbacks are stable. Selecting any ID (even the
 * current ID or an empty string) pins it. Turning follow off keeps the selected ID. Turning it on or calling
 * `onSelect(undefined)` resumes at the latest cursor; clearing a graph selection therefore resumes too.
 *
 * A pin survives cursor changes, even if its row disappears. Clear it explicitly or key the component that calls
 * this hook by run ID to start a different run following its own cursor.
 */
export function usePipelineSelection(currentId: string): PipelineSelection {
  // IDs and follow requests have distinct types, so both controls can use the same stable dispatch.
  const [pinnedId, dispatch] = useReducer((pin: string | undefined, request: string | undefined | boolean) => {
    if (typeof request !== 'boolean') {
      return request;
    }

    return request ? undefined : pin ?? currentId;
  }, undefined);

  return { selectedId: pinnedId ?? currentId, following: pinnedId === undefined, onSelect: dispatch, onFollowingChange: dispatch };
}
