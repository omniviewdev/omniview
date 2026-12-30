import type { Guide } from './catalog.ts';

export const entries = {
  AccessChip: {
    summary:
      'Show how a file, a mount or a handle is opened as a small bordered chip: RO with a lock, WO or RW.',
    guidance: [
      'Pass the mode only. The code, the lock and the words are the part’s: read access alone is muted and drawn with a lock, and a thing that can be written is in the plain text colour. It is a small Chip with the control edge.',
      'The words (Read-only, Write-only, Read and write) are what assistive technology reads and what the tip says: the chip is one image named with them. Every mode is one width, so a column of them has one edge.',
      'The chip is as tall as a line of text, so it fits a cell of a 24 px table row. Use it in its own narrow fixed column or after a path, not as a status of the row.',
    ],
  },
  Count: {
    summary:
      'A number in the one small box the kit uses for how many: after a tab label, in a filter, in a heading, in a menu.',
    guidance: [
      'Put it after the words it counts. Tabs, Chip, SectionCard, Disclosure, FilterList, the facets of PagedPicker and Menu entries draw it for their count prop, so use that prop there and use Count only where a part has none.',
      'Zero is a count and is printed as 0; thousands are grouped; set atLeast when the number is a floor and the plus follows it. It holds the number and nothing else: the words before it say what is counted.',
    ],
  },
  Badge: {
    summary:
      'A mark with a name and no text: a glyph, a number or both, for a state a page would otherwise say in a sentence.',
    guidance: [
      'Use it where a state is a glyph and a few words are all it needs: not observed, recorded by name only, sensitive, partial, cut (a number with a plus), live, starting. Pass label, which is the accessible name and the first line of the tip, and detail, one sentence more for the tip and the description. The page draws neither: the words are one hover or one Tab away, never on the surface.',
      'A number after the glyph is a value, and zero is a value. Set atLeast when the count was cut: the plus follows it and the name says or more. Set a tone to draw the edge and fill of a chip; without one the badge is the bare glyph or number in the muted colour. A tone never stands alone: the glyph, the number and the name say it too.',
      'pulse turns the glyph into the live mark (the dot), and spin makes a loader turn for work under way; both hold still under reduced motion, and the name says it either way.',
      'range takes the place of the glyph with the tilde that the lists draw in the time column of a change that was found after a gap: a time that is only known to lie between two moments. Put the range in label (the name, and the first line of the tip) and the reason in detail. With a count it says how many things have such a time.',
      'severity takes a step of the severity scale (trace, debug, info, warning, error or fatal) and draws it as every surface does: its own glyph and tint, trace the quietest with no container and fatal the one solid fill. Pass what the level is of as label ("findings"): the name says the step’s word first ("Fatal findings: 3"), so the colour is never the only cue. It excludes icon, tone, status and range.',
      'A badge that stands alone is a Tab stop, so a keyboard shows its tip. Inside a row whose own name and tip already say what the badge says, pass focusable={false}, so that a list of rows is not a list of Tab stops.',
      'The same glyph carries the same meaning on every surface: use the glyph the other surfaces use for a meaning, and never draw a second glyph for a meaning that already has one.',
    ],
  },
  Chip: {
    summary:
      'A compact label with an optional count and tone. It can be static, actionable, or removable.',
    guidance: [
      'Use a static chip for a label or tally. Keep zero when it is a real count, and name the state in text rather than relying on tone.',
      'Use onClick for an action. Supply pressed for a toggle so the native button exposes its state through aria-pressed.',
      'Use onRemove instead of onClick for a removable chip. The chip itself remains text, with a separate Remove button named for the chip.',
      'Keep labels short. Chip text can ellipsize, so supply a tooltip yourself if the full label needs to be visible.',
      'A static chip takes size="small" (16 px, one line of text, for the cells of a 24 px row), an icon, mono, and cut="middle" with a tail for a name whose end tells it apart. tone="neutral" is the control edge with no state, in the text colour of the chip’s context.',
    ],
  },
  ChipRow: {
    summary:
      'A row of chips in one line: each keeps its width, and the ones that do not fit become a +N chip that lists the rest.',
    guidance: [
      'Pass items, each with a stable key, the node to draw (a ResourceChip, or a run of text) and its label in words. The row is as tall as a line of text and takes the width of its cell.',
      'Hover or focus the +N chip and a card lists the items that did not fit, links included. From the keyboard, the Down arrow, Enter or Space on the chip takes the focus into the card and Escape gives it back; where the window has no hover card the tip lists their labels, and the chip is named with them either way.',
      'The last item that shows may be cut to about eight characters before the next one goes into the +N chip, and a link in it gives way too. Put the items that matter most first. Give each item its chrome in px (14 for a chip, 30 with a glyph) and measure a column with chipRowRun, so the column is as wide as its widest row needs. The row measures again when the fonts load, when an item changes size, and when the words of an item change: give an item the words that name it.',
    ],
  },
  FacetLabel: {
    summary:
      'Pair a filter field or choice with an optional glyph without changing its text or its matching rules.',
    guidance: [
      'Keep the full label as text. Give a field an identity glyph and an optional kit tone; use a semantic status role for a choice that denotes a state.',
      'Reuse the same visual in the table, filter picker and selection preview. The glyph is decorative and color is never the only indication.',
      'A visual may carry an image, a path on the window’s own origin, in place of the glyph; the glyph stands in when the image cannot be drawn. Use it for a facet known by its own mark, such as a plugin.',
      'Omit visual when no glyph adds meaning. Put interaction and an accessible name on the enclosing control, not on the label.',
    ],
  },
  Icon: {
    summary: 'A decorative SVG from Kit’s glyph registry, available at 12, 16, and 20 pixels.',
    guidance: [
      'Use the default 16-pixel glyph beside text, 12 pixels for small details, and 20 pixels for a toolbar button glyph.',
      'Put the accessible name on the surrounding control or in visible text. Icon is hidden from assistive technology and does not receive pointer events.',
      'Registry glyphs use the current text color, fixed artwork colors, or theme colors, depending on the glyph layer.',
      'Use motion="spin" for active work only and "pulse" for a single brief signal. Remove motion on pause, disconnect or completion. Reduced motion keeps the glyph still. Prefer Status for a state word.',
    ],
  },
  ValueChange: {
    summary:
      'One value that becomes another on one line: a version in an update, a revision in a rollback, a setting in a review.',
    guidance: [
      'Pass the old value as from and the new one as to, in your own words and units. Without from, or when the two are the same, only the new value is drawn.',
      'It takes the size, the weight and the line of the words around it, so put it in a heading, a row or a cell without a wrapper. Never type an arrow into a sentence instead: a screen reader reads “0.36.0 to 0.37.0” here.',
      'Set mono for identifiers. In a narrow place the old value gives way first, and each value that is cut is whole in its tip.',
      'For the lines that differ between two texts use DiffView. For an amount before and after use BarList, with one row for each.',
    ],
  },
  Picture: {
    summary:
      'A picture in a box that has its final size before the picture is there: a screenshot, an attachment, a preview.',
    guidance: [
      'Give the picture’s own width and height. The box takes the width it is given and these proportions, so nothing moves while the picture loads, when it fails, or when another of the same size takes its place.',
      'Say in alt what the picture shows. It is read in place of the picture, and it is what the box says when the picture cannot be loaded.',
      'Pass crop="wide" for pictures of different sizes in one row: each box is 16 by 10 and shows its picture from the top left.',
      'Pass onOpen to let a person see it larger. Put markers and controls in children: they stand above that button, placed against the box.',
      'Only a path on the window’s own origin and a data:image or blob URL are loaded. For a plugin’s icon use PluginIcon, and for a person or an account use Avatar.',
    ],
  },
  KindLabel: {
    summary:
      'The kind of a thing in a cell or a line: a small glyph and one compact word, with the whole name as the tip.',
    guidance: [
      'Use it for the kind of each row of a column (File, Dir, Pipe, Socket), where the glyph helps the eye find the row. Use FacetLabel instead for the name of a field or a choice in running text, which is not the kind of a thing.',
      'Pass the registry glyph as icon and the compact word as the text. The word is muted so the name of the row leads, and it says the kind by itself, because it is what a screen reader reads.',
      'Pass name when the word is short for a longer name: it is the tip. Without it a word that a narrow cell cuts is shown whole while it is cut.',
      'The label is as tall as a line of text and never wraps, so it fits a cell of a 24 px table row. The word gives way with an ellipsis in a narrow cell; the glyph stays.',
    ],
  },
  Markdown: {
    summary:
      'Display a Markdown document with theme typography, tables, task lists, footnotes, and copyable code.',
    guidance: [
      'Pass Markdown as `source`. Supply `label` when the document needs a named region.',
      'Raw HTML is ignored and images show their alternative text without fetching an image.',
      'Only absolute HTTP(S) links and document footnotes are interactive. A web link is an ExternalLink under a LinkProvider that has `external`; set `onOpenLink` to handle it yourself.',
    ],
  },
  MiddleEllipsis: {
    summary:
      'Fits a name in a narrow space while preserving the distinguishing suffix of a long name.',
    guidance: [
      'Place it in a width-constrained cell or row and pass the full name. Names shorter than 13 characters truncate at the end instead.',
      'Set tail when a known suffix distinguishes similar names. The default keeps a third of a long name, between 6 and 12 characters. Set path for a path: its last segments stay whole, from a slash, so a segment is never cut through.',
      'The full name remains available once as real text for assistive technology and copying. TooltipHost can show it when the name is clipped.',
    ],
  },
  MissingValue: {
    summary: 'A muted em dash for a value that is missing or does not apply.',
    guidance: [
      'Use it for absent data, not for zero or a real boolean value. It fits the surrounding text size and line height.',
      'Set state for a value that is not told: unknown, refused where it is not shared with the plugin, forbidden where the person has no access. Each has a glyph of its own. The dash has the accessible name Not applicable by default. Pass name to describe a different kind of absence.',
      'Pass reason when the cause matters. It becomes part of the accessible name rather than relying on a tooltip.',
    ],
  },
  Rating: {
    summary:
      'Show a read-only score on a five-star scale, optionally with the total number of ratings.',
    guidance: [
      'Use compact for a list, header for a detail header, summary for an aggregate, and stars for an individual rating.',
      'Pass a real score from 1 to 5. A missing or invalid score is omitted rather than displayed as zero.',
      'Supply the total only when known. The stars are decorative; assistive technology receives the score and tally once, and the display is not a tab stop.',
    ],
  },
  ResourceChip: {
    summary:
      'A reference to a thing as a small bordered chip: the glyph of its kind and its name, a link when it has a page.',
    guidance: [
      'Pass the name as text, the kind in words as kind (read before the name and the start of the tip, so the kind is never the glyph alone) and the kind’s glyph as icon. type and visual are the keys of the window’s visual store: a glyph a person chose for the type or the thing wins over icon.',
      'With to (a page of the plugin and its parameters) the chip is a link made of Link and needs a LinkProvider; without it the chip is plain text, so a reference with no page goes nowhere and looks it. A link underlines its name while the pointer is on it.',
      'Chips are for things that have an identity of their own. A fact (a size, a medium, a path) is a run of muted text, not a chip. Several chips in one cell of a table row go in a ChipRow, which keeps each at its width and says the ones that do not fit.',
      'Set mono for an identifier or a path and tail for how many trailing characters stay whole when it is cut; set cut="end" for a phrase, whose end is not what tells it apart. Pass tip for more than the kind and the name: the tip always starts with the whole name.',
    ],
  },
  ResourceRef: {
    summary:
      'A reference to a resource of a plugin: the mark of its kind, the kind in words and its name, a link when the host has a page that shows it.',
    guidance: [
      'Pass the kind in words as kind and the name as text. type and visual are the keys of the window’s visual store, so the mark is the one a person or a plugin chose for that kind of thing.',
      'target is a LinkTarget: a page of the plugin the reference is in, or a resource of any plugin ({ resource }), which the host’s LinkProvider turns into the page that shows it. A resource the host has no page for is not a link; give unavailable the words of its mark and the reference says so. With no target the reference is text.',
      'A stub, which is what a window is told of a resource it may not read, draws the mark and the kind and nothing else: it takes no name and no target. A removed resource keeps its name, struck, and goes nowhere.',
    ],
  },
  Stack: {
    summary: 'A flex container for arranging children in a column or row using Kit spacing.',
    guidance: [
      'Use the default column for vertical flow or direction="row" for horizontal flow.',
      'Use gap between children and pad inside the container. Both use the same closed scale: 2, 4, 6, 8, 12, 16, 20, and 24.',
      'Use align on the cross axis and justify on the main axis. Stack renders a div, so add semantic elements where the content needs them.',
    ],
  },
  Status: {
    summary: 'Pairs the platform’s state word with a consistent glyph for its semantic role.',
    guidance: [
      'Keep the platform’s original label. Map the state to a Kit role instead of supplying a custom glyph.',
      'Use healthy for a good verdict and running for an active lifecycle state without a verdict. Use progress with queued for work waiting to start.',
      'Progress that is not queued turns by default. Pass motion="still" when showing a snapshot, an interrupted observation or a paused run. Do not describe an active lifecycle as progress.',
      'Use attention when something needs a look, error for failure, stopped for an inactive state without failure, and info for informational messages.',
      'Keep the meaning in the label; the glyph is decorative. Yes, no, true, and false render as plain text without a glyph.',
    ],
  },
  StatusSummary: {
    summary: 'A compact overview of related statuses, values, and facts that wraps when needed.',
    guidance: [
      'Give the group a descriptive label, such as Orders API status. Supply items in reading order; an empty array renders nothing.',
      'Use status for a glyph and state label, value for a bold quantity with an optional label, text for a plain fact, and badge for a glyph or a count with a name and a tip (“250+”, a clock) when the line should not carry a sentence for a state.',
      'Use tone on value and text items as a secondary cue. Assistive technology reads the items and skips the separator dots.',
      'Give a value a detail (one sentence) when the number needs a word the line does not carry: a count of “250+” in the warning tone says it was cut, and its detail says what cut it. The value then has a tip, is a Tab stop, and is described by the detail; do not draw a second glyph for what the count already says.',
    ],
  },
  TagList: {
    summary:
      'A labeled group of wrapping metadata tags, with optional values and a disclosure for longer lists.',
    guidance: [
      'Use a descriptive group label, such as Labels or Annotations. Omit value for a key-only tag. Tags are text, not buttons.',
      'Long values truncate, while long keys keep their suffix. Keys longer than 38 characters get a separate chip for the value when one is supplied.',
      'The list shows six tags by default. Set visible to change the limit or defaultExpanded to start open. The native Show all / Show fewer button exposes its expanded state.',
    ],
  },
  Text: {
    summary:
      'Renders text in Kit’s heading, title, body, or caption style without tying visual size to document structure.',
    guidance: [
      'Use variant for visual hierarchy and as for semantics. Choose h1–h4 according to the document outline, not the desired font size.',
      'Text defaults to a span with the body variant. Use as="p" for paragraphs and tone="muted" for secondary text.',
    ],
  },
  Line: {
    summary:
      'One line of parts side by side whose words are not all one size, standing on one baseline.',
    guidance: [
      'Use it for a title and the muted fragment after it, a stage and its state, or a name and its version: words of 13 and 12 px that must read as one line. Every part with words stands on one baseline; a glyph or a tile is centred on the line.',
      'The line is one line of the surrounding type high, with its row centred in it, so a smaller text never makes it taller and a part taller than the line, such as an 18 px chip, stands out of it evenly.',
      'Give gap one step of the spacing scale between the parts. Each part is as wide as it needs; when the room is short the short parts keep theirs and a long one gives way with its own ellipsis. The line does not wrap. Use as="div" or as="li" where a span may not stand.',
    ],
  },
  Avatar: {
    summary:
      'The tile of a connection: a rounded square in its color that holds its letters, a glyph or a picture.',
    guidance: [
      'Pass identity: that of a connection of context.connections, or one that connectionIdentity of @omniviewdev/runtime/ui/v2 makes. The host makes the letters and the color, keeps what a person chose, and draws the tile again when it changes.',
      'Most parts that name a connection take identity themselves: a row, a crumb, a fact, a chip, a field, an option, the subject of a question. Use Avatar where none does.',
      'Sizes are 16 in a row or a line of text, 20 beside a name in a list, 24 on a rail, 28 beside two lines of text and 40 in a page’s header. Give connected only where no word beside the tile says the state.',
      'An avatar is decoration, because the name sits beside it. Pass label only when the avatar alone means something; it then becomes an image.',
      'An avatar of a person or an account takes person, the name: its initials in a circle.',
      'name, shape, color, icon, image and visual are deprecated. They still draw a box of a name, a glyph or a picture.',
    ],
  },
  Disclosure: {
    summary: 'A heading with one full-width trigger over a body that is mounted only while open.',
    guidance: [
      'Give it a title and optional muted meta, such as a count. Use level 3 below a page section and 4 below that; the look is the same.',
      'Own it with open and onOpenChange, or use defaultOpen. The trigger is a native button with aria-expanded, and the body is a region while it exists.',
      'lead and aside are controls beside the trigger, such as a select-all checkbox or a Remove button. They are siblings of the heading and their own Tab stops.',
    ],
  },
  Divider: {
    summary:
      'A one-pixel line in the subtle border colour that can run to the edge of a padded pane.',
    guidance: [
      'Use bleed end between the rows of a settings page: the line stops at the row start and reaches the pane edge, past the container padding (--ov-page-pad). The container that pads owns that padding.',
      'Use inset 1 or 2 for the rows of a nested group; the start moves by that many steps of the indentation scale. Use orientation vertical only between items of one line.',
    ],
  },
  GroupHeader: {
    summary:
      'A titled separator over the rows of a group: a title, a line to the pane edge, and optionally a fold.',
    guidance: [
      'Give it a Title Case title of four words at most. Set collapsible for a group that folds: the title is the trigger, the chevron sits in the disclosure slot, and the body is mounted only while open. Pass count to show how many rows changed while it is folded.',
      'Nest a group inside its parent and say its depth (1 or 2): its header and rows start that many indentation steps in. The line runs to the pane edge unless bleed is none.',
    ],
  },
  Highlight: {
    summary:
      'Text with the matches of a search marked, drawn as plain text when there is nothing to mark.',
    guidance: [
      'Build a matcher with createMatcher from the query and its modes (case, whole word, regex), and pass it with the text. Each match becomes a mark; the rest stays plain text.',
      'Without a matcher, with an empty query or with no match, it returns the text itself, so a list that mostly does not match draws no extra element.',
    ],
  },
  ShortcutRecorder: {
    summary:
      'A field that records a keyboard shortcut from the keys pressed, shows it as keycaps, and says why it cannot be used.',
    guidance: [
      'Focus it and press the keys. A chord needs a modifier unless it is a function key; Escape cancels and Tab leaves the field. The value is written in the SDK grammar for the platform.',
      'Pass validate to refuse a chord, such as one another command holds: the message is shown and Save is blocked. Use mode find to commit each chord as it is pressed, with no modifier rule and no validation, to search by shortcut.',
    ],
  },
  Toolbar: {
    summary:
      'One command lane of a pane: controls at the start, free space, and controls at the end.',
    guidance: [
      'Put ToolbarToggle, IconButton, Button and ToolbarSeparator in it. It paints nothing and has no margin; the pane owns both.',
      'Every control stays a Tab stop, and the arrow keys, Home and End move between its buttons as well. A field inside it keeps its own arrows.',
    ],
  },
  Tree: {
    summary:
      'A tree you choose from: nested rows, one selected, one Tab stop, and the keys of the WAI-ARIA tree view.',
    guidance: [
      'Give it the rows, the open groups, the selection and the filter; it draws them and reports what the person did. Rows are fixed-height and only the ones in view are in the document, so ten thousand rows cost what sixty do.',
      'A row can carry muted detail, a count, a status glyph, a modified dot and a trailing slot of yours after its label. A leaf label lines up with its siblings through the reserved chevron slot.',
      'Down and Up, Home and End, Right and Left, a typed word, Enter and Space, and Shift+F10 for the row menu all work without wiring.',
    ],
  },
  SettingsRow: {
    summary:
      'One row of a settings page: label, control, help, message, modified marker and reset, with an optional divider to the pane edge.',
    guidance: [
      'Use aligned (the default) for a text, select, number or path control: the label has its own column and the control is capped, with the help and the message under it, and only while there are any. A switch stands in the same column. Use stacked for a list or a wide editor.',
      'Pass modified and onReset when the value differs from its default: a bar marks the row start and the reset button fills a 24 px slot that is held either way. Say depth for a setting that depends on another, and divider on every row of a group but the last.',
    ],
  },
  ToolHeader: {
    summary: 'The compact header of a side tool: a title and a cluster of icon buttons.',
    guidance: [
      'Name the region with label. The title is one line and clips with an ellipsis.',
      'Pass actions as icon buttons: a command with onSelect and optional disabledReason, or a menu with the ID useMenu returned. Mount a MenuHost for menus.',
      'The actions are one Tab stop moved by the arrow keys. They are hidden by opacity until the pointer or focus is in the header, and stay available to keyboard and assistive technology.',
    ],
  },
} satisfies Record<string, Guide>;
