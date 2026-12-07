// The public surface of the page package: the list page and the detail page, and the types a screen states them with. Everything else here is internal to them.
export { ListPage } from './ListPage';
export type { ListPageProps } from './ListPage';
export type { PageMemory } from './memory';
export { forgetOtherGenerations, forgetRetained, MAX_RETAINED_LISTS, MAX_RETAINED_ROWS, recallOffered, rememberOffered, retainedStats, useRetainedSource } from './retained';
export type { OfferedAction } from './retained';
export type { ListFilterCatalog, ListFilterDefinition, ListFilterField, ListFilterSource, ListPageDefinition, ListQuickFilter, ListQuickFilters, ListSource, ListSourceState, MenuOutlet, RowDetail } from './definition';
export {
  EMPTY_LIST_FILTER,
  checkListFilterMemory,
  clearListFilterMemory,
  compileListFilter,
  isListFilterCatalog,
  listFilterValueLabel,
  matchListFilter,
  prepareListFilterMemory,
  restoreListFilterMemory,
  startListFilterOptions,
} from './listFilters';
export type { AppliedListFilter, CompiledListFilter, ListFilterMatch, ListFilterMemoryChange, ListFilterOptions } from './listFilters';
export { DetailPage } from './DetailPage';
export type { DetailPageProps } from './DetailPage';
export type {
  DetailIdentity,
  DetailKvSection,
  DetailListSection,
  DetailPageDefinition,
  DetailPlacement,
  DetailSection,
  DetailSource,
  DetailState,
  DetailTab,
  DetailTableSection,
  DetailTabContent,
  DetailTagsSection,
  DetailView,
} from './detailDefinition';
export { facetsOf, headingOf, nameOf, titleOf } from './detailIdentity';
export type { RouteParams } from './detailIdentity';
