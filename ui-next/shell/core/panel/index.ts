// The bottom panel's model: framework-free, plugin-agnostic, no UI. README.md in this directory is the guide; types.ts is the contract.
export { createPanelStore, UNLOADED_CAUSE } from './store';
export type { PanelStore, PanelStoreOptions } from './store';
export { createSelectors, TITLE_MAX } from './selectors';
export { heardAs, stateWord } from './names';
export { toolIdOf } from './tools';
export type { PluginTools } from './tools';
export type { OpenOptions, StateChange } from './sessions';
export type { ShowOptions } from './arrange';
export { leavePane, paneToward, roomForPane } from './panes';
export type { PaneStep, SplitOptions } from './panes';
export {
  PANE_MIN_PX,
  RATIO_EPSILON,
  equalRatios,
  fitRatios,
  minRatio,
  moveBoundary,
} from './ratios';
export {
  COLLAPSE_BELOW,
  MIN_HEIGHT,
  ROOM_ABOVE,
  collapses,
  defaultHeight,
  heightKey,
  limitsOf,
  resolveHeight,
} from './height';
export {
  SIDEBAR_COLLAPSED,
  resolveWidth,
  sidebarCollapses,
  sidebarLimits,
  widthKey,
} from './sidebar';
export {
  MAIN_PANE,
  MAIN_WEIGHT,
  PANE_WEIGHT,
  paneKey,
  resetPanes,
  sidebarPanes,
} from './sidebarPanes';
export { restorePanel, serialise, LAYOUT_MIGRATIONS, MIGRATIONS, RESTORED_CAUSE } from './persist';
export type { MigrateResult, Migration, RestoreOptions, RestoreResult } from './persist';
export { createPanelSaver } from './saver';
export type { PanelSaverOptions } from './saver';
export { checkInvariants, emptyPanel, paneGroupOf } from './state';
export { HOST, LAYOUT_VERSION, LIMITS, PANEL_VERSION } from './types';
export type * from './types';
