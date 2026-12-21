// The page context of a window: framework-free, plugin-agnostic. README.md in this directory is the guide.
export { activePageIn, activePageOf, activePlaceIn } from './active';
export type { ActivePage, ActivePlace } from './active';
export { derivePageContext } from './derive';
export { PAGE_CONTEXT_LIMITS } from './limits';
export { createTabContextStore } from './store';
export type { PageInstance, TabContextStore, TabParts } from './store';
export type * from './types';
