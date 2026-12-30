// The page context of a window: framework-free, plugin-agnostic. README.md in this directory is the guide.
export { activePageOf } from './active';
export type { ActivePage } from './active';
export { activePageIn, activePlaceIn } from './activeIn';
export type { ActivePlace } from './activeIn';
export { derivePageContext } from './derive';
export { PAGE_CONTEXT_LIMITS } from './limits';
export { railTarget, recentTabOf } from './railTarget';
export type { RailTarget } from './railTarget';
export { createTabContextStore } from './store';
export type { PageInstance, TabContextStore, TabParts } from './store';
export type * from './types';
