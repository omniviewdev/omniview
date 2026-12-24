import { skipToken, useQuery } from '@tanstack/react-query';
import type { KeptFiles } from './core/types';

// What recoveries of interrupted installations kept, as the host lists it now. Read by the parts of the page that are chunks of their own.

export type KeptSource = {
  readonly read: () => Promise<readonly KeptFiles[]>;
  readonly remove: (id: string) => Promise<unknown>;
};

export const KEPT_FILES = ['plugins', 'kept-files'] as const;

const NONE: readonly KeptFiles[] = [];

export function useKeptFiles(source: KeptSource | undefined): readonly KeptFiles[] {
  return useQuery({ queryKey: KEPT_FILES, queryFn: source === undefined ? skipToken : async () => source.read() }).data ?? NONE;
}
