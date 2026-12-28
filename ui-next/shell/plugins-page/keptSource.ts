import { skipToken, useQuery } from '@tanstack/react-query';
import type { KeptFiles } from './core/types';

// What recoveries of interrupted installations kept, as the host lists it now. Read by the parts of the page that are chunks of their own.

export type KeptSource = {
  readonly read: () => Promise<readonly KeptFiles[]>;
  readonly remove: (id: string) => Promise<unknown>;
};

export const KEPT_FILES = ['plugins', 'kept-files'] as const;

const NONE: readonly KeptFiles[] = [];

/** `undefined` while the host has not said: nothing read yet, or the latest read failed (also while it is tried again), whatever an earlier one said. That is not the answer that nothing was kept. */
export function useKeptFiles(source: KeptSource | undefined): readonly KeptFiles[] | undefined {
  const { data, isError, failureCount } = useQuery({
    queryKey: KEPT_FILES,
    queryFn: source === undefined ? skipToken : async () => source.read(),
  });
  if (source === undefined) {
    return NONE;
  }

  return isError || failureCount > 0 ? undefined : data;
}
