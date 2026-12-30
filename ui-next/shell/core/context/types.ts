import type { SubjectV1 } from '../../../../packages/omniviewdev-runtime/src/resource/v2/subject';

/** What the page on screen is: the host's fact, not a plugin's word. The deriver chooses what a record may hold by it. */
export type PageKindV1 =
  | 'list'
  | 'filter-list'
  | 'detail'
  | 'overview'
  | 'custom'
  | 'graph'
  | 'extension-view'
  | 'host';
export type PanelToolV1 = 'logs' | 'terminal' | 'problems' | 'operations' | 'activity' | 'ports';

/** What is selected in the page: how many, and the first of them that can be named. `count` is the whole count; `subjects` holds at most `PAGE_CONTEXT_LIMITS.subjects`. */
export type SelectionV1 = { readonly count: number; readonly subjects: readonly SubjectV1[] };

/** One dimension of the scope the page is read in, and the values chosen in it. */
export type ScopeDimensionV1 = {
  readonly dimension: string;
  readonly values: readonly string[];
  /** How many chosen values are not in `values` (past the first 16, or longer than the host allows). Absent when none. A dimension with no `values` and an `omitted` chose something; one with neither chose nothing. */
  readonly omitted?: number;
};

/**
 * One bounded, serialisable record of the page on screen. A hint, never authority: a page writes part of it and plugin code shares the window's JavaScript realm, so nothing may treat it as proof of what the person is looking at.
 * It holds no row, log or terminal text: only labels (a record's display name, a resource's name, the tab's title and crumbs).
 */
export type PageContextV1 = {
  readonly v: 1;
  /** Changes when another tab is shown, even if the person returns to the same one. */
  readonly visit: number;
  readonly page: {
    readonly plugin: string;
    readonly contribution: string;
    readonly kind: PageKindV1;
    readonly title: string;
    readonly crumbs: readonly string[];
  };
  readonly connection?: string;
  readonly subject?: SubjectV1;
  readonly focus?: SubjectV1;
  readonly selection?: SelectionV1;
  readonly scope?: readonly ScopeDimensionV1[];
  readonly panel?: { readonly tool: PanelToolV1; readonly subject?: SubjectV1 };
  readonly unsaved: boolean;
};

/** What the host gathers, unbounded. The deriver bounds it. */
export type PageInput = Omit<PageContextV1, 'v'>;
