import type { ColorRole } from './manifest.ts';

const editor = 'CodeEditor';
const terminal = 'Host terminal emulator';
const ansi = 'Host terminal emulator, LogView';
const status = 'Status';
const data = 'Avatar, GraphCanvas, Sparkline';
const brand = 'KindTile, PluginIcon, host navigation tree';
const tint = 'Avatar, GraphCanvas, SwatchPicker';
const graph = 'GraphCanvas';
const diff = 'DiffView, ThemeGallery diff sample';

// Representative paint consumers, not a list of places where a string happens
// to match. Keep this metadata with the kit; the SDK reference is an artifact.
export const ROLE_REFERENCE = {
  'bg-window': [
    'Window chrome behind the work area.',
    'Host window frame, CodeEditor background compositing',
  ],
  'bg-island': [
    'Main work surface inside the window.',
    'Host work area, InspectorPanel, DataTable',
  ],
  'bg-editor': ['Editing and code-reading surface.', 'CodeEditor, Accessible View'],
  'bg-dialog': ['Sheet and dialog surface.', 'Sheet, host Settings window'],
  'bg-inline': [
    'Inset surface embedded in another surface.',
    'FormControl, LogView, Markdown code spans',
  ],
  'bg-popup': ['Raised transient surface for menus and panels.', 'Menu, Popover, Command Palette'],
  'bg-feedback': ['Small floating surface for brief feedback.', 'TooltipHost, host toasts'],

  fg: ['Primary text and default foreground.', 'Text, DataTable, Navigation tree'],
  'fg-muted': [
    'Secondary text such as labels and supporting metadata.',
    'Field, PageHeader, DataTable',
  ],
  'fg-secondary': ['Low-emphasis marks and nonessential text.', 'Notice, Meter, TimeAxis'],
  'fg-disabled': ['Text in disabled controls.', 'Checkbox, Menu, SegmentedControl'],
  'fg-editor': ['Plain text on the editing surface.', 'CodeEditor, Accessible View'],
  'fg-over-accent': ['Text or marks on a primary accent fill.', 'Checkbox, Toggle, DataTable'],
  'fg-on-data': ['Text or marks on a solid data-color fill.', 'Avatar, Meter, SwatchPicker'],

  icon: ['Default foreground for interface icons.', 'IconButton, EmptyState, InspectorPanel'],
  'icon-disabled': [
    'Icon foreground for disabled controls.',
    'Checkbox, SearchField, host navigation buttons',
  ],
  'icon-active': ['Icon foreground for active controls.', 'RailItem, ListFilterBar'],

  'border-subtle': [
    'Quiet divider or boundary between adjacent surfaces.',
    'DataTable, DiffView, Matrix',
  ],
  'border-popup': ['Outline of a raised popup or sheet.', 'Menu, Popover, Sheet'],
  'border-control': [
    'Essential control boundary or plot baseline. Also supplies the quieter border-rest CSS token for redundant outlines.',
    'FormControl, Toggle, Sparkline',
  ],
  'border-disabled': ['Outline of a disabled control.', 'Checkbox, SearchField, Toggle'],
  'border-raised': [
    'More prominent outline for an inset or raised element.',
    'Checkbox, DiffView, ResourceChip',
  ],

  accent: ['Primary accent for actions and active marks.', 'Checkbox, Meter, LevelMeter, Timeline'],
  link: ['Foreground of links and link-like actions.', 'Link, Markdown, CodeEditor'],

  'selection-active': [
    'Selection fill while the owning control has focus.',
    'CodeEditor, DataTable, LogView',
  ],
  'selection-inactive': [
    'Selection fill when the owning control is out of focus.',
    'CodeEditor, DataTable, LogView',
  ],

  'tab-bg': ['Fill behind an active tab.', 'Tabs, host Tab Strip, panel tabs'],
  'tab-border': ['Edge of an active tab.', 'Tabs, host Tab Strip, panel tabs'],
  'tab-inactive-bg': ['Fill behind an inactive tab.', 'ThemeGallery workspace preview only'],
  'tab-inactive-border': ['Edge of an inactive tab.', 'ThemeGallery workspace preview only'],

  'segment-bg': ['Background of a segmented control.', 'SegmentedControl, LogView'],
  'segment-border': ['Border and separators of a segmented control.', 'SegmentedControl, LogView'],
  'segment-focused-bg': ['Fill of the focused segment.', 'SegmentedControl, LogView'],

  'hover-row': ['Overlay for a row under the pointer.', 'DataTable, ListRows, navigation tree'],
  'hover-toolbar': [
    'Overlay for a toolbar control under the pointer.',
    'SearchField, RailItem, host Status Bar',
  ],
  pressed: [
    'Overlay for a control while pressed.',
    'Host navigation buttons, Status Bar, Command Palette trigger',
  ],

  'success-fg': ['Foreground for positive feedback and measurements.', 'Badge, Chip, Meter'],
  'warning-fg': ['Foreground for cautionary feedback and measurements.', 'Badge, Field, Meter'],
  'error-fg': [
    'Foreground for destructive actions and error feedback.',
    'ConfirmDialog, Field, Menu',
  ],
  'info-bg': ['Surface fill of informational feedback.', 'Notice, Badge, Chip'],
  'info-border': ['Outline of informational feedback.', 'Notice, Badge, Chip'],
  'warning-bg': ['Surface fill of cautionary feedback.', 'Notice, Badge, LogView'],
  'warning-border': ['Outline of cautionary feedback.', 'Notice, Badge, ResourceCard'],
  'error-bg': ['Surface fill of error feedback.', 'Notice, Badge, DataView'],
  'error-border': ['Outline of error feedback.', 'Notice, Badge, ResourceCard'],
  'success-bg': ['Surface fill of positive feedback.', 'Notice, Badge, Chip'],
  'success-border': ['Outline of positive feedback.', 'Notice, Badge, Chip'],
  'error-control': [
    'Focus ring on a control with an error.',
    'FormControl, SearchField, ValuePicker',
  ],
  'error-control-inactive': [
    'Unfocused control border when validation fails.',
    'FormControl, SearchField, ValuePicker',
  ],
  'warning-control': ['Focus ring on a control with a warning.', 'FormControl, ValuePicker'],
  'warning-control-inactive': [
    'Unfocused control border when validation warns.',
    'FormControl, ValuePicker',
  ],
  'progress-track': [
    'Unfilled portion of a progress or measurement indicator.',
    'ProgressBar, Meter, Slider',
  ],

  'syntax-keyword': ['Language keywords.', editor],
  'syntax-string': ['String literals.', editor],
  'syntax-number': ['Numeric literals.', editor],
  'syntax-comment': ['Comments.', editor],
  'syntax-function': ['Function names.', editor],
  'syntax-key': ['Field or property keys.', editor],
  'syntax-type': ['Type names.', editor],
  'syntax-variable': ['Variable names.', editor],
  'syntax-annotation': ['Annotations or decorators.', editor],
  'syntax-operator': ['Operators and other tokens a language maps to this role.', editor],

  'icon-info': [
    'Artwork ink for the information glyph.',
    'ThemeGallery information glyph; derived status-info paint',
  ],
  'icon-success': [
    'Artwork ink for success and play glyphs.',
    'Icon, editor gutter; derived status-healthy and status-running paint',
  ],
  'icon-warning': [
    'Artwork ink for the warning glyph.',
    'Editor gutter; derived status-attention paint',
  ],
  'icon-warning-mark': ['Contrasting mark inside a filled warning glyph.', 'Icon, GraphCanvas'],
  'icon-error': ['Artwork ink for the error glyph.', 'Editor gutter; derived status-error paint'],
  'icon-chevron': ['Artwork ink for chevrons and disclosure arrows.', 'Icon, GraphCanvas'],
  'icon-help': ['Artwork ink for the help glyph.', 'ThemeGallery help glyph only'],

  'brand-orange': ['Orange identity hue for plugins and resources.', brand],
  'brand-green': ['Green identity hue for plugins and resources.', brand],
  'brand-blue': ['Blue identity hue for plugins and resources.', brand],
  'brand-purple': ['Purple identity hue for plugins and resources.', brand],
  'brand-pink': ['Pink identity hue for plugins and resources.', brand],
  'brand-red': ['Red identity hue for plugins and resources.', brand],
  'brand-teal': ['Teal identity hue for plugins and resources.', brand],

  'tint-blue': ['Surface tint for the blue data hue.', tint],
  'tint-green': ['Surface tint for the green data hue.', tint],
  'tint-amber': ['Surface tint for the amber data hue.', tint],
  'tint-red': ['Surface tint for the red data hue.', tint],
  'tint-purple': ['Surface tint for the purple data hue.', tint],
  'tint-cyan': ['Surface tint for the cyan data hue.', tint],
  'tint-gray': ['Surface tint for the gray data hue.', tint],

  'focus-ring': [
    'Visible outer edge of a keyboard focus indicator.',
    'FormControl, Button, GraphCanvas, host Tab Strip',
  ],
  'focus-ring-inner': [
    'Inner separation between a focused control and its outer ring.',
    'FormControl, NumberInput, SearchField, ValuePicker',
  ],

  'terminal-bg': ['Default terminal canvas background.', terminal],
  'terminal-fg': ['Default terminal text foreground.', terminal],
  'terminal-cursor': ['Terminal cursor color.', terminal],
  'terminal-cursor-accent': ['Character color beneath a block cursor.', terminal],
  'terminal-selection': ['Selection fill in a focused terminal.', terminal],
  'terminal-selection-inactive': ['Selection fill in an unfocused terminal.', terminal],
  'ansi-black': ['ANSI palette color 0 (black).', terminal],
  'ansi-red': ['ANSI palette color 1 (red).', ansi],
  'ansi-green': ['ANSI palette color 2 (green).', ansi],
  'ansi-yellow': ['ANSI palette color 3 (yellow).', ansi],
  'ansi-blue': ['ANSI palette color 4 (blue).', ansi],
  'ansi-magenta': ['ANSI palette color 5 (magenta).', ansi],
  'ansi-cyan': ['ANSI palette color 6 (cyan).', ansi],
  'ansi-white': ['ANSI palette color 7 (white).', terminal],
  'ansi-bright-black': ['ANSI palette color 8 (bright black).', ansi],
  'ansi-bright-red': ['ANSI palette color 9 (bright red).', ansi],
  'ansi-bright-green': ['ANSI palette color 10 (bright green).', ansi],
  'ansi-bright-yellow': ['ANSI palette color 11 (bright yellow).', ansi],
  'ansi-bright-blue': ['ANSI palette color 12 (bright blue).', ansi],
  'ansi-bright-magenta': ['ANSI palette color 13 (bright magenta).', ansi],
  'ansi-bright-cyan': ['ANSI palette color 14 (bright cyan).', ansi],
  'ansi-bright-white': ['ANSI palette color 15 (bright white).', terminal],

  'status-healthy': ['Glyph ink for a healthy or successful state.', 'Status, GraphCanvas'],
  'status-healthy-tint': ['Background behind a healthy status glyph.', 'Status, GraphCanvas'],
  'status-running': ['Glyph ink for an active or running state.', 'Status, GraphCanvas'],
  'status-running-tint': ['Interior and background of a running status glyph.', 'Status, Badge'],
  'status-progress': ['Glyph ink for a state that is in progress.', status],
  'status-progress-tint': ['Background behind an in-progress status glyph.', status],
  'status-attention': ['Glyph ink for a state that needs attention.', 'Status, GraphCanvas'],
  'status-attention-tint': [
    'Background behind a needs-attention status glyph.',
    'Status, GraphCanvas',
  ],
  'status-error': ['Glyph ink for a failed or error state.', 'Status, GraphCanvas, ProblemList'],
  'status-error-tint': ['Background behind an error status glyph.', 'Status, GraphCanvas'],
  'status-stopped': ['Glyph ink for a stopped state.', status],
  'status-stopped-tint': ['Background behind a stopped status glyph.', status],
  'status-info': ['Glyph ink for an informational state.', 'Status, GraphCanvas, Notice'],
  'status-info-tint': ['Background behind an informational status glyph.', status],

  'data-blue': ['Blue data-series and category hue.', data],
  'data-green': ['Green data-series and category hue.', data],
  'data-amber': ['Amber data-series and category hue.', data],
  'data-red': ['Red data-series and category hue.', data],
  'data-purple': ['Purple data-series and category hue.', data],
  'data-cyan': ['Cyan data-series and category hue.', data],
  'data-gray': ['Neutral gray data-series and category hue.', data],
  'chart-grid': ['Chart grid lines and guides.', 'Timeline'],
  'chart-axis': ['Chart axis labels and marks.', 'Timeline, TimeAxis'],

  'graph-canvas': ['Background of the live graph canvas.', graph],
  'graph-canvas-past': ['Canvas background while viewing graph history.', graph],
  'graph-edge': ['Stroke for ordinary graph links.', graph],
  'graph-edge-weak': ['Stroke for de-emphasized graph links.', graph],
  'graph-ring': ['Outline around a graph node.', graph],
  'graph-selected': ['Outline for a selected graph node.', graph],

  'diff-added-bg': ['Line fill behind added content.', `${diff}, CodeEditor`],
  'diff-removed-bg': ['Line fill behind removed content.', `${diff}, CodeEditor`],
  'diff-added-fg': ['Line text for added content.', diff],
  'diff-removed-fg': ['Line text for removed content.', diff],

  'identity-ink': ['Letters or a glyph on an identity tile.', 'Avatar, SwatchPicker'],
  'identity-blue': ['Fill of a blue identity tile.', 'Avatar, SwatchPicker'],
  'identity-purple': ['Fill of a purple identity tile.', 'Avatar, SwatchPicker'],
  'identity-teal': ['Fill of a teal identity tile.', 'Avatar, SwatchPicker'],
  'identity-pink': ['Fill of a pink identity tile.', 'Avatar, SwatchPicker'],
  'identity-neutral': ['Fill of a neutral identity tile.', 'Avatar, SwatchPicker'],
  'identity-orange': ['Fill of an orange identity tile.', 'Avatar, SwatchPicker'],
  'identity-green': ['Fill of a green identity tile.', 'Avatar, SwatchPicker'],
  'identity-red': ['Fill of a red identity tile.', 'Avatar, SwatchPicker'],

  'shadow-color': [
    'Ink for popup and tooltip shadows. The kit keeps their size and fade fixed.',
    'Menus, dialogs, tooltips, ThemeGallery',
  ],
} as const satisfies Record<ColorRole, readonly [description: string, consumers: string]>;
