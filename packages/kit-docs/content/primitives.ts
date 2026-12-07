import type { Guide } from './catalog.ts';

export const entries = {
  AccessChip: {
    category: 'Primitives',
    summary: 'Show how a file, a mount or a handle is opened as a small bordered chip: RO with a lock, WO or RW.',
    guidance: [
      'Pass the mode only. The code, the lock, the tone and the words are the part’s: read access alone is muted and drawn with a lock, any write takes the info tone.',
      'The words (Read only, Write only, Read and write) are what assistive technology reads and what the tip says. The code is for the eye and is hidden from assistive technology.',
      'The chip is as tall as a line of text, so it fits a cell of a 24 px table row. Use it in its own narrow fixed column or after a path, not as a status of the row.',
    ],
  },
  Chip: {
    category: 'Primitives',
    summary: 'A compact label with an optional count and tone. It can be static, actionable, or removable.',
    guidance: [
      'Use a static chip for a label or tally. Keep zero when it is a real count, and name the state in text rather than relying on tone.',
      'Use onClick for an action. Supply pressed for a toggle so the native button exposes its state through aria-pressed.',
      'Use onRemove instead of onClick for a removable chip. The chip itself remains text, with a separate Remove button named for the chip.',
      'Keep labels short. Chip text can ellipsize, so supply a tooltip yourself if the full label needs to be visible.',
    ],
  },
  FacetLabel: {
    category: 'Primitives',
    summary: 'Pair a filter field or choice with an optional glyph without changing its text or its matching rules.',
    guidance: [
      'Keep the full label as text. Give a field an identity glyph and an optional kit tone; use a semantic status role for a choice that denotes a state.',
      'Reuse the same visual in the table, filter picker and selection preview. The glyph is decorative and color is never the only indication.',
      'Omit visual when no glyph adds meaning. Put interaction and an accessible name on the enclosing control, not on the label.',
    ],
  },
  Icon: {
    category: 'Primitives',
    summary: 'A decorative SVG from Kit’s glyph registry, available at 12, 16, and 20 pixels.',
    guidance: [
      'Use the default 16-pixel glyph beside text, 12 pixels for small details, and 20 pixels for a toolbar button glyph.',
      'Put the accessible name on the surrounding control or in visible text. Icon is hidden from assistive technology and does not receive pointer events.',
      'Registry glyphs use the current text color, fixed artwork colors, or theme colors, depending on the glyph layer.',
    ],
  },
  KindLabel: {
    category: 'Primitives',
    summary: 'The kind of a thing in a cell or a line: a small glyph and one compact word, with the whole name as the tip.',
    guidance: [
      'Use it for a column of kinds (File, Dir, Pipe) where the word is short and the glyph helps the eye find it. Pass the registry glyph as icon and the compact word as the text.',
      'Pass name when the word is short for a longer name. It is the tip, which repeats what the label says; the word itself must say the kind, because it is what a screen reader reads.',
      'The label is as tall as a line of text and never wraps, so it fits a cell of a 24 px table row. The word gives way with an ellipsis in a narrow cell; the glyph stays.',
    ],
  },
  Markdown: {
    category: 'Primitives',
    summary: 'Display a Markdown document with theme typography, tables, task lists, footnotes, and copyable code.',
    guidance: [
      'Pass Markdown as `source`. Supply `label` when the document needs a named region.',
      'Raw HTML is ignored and images show their alternative text without fetching an image.',
      'Only absolute HTTP(S) links and document footnotes are interactive. Set `onOpenLink` when the host should own external navigation.',
    ],
  },
  MiddleEllipsis: {
    category: 'Primitives',
    summary: 'Fits a name in a narrow space while preserving the distinguishing suffix of a long name.',
    guidance: [
      'Place it in a width-constrained cell or row and pass the full name. Names shorter than 13 characters truncate at the end instead.',
      'Set tail when a known suffix distinguishes similar names. The default keeps a third of a long name, between 6 and 12 characters.',
      'The full name remains available once as real text for assistive technology and copying. TooltipHost can show it when the name is clipped.',
    ],
  },
  MissingValue: {
    category: 'Primitives',
    summary: 'A muted em dash for a value that is missing or does not apply.',
    guidance: [
      'Use it for absent data, not for zero or a real boolean value. It fits the surrounding text size and line height.',
      'The dash has the accessible name Not applicable by default. Pass name to describe a different kind of absence.',
      'Pass reason when the cause matters. It becomes part of the accessible name rather than relying on a tooltip.',
    ],
  },
  Rating: {
    category: 'Primitives',
    summary: 'Show a read-only score on a five-star scale, optionally with the total number of ratings.',
    guidance: [
      'Use compact for a list, header for a detail header, summary for an aggregate, and stars for an individual rating.',
      'Pass a real score from 1 to 5. A missing or invalid score is omitted rather than displayed as zero.',
      'Supply the total only when known. The stars are decorative; assistive technology receives the score and tally once, and the display is not a tab stop.',
    ],
  },
  ResourceChip: {
    category: 'Primitives',
    summary: 'A reference to a thing as a small bordered chip: the glyph of its kind and its name, a link when it has a page.',
    guidance: [
      'Pass the name as text and the kind’s glyph as icon. With to (a page of the plugin and its parameters) the chip is a link made of Link and needs a LinkProvider; without it the chip is plain text, so a reference with no page goes nowhere and looks it.',
      'Several chips sit in one cell of a table row: each is as tall as a line of text. Lay them out in a row of Stack; each gives way in the middle of its name, keeping the end.',
      'Set mono for an identifier or a path and tail for how many trailing characters stay whole when it is cut. Add a tip with tip() when the glyph alone does not say what the chip is.',
    ],
  },
  Stack: {
    category: 'Primitives',
    summary: 'A flex container for arranging children in a column or row using Kit spacing.',
    guidance: [
      'Use the default column for vertical flow or direction="row" for horizontal flow.',
      'Use gap between children and pad inside the container. Both use the same closed scale: 2, 4, 6, 8, 12, 16, 20, and 24.',
      'Use align on the cross axis and justify on the main axis. Stack renders a div, so add semantic elements where the content needs them.',
    ],
  },
  Status: {
    category: 'Primitives',
    summary: 'Pairs the platform’s state word with a consistent glyph for its semantic role.',
    guidance: [
      'Keep the platform’s original label. Map the state to a Kit role instead of supplying a custom glyph.',
      'Use healthy for a good verdict and running for an active lifecycle state without a verdict. Use progress with queued for work waiting to start.',
      'Use attention when something needs a look, error for failure, stopped for an inactive state without failure, and info for informational messages.',
      'Keep the meaning in the label; the glyph is decorative. Yes, no, true, and false render as plain text without a glyph.',
    ],
  },
  StatusSummary: {
    category: 'Primitives',
    summary: 'A compact overview of related statuses, values, and facts that wraps when needed.',
    guidance: [
      'Give the group a descriptive label, such as Orders API status. Supply items in reading order; an empty array renders nothing.',
      'Use status for a glyph and state label, value for a bold quantity with an optional label, and text for a plain fact.',
      'Use tone on value and text items as a secondary cue. Assistive technology reads the items and skips the separator dots.',
    ],
  },
  TagList: {
    category: 'Primitives',
    summary: 'A labeled group of wrapping metadata tags, with optional values and a disclosure for longer lists.',
    guidance: [
      'Use a descriptive group label, such as Labels or Annotations. Omit value for a key-only tag. Tags are text, not buttons.',
      'Long values truncate, while long keys keep their suffix. Keys longer than 38 characters get a separate chip for the value when one is supplied.',
      'The list shows six tags by default. Set visible to change the limit or defaultExpanded to start open. The native Show all / Show fewer button exposes its expanded state.',
    ],
  },
  Text: {
    category: 'Primitives',
    summary: 'Renders text in Kit’s heading, title, body, or caption style without tying visual size to document structure.',
    guidance: [
      'Use variant for visual hierarchy and as for semantics. Choose h1–h4 according to the document outline, not the desired font size.',
      'Text defaults to a span with the body variant. Use as="p" for paragraphs and tone="muted" for secondary text.',
    ],
  },
  Avatar: {
    category: 'Primitives',
    summary: 'A small fixed-size box that stands for someone or something: initials, a glyph, or a picture.',
    guidance: [
      'Pass name; the initials and, without color, a tint from four hues come from it, so one name looks the same everywhere. Use color for a solid data-palette fill.',
      'Use icon for a glyph or image for a picture from a data: or blob: URL. Never both. Sizes are 16, 20, 24, and 28; the shape is circle or square.',
      'Pass visual with the key of a connection or folder to draw the picture or glyph and tone the host resolved for it. Without one, or without a VisualSourceProvider, the avatar keeps its own face.',
      'An avatar is decoration, because the name sits beside it. Pass label only when the avatar alone means something; it then becomes an image.',
    ],
  },
  Disclosure: {
    category: 'Layout',
    summary: 'A heading with one full-width trigger over a body that is mounted only while open.',
    guidance: [
      'Give it a title and optional muted meta, such as a count. Use level 3 below a page section and 4 below that; the look is the same.',
      'Own it with open and onOpenChange, or use defaultOpen. The trigger is a native button with aria-expanded, and the body is a region while it exists.',
      'lead and aside are controls beside the trigger, such as a select-all checkbox or a Remove button. They are siblings of the heading and their own Tab stops.',
    ],
  },
  ToolHeader: {
    category: 'Layout',
    summary: 'The compact header of a side tool: a title and a cluster of icon buttons.',
    guidance: [
      'Name the region with label. The title is one line and clips with an ellipsis.',
      'Pass actions as icon buttons: a command with onSelect and optional disabledReason, or a menu with the ID useMenu returned. Mount a MenuHost for menus.',
      'The actions are one Tab stop moved by the arrow keys. They are hidden by opacity until the pointer or focus is in the header, and stay available to keyboard and assistive technology.',
    ],
  },
} satisfies Record<string, Guide>;
