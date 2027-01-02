// What names the Relationships section, and nothing else: the window's entry reads this file for the card that stands in for the section while its code is on its way and when it fails, and the words of the section itself (`words.ts`) are read with it, behind the
// page's first paint.

/** The section's identity: the name a host section is told apart by, as a plugin's section is by its `id`. */
export const SECTION_ID = 'host/relationships';

export const TITLE = 'Relationships';

/** What the graph of a page's object is while its code is on its way and it is read, and what is said when it cannot be drawn. */
export const graphOf = (name: string): string => `the graph of ${name}`;
export const GRAPH_BROKEN = 'The graph failed to display.';
