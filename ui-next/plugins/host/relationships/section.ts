// What names the Relationships section, and nothing else: the window's entry reads this file for the card that stands in for the section while its code is on its way and when it fails, and the words of the section itself (`words.ts`) are read with it, behind the
// page's first paint.

/** The section's identity: the name a host section is told apart by, as a plugin's section is by its `id`. */
export const SECTION_ID = 'host/relationships';

export const TITLE = 'Relationships';

/** What the section's boundary says when what it draws throws: the page's own sentence for a section that cannot be drawn. */
export const FAILED_TO_DISPLAY = `${TITLE} failed to display.`;
