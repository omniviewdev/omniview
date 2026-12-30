// What the shell probe measures, in the mock and in the shell, with the same names.
//
//   TARGETS  every region and part: a selector in the mock, a selector in the shell, and how the two rectangles are compared
//   STYLES   the computed style each target must have, equal in both
//
// The shell is built on purpose with fewer parts than the mock draws (slice 1a plan 1.2: no search field above
// the tree, no rail tools, no tab close, no scope menus, no panel toggle), so a target says what is comparable:
//   abs        x, y, width and height
//   x-w, x-w-h x and width (and height): a region whose top or height depends on what is above or inside it
//   y-h        top and height only
//   size       width and height
//   rel:<name> the rectangle relative to the top left of another target (a part inside a region), and its size
//   text       (a flag) a run of text: x, width and the vertical centre, not the height (an inline box's height is the engine's content area)
// `adjust` records exact differences from the baseline: scope moved into the header, the page gained its old 40 px, and read-only faces have no chevron (12 px and a 4 px gap).
//
// The tree's rows and their parts are the kit Tree's, measured by `packages/kit/probes/tree-probe.mjs`, not compared with the mock's rows.
// The mock is opened on its one reference screen, which `packages/kit/probes/mock-screen.mjs` names (the mock's own words stay with the recordings of the mock);
// the shell is opened on the fixture (fixture.tsx, `?case=full`): the same frame with invented, neutral registrations. The probe names no plugin's screen.

const topRow = '[data-shell-region="topRow"]';
const tab = '[data-shell-part="tab"]';
const face = (n) => `[data-shell-part="scopeFace"]:nth-child(${n})`;
const crumbs = '[data-shell-region="statusBar"] nav';

/** `rail` marks what the rail's track moves or narrows: by the px the shell's track is wider than the mock's 40 px rail (#1013), read from the frame and not written here. */
export const MOCK_RAIL = 40;

export const TARGETS = [
  { name: 'window', mock: '.app', shell: '[data-shell-part="window"]', cmp: 'abs' },
  { name: 'topRow', mock: '.topbar', shell: topRow, cmp: 'abs' },
  { name: 'safeArea', mock: '.topbar__safe', shell: '[data-shell-part="safeArea"]', cmp: 'abs' },
  // The mock's three window dots are not compared: the shell draws none (#895), the native window draws its own controls in the safe area.
  // A face is 32 px in the 40 px row, where the mock's is 28 px: 2 px more above and below, so what is centred in it is 2 px further from its top.
  { name: 'tab', mock: '.tab-item', shell: tab, cmp: 'abs', adjust: { y: -2, h: 4 } },
  {
    name: 'tabIcon',
    mock: '.tab__lead svg',
    shell: `${tab} svg`,
    cmp: 'rel:tab',
    adjust: { y: 2 },
  },
  {
    name: 'tabTitle',
    mock: '.tab__head',
    shell: `${tab} [data-ov-variant]`,
    cmp: 'rel:tab',
    text: true,
    adjust: { cy: 2 },
  },
  { name: 'rail', mock: '.frame__rail', shell: '[data-shell-part="rail"]', cmp: 'abs' },
  {
    name: 'sidebar',
    mock: '.frame__sidebar',
    shell: '[data-shell-region="sidebar"]',
    cmp: 'abs',
    rail: { x: 1 },
  },
  {
    name: 'sidebarHeader',
    mock: '.toolheader',
    shell: '[data-shell-part="sidebarHeader"]',
    cmp: 'abs',
    rail: { x: 1 },
  },
  {
    name: 'sidebarTitle',
    mock: '.toolheader__title',
    shell: '[data-shell-part="sidebarHeader"] h2',
    cmp: 'rel:sidebarHeader',
    text: true,
  },
  { name: 'tree', mock: '.tree', shell: '[role="tree"]', cmp: 'x-w', rail: { x: 1 } },
  {
    name: 'island',
    mock: '.frame__island',
    shell: '[data-shell-region="island"]',
    cmp: 'abs',
    rail: { x: 1, w: -1 },
  },
  {
    name: 'lane',
    mock: '.frame__lane',
    shell: '[data-shell-part="lane"]',
    cmp: 'y-h',
    adjust: { y: -40 },
  },
  {
    name: 'face1',
    mock: '.frame__lane button:nth-of-type(1)',
    shell: face(1),
    cmp: 'rel:lane',
    adjust: { x: -12, w: -16 },
  },
  {
    name: 'face1Icon',
    mock: '.frame__lane button:nth-of-type(1) > .ic:first-child svg',
    shell: `${face(1)} svg`,
    cmp: 'rel:face1',
  },
  {
    name: 'face1Label',
    mock: '.frame__lane button:nth-of-type(1) [data-scope-label]',
    shell: `${face(1)} [data-shell-part="cutName"]`,
    cmp: 'rel:face1',
    text: true,
  },
  {
    name: 'face2',
    mock: '.frame__lane button:nth-of-type(2)',
    shell: face(2),
    cmp: 'rel:lane',
    adjust: { x: -28, w: -16 },
  },
  {
    name: 'face2Icon',
    mock: '.frame__lane button:nth-of-type(2) > .ic:first-child svg',
    shell: `${face(2)} svg`,
    cmp: 'rel:face2',
  },
  {
    name: 'face2Label',
    mock: '.frame__lane button:nth-of-type(2) [data-scope-label]',
    shell: `${face(2)} [data-shell-part="cutName"]`,
    cmp: 'rel:face2',
    text: true,
  },
  {
    name: 'page',
    mock: '.frame__page',
    shell: '[data-shell-part="page"]',
    cmp: 'abs',
    adjust: { y: -40, h: 40 },
    rail: { x: 1, w: -1 },
  },
  { name: 'statusBar', mock: '.statusbar', shell: '[data-shell-region="statusBar"]', cmp: 'abs' },
  { name: 'path', mock: '.status-path', shell: crumbs, cmp: 'y-h' },
  {
    name: 'crumb1',
    mock: '.status-path > :nth-child(1)',
    shell: `${crumbs} li:nth-child(1) [data-ov-variant]`,
    cmp: 'rel:path',
    text: true,
  },
  {
    name: 'chevron1',
    mock: '.status-path > :nth-child(2) svg',
    shell: `${crumbs} li:nth-child(1) svg`,
    cmp: 'rel:path',
  },
  {
    name: 'crumb2',
    mock: '.status-path > :nth-child(3)',
    shell: `${crumbs} li:nth-child(2) [data-ov-variant]`,
    cmp: 'rel:path',
    text: true,
  },
  {
    name: 'chevron2',
    mock: '.status-path > :nth-child(4) svg',
    shell: `${crumbs} li:nth-child(2) svg`,
    cmp: 'rel:path',
  },
  {
    name: 'crumb3',
    mock: '.status-path > :nth-child(5)',
    shell: `${crumbs} li:nth-child(3) [data-ov-variant]`,
    cmp: 'rel:path',
    text: true,
  },
];

