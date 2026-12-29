import { useEffect, useState } from 'react';
import type { Release } from '../whats-new/core/types';
import type { Updates } from './store';
import { toldByNotes, type UpdateStatus } from './types';

/** The releases up to the one that is offered. `reading` while they are on their way, and `undefined` where nobody wrote any or they cannot be had: the update is offered all the same. */
export type Notes = readonly Release[] | 'reading' | undefined;

export function useNotes(updates: Updates, status: UpdateStatus): Notes {
  const version = toldByNotes(status) ? status.availableVersion : '';
  const [read, setRead] = useState<{ readonly version: string; readonly notes: Notes } | undefined>(
    () => {
      const here = updates.notesHere(version);
      return here && { version, notes: here };
    },
  );
  const { lastCheckedAt } = status;
  // Each check asks for them again. One dialog asks for one version, so whichever answer has them first is right.
  useEffect(() => {
    if (version !== '') {
      void updates.notesOf(version).then((notes) => {
        // What a person reads stays, also where the notes were corrected or cannot be read again: the next opening has the new ones.
        setRead((old) =>
          old?.version === version && old.notes !== undefined ? old : { version, notes },
        );
      });
    }
  }, [updates, version, lastCheckedAt]);
  return version === '' ? undefined : read?.version === version ? read.notes : 'reading';
}
