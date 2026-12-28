import { useEffect, useRef, useState } from 'react';

/** How long a preview waits, with nothing moving it, before it is read: a held pointer that has stopped, or a key not pressed again. */
export const IDLE_COMMIT_MS = 300;

/** How a preview was made: by a pointer that is held, or by keys. */
export type ScrubVia = 'pointer' | 'key';

export type Positions<E extends string> = Readonly<Record<E, bigint>>;

export type ScrubOptions<E extends string> = {
  /** Where each end of the thing being scrubbed stands, as the caller has it. */
  readonly committed: Positions<E>;
  /** The previewed positions are to be read: called with every end, and the ends that differ from the caller's. */
  readonly onCommit: (positions: Positions<E>, changed: readonly E[]) => void;
  /** Called with the previewed positions each time a preview moves, and with `undefined` when a preview ends without being read. */
  readonly onPreview: ((positions: Positions<E> | undefined, via: ScrubVia) => void) | undefined;
};

export type Scrub<E extends string> = {
  /** Where each end is drawn: the preview where there is one, else where the caller has it. */
  readonly shown: Positions<E>;
  /** How the preview that is showing was made, `undefined` when nothing is previewed. */
  readonly via: ScrubVia | undefined;
  /** A pointer is held. */
  readonly holding: boolean;
  /** Move one or more ends to new positions, without reading. Restarts the idle clock. */
  readonly preview: (next: Partial<Record<E, bigint>>, via: ScrubVia) => void;
  /** A pointer is down: the preview is kept showing after an idle read, until the pointer is released. */
  readonly hold: () => void;
  /** Read what is previewed now (Enter, or the release of the pointer) and stop previewing. Nothing is read when nothing changed. */
  readonly commit: () => void;
  /** Drop the preview (Escape, or an interruption) and tell the caller. The caller's own positions stay. */
  readonly cancel: () => void;
  /** Where each end is right now, read at the moment of the call: a handler that runs between renders sees the preview it just made. */
  readonly read: () => Positions<E>;
  /** Whether a preview is showing right now. */
  readonly previewing: () => boolean;
};

/** Every end at the preview where there is one, else at the caller's position. */
function overlay<E extends string>(
  committed: Positions<E>,
  previewed: Partial<Record<E, bigint>> | undefined,
): Positions<E> {
  const merged: Record<E, bigint> = { ...committed };
  if (previewed !== undefined) {
    for (const end of Object.keys(previewed) as E[]) {
      const at = previewed[end];
      if (at !== undefined) {
        merged[end] = at;
      }
    }
  }

  return merged;
}

/**
 * The timing rule of a scrub: a preview is shown at once and read only when it settles. It is read when the pointer is released, or when
 * Enter is pressed, or after {@link IDLE_COMMIT_MS} without a move or a key, even if the pointer is still held; it is never read on every
 * movement. Nothing is read when the preview ends where the caller already is, or where it was already read, and an unmounted part reads
 * nothing late. One clock serves every end, so a window's two grips or a comparison's two handles are read together.
 */
export function useScrub<E extends string>(options: ScrubOptions<E>): Scrub<E> {
  const [working, setWorking] = useState<Partial<Record<E, bigint>> | undefined>(undefined);
  const [via, setVia] = useState<ScrubVia | undefined>(undefined);
  const [holding, setHolding] = useState(false);
  const latest = useRef(options);
  const pending = useRef<Partial<Record<E, bigint>> | undefined>(undefined);
  const how = useRef<ScrubVia>('key');
  const held = useRef(false);
  const sent = useRef<string | undefined>(undefined);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);

  // The handlers read the latest props through the ref, so a timer that fires after a render reads the caller's current positions.
  useEffect(() => {
    latest.current = options;
  });
  useEffect(
    () => () => {
      clearTimeout(timer.current);
    },
    [],
  );

  const stop = () => {
    clearTimeout(timer.current);
    timer.current = undefined;
  };

  const finish = () => {
    pending.current = undefined;
    sent.current = undefined;
    held.current = false;
    setWorking(undefined);
    setVia(undefined);
    setHolding(false);
  };

  const send = () => {
    const previewed = pending.current;
    if (previewed === undefined) {
      return;
    }

    const { committed, onCommit } = latest.current;
    const merged = overlay(committed, previewed);
    const changed = (Object.keys(previewed) as E[]).filter(
      (end) => previewed[end] !== undefined && previewed[end] !== committed[end],
    );
    if (changed.length === 0) {
      return;
    }

    // One read for one place: a held pointer that stays still does not read it again.
    const signature = changed.map((end) => `${end}=${merged[end]}`).join(',');
    if (sent.current === signature) {
      return;
    }

    sent.current = signature;
    onCommit(merged, changed);
  };

  const preview = (next: Partial<Record<E, bigint>>, mode: ScrubVia) => {
    const merged = { ...pending.current, ...next };
    pending.current = merged;
    how.current = mode;
    setWorking(merged);
    setVia(mode);
    latest.current.onPreview?.(overlay(latest.current.committed, merged), mode);
    stop();
    timer.current = setTimeout(() => {
      timer.current = undefined;
      send();
      // A held pointer keeps showing where it is; keys that have settled hand the position back to the caller.
      if (!held.current) {
        finish();
      }
    }, IDLE_COMMIT_MS);
  };

  const hold = () => {
    held.current = true;
    setHolding(true);
  };

  const commit = () => {
    stop();
    send();
    finish();
  };

  const cancel = () => {
    stop();
    if (pending.current !== undefined) {
      latest.current.onPreview?.(undefined, how.current);
    }

    finish();
  };

  const read = () => overlay(latest.current.committed, pending.current);
  const previewing = () => pending.current !== undefined;
  return {
    shown: overlay(options.committed, working),
    via,
    holding,
    preview,
    hold,
    commit,
    cancel,
    read,
    previewing,
  };
}
