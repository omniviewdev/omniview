import type { SubjectV1 } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';
import type { TabsStore } from '../tabs/store';
import type { TabId } from '../tabs/types';
import type { SelectionV1 } from './types';

/** What a page says it is focused on and what is selected in it. Views V8 adds hover, time and variables here. */
export type TabParts = { readonly focus?: SubjectV1; readonly selection?: SelectionV1 };

export type TabContextStore = {
  readonly get: (tab: TabId) => TabParts | undefined;
  readonly set: (tab: TabId, parts: TabParts) => void;
  readonly subscribe: (listener: () => void) => () => void;
  readonly attach: (tabs: Pick<TabsStore, 'getSnapshot' | 'subscribe'>) => () => void;
};

/** Stub: filled in by the change that follows the tests. */
export function createTabContextStore(): TabContextStore {
  return { get: () => undefined, set: () => undefined, subscribe: () => () => undefined, attach: () => () => undefined };
}
