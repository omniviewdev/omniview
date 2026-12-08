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
  StaleIndicator: {
    category: 'Primitives',
    summary: 'The warning glyph a page shows when its rows may be out of date.',
    guidance: [
      'Name what may be out of date and what to do about it in label. The glyph draws no text; label is its accessible name and its tooltip.',
      'Mount it for as long as the data is out of date. It appears once it has stayed mounted for graceMs (STALE_GRACE_MS by default), so a change that finishes sooner is never seen. Pass graceMs={0} when the caller already knows how long the data has been stale.',
      'Keep the rows on screen; the indicator never replaces them. It is a Tab stop so a keyboard can show its tip, and the focus passes to the next control when it goes.',
      'It is not a live region. Say the label once in the page\'s own status when it appears.',
    ],
  },
  Sparkline: {
    category: 'Primitives',
    summary: 'A line of recent samples, as small as a line of text, for the trend of a value beside its number.',
    guidance: [
      'It is an image: give it a label that says what the line is and its newest value, such as “Host CPU, 12%”. It draws no text, so print the number beside it where a sighted reader needs it.',
      'Pass the samples oldest first. The newest is on the right edge and carries a dot. A value that is not a finite number is a gap in the line, never a zero; one sample is a dot and none is the baseline, so a row keeps its shape while it waits for data.',
      'The scale is zero by default, so lines of one kind of load compare; give max for a value with a natural top, such as 100 for a percent of one core. Use scale="fit" for a value that hardly moves, a size that creeps, where the slope is the news.',
      'Tone colors the line with the state it is about: info, success, warning or error. It is never the only cue. The width is 48, 64 or 96 px and the height is a line of text; nothing moves.',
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
