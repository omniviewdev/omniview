import type { IconName } from '@omniviewdev/kit';

// The pages that offer more than one layout, and the layout each is drawn in. A page is listed here to get its switch's memory: the window's one layout document keeps the choice (`page/columnLayout`), and the list is what Settings and the
// palette offer, so they know a page without having drawn it. A layout only arranges: what is open, typed or selected is the page's, above its layouts. A page draws by `usePageLayout.ts`.

/** One layout of a page: the id that is stored, and one noun that says what it shows. */
export type PageLayout = {
  readonly id: string;
  readonly label: string;
  readonly icon: IconName;
  readonly hint?: string | undefined;
};

/** A page with layouts: its name in the document (`<owner>/<page>`), its title and its layouts, two or three, of which the first is the default. */
export type PageWithLayouts = {
  readonly page: string;
  readonly title: string;
  readonly layouts: readonly [PageLayout, PageLayout, ...PageLayout[]];
};

export const RELATIONSHIPS_LAYOUTS: PageWithLayouts = {
  page: 'host/relationships',
  title: 'Relationships',
  layouts: [
    { id: 'list', label: 'List', icon: 'list-ordered' },
    { id: 'graph', label: 'Graph', icon: 'network' },
  ],
};

export const DATA_SOURCES_LAYOUTS: PageWithLayouts = {
  page: 'host/data-sources',
  title: 'Data sources',
  layouts: [
    { id: 'cards', label: 'Cards', icon: 'layout-grid' },
    { id: 'workbench', label: 'Workbench', icon: 'panel-left' },
  ],
};

export const PAGES_WITH_LAYOUTS: readonly PageWithLayouts[] = [
  RELATIONSHIPS_LAYOUTS,
  DATA_SOURCES_LAYOUTS,
];

/** The layout that is on: the one chosen when this build has it, else the default. What is stored is not touched. */
export const layoutOn = (page: PageWithLayouts, chosen: string | undefined): string =>
  page.layouts.some((layout) => layout.id === chosen) ? chosen! : page.layouts[0].id;
