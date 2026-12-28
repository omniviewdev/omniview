import { GraphHistoryAdminClient } from '@omniviewdev/runtime/api';
import type { GraphHistoryCompactionCost } from '@omniviewdev/runtime/models';
import { useEffect, useState } from 'react';

// What compacting the history asks of the disk, as the host reads it: the size of the history's file, the free disk space compacting may need (up to twice that, as the host says) and the free space of the disk that holds the
// history. The page shows two numbers of it, what compacting needs and what is free, and never guesses a figure the host could not read: it is drawn as not known. Compacting is never refused for it: it stops and leaves the history as it
// was when the disk has no room, so the numbers show and the person decides (a confirm dialog says so when the disk has less than compacting may need).

export type CompactionCostSource = () => Promise<GraphHistoryCompactionCost>;

export type CompactionCostState =
  | { readonly phase: 'loading' }
  | { readonly phase: 'failed' }
  | { readonly phase: 'ready'; readonly cost: GraphHistoryCompactionCost };

/** The host's own reading. */
export const hostCompactionCost: CompactionCostSource = async () =>
  GraphHistoryAdminClient.CompactionCost();

/** The host's own compaction of the history. */
export const hostCompact = async (): Promise<void> => GraphHistoryAdminClient.Compact();

/** Reads the cost on mount and again whenever `serial` changes, which a window bumps when the history was compacted and its file is another size. */
export function useCompactionCost(read: CompactionCostSource, serial: number): CompactionCostState {
  const [state, setState] = useState<CompactionCostState>({ phase: 'loading' });
  useEffect(() => {
    let live = true;
    read().then(
      (cost) => {
        if (live) {
          setState({ phase: 'ready', cost });
        }
      },
      () => {
        if (live) {
          setState({ phase: 'failed' });
        }
      },
    );
    return () => {
      live = false;
    };
  }, [read, serial]);
  return state;
}

const UNITS = ['B', 'kB', 'MB', 'GB', 'TB', 'PB'] as const;

/** A size in decimal units, as an operating system shows the free space of a disk: `0 B`, `850 MB`, `2.0 GB`, `13 GB`. */
export function bytesText(bytes: number): string {
  let value = bytes;
  let unit = 0;
  while (value >= 1000 && unit < UNITS.length - 1) {
    value /= 1000;
    unit += 1;
  }

  return `${unit === 0 || value >= 10 ? Math.round(value) : value.toFixed(1)} ${UNITS[unit]}`;
}

/** The figures of a cost, as text: what is drawn and what the tips of the page say. */
export type CompactionFigures =
  /** The host has not answered yet: nothing is drawn, and nothing is made up. */
  | { readonly kind: 'loading' }
  /** The host could not read the cost: no figure is known. */
  | { readonly kind: 'unread' }
  /** The history has no file yet: there is nothing to compact. */
  | { readonly kind: 'empty' }
  | {
      readonly kind: 'ready';
      readonly file: string;
      /** What compacting may need, up to twice the file. */
      readonly needed: string;
      /** What the disk has free, or `undefined` when the host could not read it: it is then not known and never `0 B`. */
      readonly free: string | undefined;
      /** The disk has less free than compacting may need. Never true while the free space is not known. */
      readonly short: boolean;
    };

/** The figures for the cost the host read, or for the cost it could not: nothing is made up while it is loading or when it failed. */
export function compactionFigures(state: CompactionCostState): CompactionFigures {
  if (state.phase === 'loading') {
    return { kind: 'loading' };
  }

  if (state.phase === 'failed') {
    return { kind: 'unread' };
  }

  const { fileBytes, neededBytes, freeBytes, freeKnown } = state.cost;
  if (fileBytes === 0) {
    return { kind: 'empty' };
  }

  return {
    kind: 'ready',
    file: bytesText(fileBytes),
    needed: bytesText(neededBytes),
    free: freeKnown ? bytesText(freeBytes) : undefined,
    short: freeKnown && freeBytes < neededBytes,
  };
}