const text = ['color', 'fontSize', 'fontWeight', 'lineHeight'];
const surface = ['backgroundColor', 'borderTopLeftRadius'];

/** Computed style that must be equal. `edge` is the colour of a 1 px edge: a border in the mock, an inset shadow in the shell. `own` is read and not held to the mock. `look` is where the look of the window left the mock by a rule of the theme (packages/kit/src/theme/grounds.ts): the part is held to that rule instead, as the value has it at the part itself. */
export const STYLES = [
  { name: 'window', props: ['backgroundColor'] },
  { name: 'topRow', props: ['backgroundColor'], sharedFill: true },
  // The fill and the edge of the tab on screen are the shell's own (decision A33), not the mock's: strip-probe.mjs holds them to their tokens.
  { name: 'tab', props: [...surface, 'edge'], own: ['backgroundColor', 'edge'] },
  { name: 'tabTitle', props: text },
  // One ground for the whole frame: the sidebar stands on it and is no box of its own.
  {
    name: 'sidebar',
    props: surface,
    look: { backgroundColor: 'transparent', borderTopLeftRadius: '0px' },
  },
  // The inks of the frame are lifted until they read on its ground over any desktop.
  { name: 'sidebarTitle', props: text, look: { color: 'var(--ov-fg)' } },
  // The corner of the page nests in the corner of the window.
  { name: 'island', props: surface, look: { borderTopLeftRadius: '12px' } },
  { name: 'face1Label', props: text, look: { color: 'var(--ov-fg)' } },
  { name: 'face2Label', props: text, look: { color: 'var(--ov-fg)' } },
  { name: 'face1Icon', props: ['color'], look: { color: 'var(--ov-icon)' } },
  {
    name: 'statusBar',
    props: ['backgroundColor', 'color', 'fontSize', 'lineHeight'],
    sharedFill: true,
    look: { color: 'var(--ov-fg-muted)' },
  },
  { name: 'crumb1', props: text, look: { color: 'var(--ov-fg-muted)' } },
  { name: 'crumb3', props: text, look: { color: 'var(--ov-fg)' } },
  { name: 'chevron1', props: [], path: 'stroke' },
];

/** The text sizes and densities the frame is read under: default, text size 125 (every size scales), compact density. */
export const CONTEXTS = {
  default: { textScale: null, density: null },
  scale125: { textScale: '125', density: null },
  compact: { textScale: null, density: 'compact' },
};

/** The kit's nine theme ids, and the value of the mock's `data-theme` for each (the default palette is the absence of the attribute). */
export const THEME_MAP = {
  void: null,
  dark: 'dark',
  light: 'light',
  obsidian: 'obsidian',
  carbon: 'carbon',
  'solarized-dark': 'solarized-dark',
  'solarized-light': 'solarized-light',
  'high-contrast-dark': 'hc-dark',
  'high-contrast-light': 'hc-light',
};

/** The parts whose paint depends on the pointer and the keyboard. `mockFill` is the element the mock paints the fill on, when it is not the one that takes the focus; `compare` is what is held to the mock, the fill and the outline by default. */
export const STATE_TARGETS = [
  {
    name: 'tab',
    mock: '.tab-item > [role="tab"]',
    mockFill: '.tab-item',
    shell: `${tab} > [role="tab"]`,
    shellFill: tab,
    compare: ['outline'],
    // The one ring of the kit: as wide as the system's, in the theme's color as far as it is seen on every ground.
    ring: { width: 'var(--ov-focus-ring-width)', color: 'var(--ov-focus-ring)' },
  },
];
