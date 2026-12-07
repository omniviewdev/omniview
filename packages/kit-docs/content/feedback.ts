import type { Guide } from './catalog.ts';

export const entries = {
  EmptyState: {
    category: 'Layout',
    summary: 'Explains why a surface is empty and what can appear there.',
    guidance: [
      'Name what is missing in the title. Use the hint to explain what appears here and how it gets here.',
      'Offer one action only if it leads out of the empty state.',
      'Use compact in shallow surfaces to replace the icon box with a bare glyph and the caption with body text.',
      'The owning view controls placement, announcements, and focus.',
    ],
  },
  ProgressBar: {
    category: 'Primitives',
    summary: 'A thin track for measured progress or work with an unknown total.',
    guidance: [
      'Name the work with label. It is not visible, so place any visible status beside the bar.',
      'Pass a percentage for measured work or indeterminate when progress cannot be measured. Use valueText for units such as “2 of 5 files”.',
      'Keep the last measured value when paused. The paused prop changes the fill and stops motion; supply the paused status yourself.',
      'Indeterminate progress uses a stripe by default. Set indeterminateMotion to sweep for a moving segment. Both respect reduced motion.',
    ],
  },
  LoadingRegion: {
    category: 'Primitives',
    summary: 'A region whose content waits for data: static placeholder on the first load, the earlier content while it refreshes.',
    guidance: [
      'Put only what waits for data inside it. The header, search, commands and filters of the view stay outside, mounted in every state, so nothing moves when the data arrives.',
      'Set state to loading on the first read, refreshing while a later read runs over content that is still on screen, and ready otherwise. Keep the content you have: a region that blanks on every refresh moves the page.',
      'Give a placeholder with the shape of the content (a header and rows, cards) when bars are not enough. The region adds the 250 ms delay, so a fast read never flashes one, and the busy status.',
      'A table loads through DataTable and DataView instead: their loading state keeps the header and draws placeholder rows as tall as real rows.',
    ],
  },
  KeyHint: {
    category: 'Primitives',
    summary: 'Displays a keyboard shortcut in the surrounding typography and color.',
    guidance: [
      'Supply the platform’s shortcut notation in keys. KeyHint keeps the chord left-to-right but does not format it or bind keys.',
      'Use spokenKeys when shortcut glyphs do not read clearly, and label when the action needs text beside the chord.',
    ],
  },
  Notice: {
    category: 'Primitives',
    summary: 'An inline message in a box tinted by its tone.',
    guidance: [
      'Pick tone for the status glyph and colors: info, success, warning, or error. Write the message as a string; an optional title leads it.',
      'Add live="alert" for a problem that appears after an action, or "status" for a result. Without live, the notice is plain content.',
      'Put at most two compact Buttons in actions, such as Retry.',
    ],
  },
} satisfies Record<string, Guide>;
