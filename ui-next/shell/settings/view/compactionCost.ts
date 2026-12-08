import { GraphHistoryClient } from '@omniviewdev/runtime/api';
import type { GraphHistoryCompactionCost } from '@omniviewdev/runtime/models';
import { useEffect, useState } from 'react';

// What compacting the history asks of the disk, as the host reads it, and the words that say so before a person starts one: the size of the history's file, the free
// disk space compacting may need (up to twice that, as the host says) and the free space of the disk that holds the history. A figure the host could not read is
// said not to be known, and never guessed. Compacting is never refused for it: it stops and leaves the history as it was when the disk has no room, so the words
// warn and the person decides.

export type CompactionCostSource = () => Promise<GraphHistoryCompactionCost>;

export type CompactionCostState = { readonly phase: 'loading' } | { readonly phase: 'failed' } | { readonly phase: 'ready'; readonly cost: GraphHistoryCompactionCost };

/** The host's own reading. */
export const hostCompactionCost: CompactionCostSource = async () => GraphHistoryClient.CompactionCost();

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

export type CompactionWords = {
  /** What compacting asks of the disk, for the section about it. */
  readonly needs: string;
  /** The same in one sentence for a notice that offers to compact, with the free space in a clause. */
  readonly brief: string;
  /** Said by the section when the disk has less free than compacting may need; absent when it has enough, and when the host could not read it. */
  readonly warning: string | undefined;
};

const UNREAD = {
  needs: 'Compacting needs free disk space of up to twice the size of the history’s file; the size could not be read.',
  brief: 'Compacting needs free disk space of up to twice the size of the history’s file and can take minutes; recording pauses while it runs.',
} as const;

/** The words for the cost the host read, or for the cost it could not: nothing is made up while it is loading or when it failed. */
export function compactionWords(state: CompactionCostState): CompactionWords {
  if (state.phase !== 'ready') {
    return { needs: UNREAD.needs, brief: UNREAD.brief, warning: undefined };
  }

  const { fileBytes, neededBytes, freeBytes, freeKnown } = state.cost;
  if (fileBytes === 0) {
    return { needs: 'The history has no file yet, so there is nothing to compact.', brief: UNREAD.brief, warning: undefined };
  }

  const needed = bytesText(neededBytes);
  const free = bytesText(freeBytes);
  const short = freeKnown && freeBytes < neededBytes;
  const room = !freeKnown ? 'how much is free is not known' : short ? `only ${free} is free, which may not be enough` : `${free} is free`;
  return {
    needs: `The history’s file is ${bytesText(fileBytes)}. Compacting needs free disk space of up to twice that, ${needed}, and can take minutes on a history that large. ${
      freeKnown ? `${free} is free on the disk that holds the history` : 'How much is free on the disk that holds the history is not known'
    }.`,
    brief: `Compacting needs up to ${needed} of free disk space (${room}) and can take minutes; recording pauses while it runs.`,
    warning: short ? `Only ${free} is free on the disk that holds the history, and compacting may need up to ${needed}. If it runs out of room it stops, and the history is as it was.` : undefined,
  };
}
