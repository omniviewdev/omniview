import { contrastRatio } from '../../tokens/contrast.ts';
import { tokenVar } from './tokenVar.ts';

/**
 * What a theme's planes and inks become on each ground: the frame (the window, its bars and its sidebar), the sheet (a page, a panel) and what floats.
 * A theme names its colours; the levels of text on the frame, the quiet fills, the separator and the states follow from them here, so that no theme, no
 * part and no material asks for them one by one.
 */
type GroundColor =
  | 'bg-window'
  | 'bg-island'
  | 'bg-popup'
  | 'bg-inline'
  | 'fg'
  | 'fg-muted'
  | 'fg-secondary'
  | 'fg-disabled'
  | 'icon-disabled'
  | 'fg-over-accent'
  | 'accent'
  | 'link'
  | 'success-fg'
  | 'warning-fg'
  | 'error-fg'
  | 'icon'
  | 'border-subtle'
  | 'border-control'
  | 'hover-toolbar'
  | 'selection-active'
  | 'selection-inactive'
  | 'focus-ring'
  | ToneFill;
type ToneInk = 'link' | 'success-fg' | 'warning-fg' | 'error-fg';
type ToneFill = 'info-bg' | 'success-bg' | 'warning-bg' | 'error-bg';

export type GroundTheme = {
  readonly scheme: string;
  readonly contrast?: 'normal' | 'high' | undefined;
  readonly colors: Readonly<Record<GroundColor, string>>;
};

/**
 * What the system's regular glass makes of eleven desktops, read from real windows on macOS 27 while the system's own setting for its glass is at the clearest: at any other the desktop is further away. Of
 * each desktop the harder reading of two, in front and behind another app. The inks of the frame are read over the worst of them; the whole reading, at three settings of the system, is in
 * `glass.fixture.json`.
 */
const DESKTOPS = {
  dark: [
    '#141414',
    '#7A7A7A',
    '#939393',
    '#FF0C0C',
    '#00CE00',
    '#1819FF',
    '#A1A100',
    '#00BEBE',
    '#FF07FF',
    '#E07C00',
    '#BA868F',
  ],
  light: [
    '#666666',
    '#ABABAB',
    '#ECECEC',
    '#FF4343',
    '#00FF00',
    '#5A5BFF',
    '#FF38FF',
    '#42A2F8',
    '#ED5555',
    '#499549',
    '#6262D5',
  ],
} as const;
/** How much of its light the color of a dark frame loses, in percent, where the window is as clear as it gets: smoked glass shows more of the desktop under the same words than a gray veil. */
const SMOKED = 80;
/** The slider clears the glass sooner than evenly, and a dark frame sooner than a light one, which shows more of the same desktop: one value feels alike in both, and the default shows a good part of what the end does. */
const CLEARS = { dark: 0.6, light: 0.8 } as const;

/** How glassy a window is where nobody has chosen: 0 is solid, 100 as clear as the theme's words allow. */
export const DEFAULT_TRANSPARENCY = 60;
const QUIET = { dark: 7, light: 5 } as const;
const GROUP = { dark: 5, light: 3 } as const;
const SELECTED = { dark: 13, light: 8 } as const;
const SELECTED_HIGH = 25;
const ALTERNATE = { dark: 5, light: 4 } as const;
const SEPARATOR = 10;
const RAISED = 23;
/** What floats stands off the groups of a dark page by a step of its own; on a light page it is as light as the page, and its shadow parts them. */
const FLOATS = 5;
const SCRIM = { dark: 36, light: 20 } as const;
const READABLE = 4.5;
/** The first text of the frame, over any desktop, and every other one: a real window is a little lighter or darker than the recorded materials. */
const CLEAR = 7;
const GLASSY = 4.8;
const MARK = 3;
/** What the rounding of one painted layer to whole bytes can take from a ratio. */
const ROUNDED = 0.1;
/** The share of a quiet fill on what is chosen in full. */
const QUIET_CHOSEN = 16;
/** A disabled word is told from the others and still made out: as strong as the system's own on every ground. */
const DISABLED = 2.4;
/** The most of a tone's fill, in percent, that gives way to the page for its words. */
const GIVES_WAY = 60;
/** A card on a group. */
const CARD = { dark: 12, light: 8 } as const;

const channels = (hex: string): readonly number[] =>
  [1, 3, 5].map((at) => Number.parseInt(hex.slice(at, at + 2), 16));
const byte = (value: number): string =>
  Math.round(value).toString(16).padStart(2, '0').toUpperCase();
const alphaOf = (hex: string): number =>
  hex.length === 9 ? Number.parseInt(hex.slice(7), 16) / 255 : 1;

/** `share` percent of a colour over another, as it is painted. */
function over(top: string, under: string, share: number): string {
  const behind = channels(under);
  const part = (share / 100) * alphaOf(top);
  return `#${channels(top)
    .map((value, at) => byte(value * part + (behind[at] ?? 0) * (1 - part)))
    .join('')}`;
}

const veil = (hex: string, share: number): string => `${hex.slice(0, 7)}${byte(share * 2.55)}`;

/** How light a color is, on a scale on which the contrast of two is the one divided by the other: a slider asks this often, and a ground is then read once. */
const lightOf = (hex: string): number => contrastRatio(hex, '#000000');
const ratioOf = (one: number, other: number): number => (one > other ? one / other : other / one);

/** The least of `pole` that makes `ink` read on every ground. */
function lift(ink: string, pole: string, grounds: readonly string[], least: number): string {
  const lights = grounds.map(lightOf);
  const reads = (color: string) => {
    const own = lightOf(color);
    return lights.every((ground) => ratioOf(own, ground) >= least);
  };
  for (let share = 0; share < 100; share++) {
    const color = over(pole, ink, share);
    if (reads(color)) {
      return color;
    }
  }

  return pole;
}

/** The inks that what is chosen gives a color of its own: every other word has the full ink there. */
export const ROW_INKS = ['link', 'icon', 'success-fg', 'warning-fg', 'error-fg'] as const;

/** What a word of the frame can stand on over one ground of it: the ground, a group there and a control's quiet fill. */
const placesOn = (ground: string, pole: string, mode: 'dark' | 'light'): readonly string[] => [
  ground,
  over(pole, ground, GROUP[mode]),
  over(pole, ground, QUIET[mode]),
];

const tinted = (glass: string, mode: 'dark' | 'light', share: number): readonly string[] =>
  DESKTOPS[mode].map((desktop) => over(glass, desktop, share));

/** The least of the glass's color over the material, in percent, at which its words still read over every desktop: below it not even white, or black, would. */
function clearest(glass: string, pole: string, mode: 'dark' | 'light'): number {
  const light = lightOf(pole);
  const reads = (share: number) =>
    DESKTOPS[mode].every((desktop) => {
      const ground = over(glass, desktop, share);
      return [over(pole, ground, SELECTED[mode]), ...placesOn(ground, pole, mode)].every(
        (place) => ratioOf(light, lightOf(place)) >= GLASSY,
      );
    });
  return Array.from({ length: 100 }, (_, share) => share).find(reads) ?? 100;
}

/** Whether a veil of a color, by its share in percent, is seen on every ground. */
const seenFrom = (color: string, grounds: readonly string[], least: number) => {
  const lights = grounds.map(lightOf);
  return (share: number): boolean =>
    grounds.every(
      (ground, at) => ratioOf(lightOf(over(color, ground, share)), lights[at] ?? 1) >= least,
    );
};

/** The custom properties of a theme's grounds, by name without the prefix; a name that starts with `--_` is the generated stylesheet's own. */
export function groundProperties(
  theme: GroundTheme,
  {
    solid = false,
    transparency = DEFAULT_TRANSPARENCY,
  }: {
    /** The theme asks for no material behind it. */
    readonly solid?: boolean;
    /** How much of the desktop shows through the frame, from 0 (none) to 100 (as much as its words allow). */
    readonly transparency?: number;
  } = {},
): ReadonlyArray<readonly [string, string]> {
  const { colors } = theme;
  const mode = theme.scheme === 'light' ? 'light' : 'dark';
  const high = theme.contrast === 'high';
  const pole = mode === 'dark' ? '#FFFFFF' : '#000000';
  const frame = colors['bg-window'].slice(0, 7);
  const sheet = over(colors['bg-island'], frame, 100);
  const quiet = high ? colors['bg-inline'] : veil(pole, QUIET[mode]);
  // In high contrast what is chosen has to be seen without the keyboard being there: a gray at 2 : 1, beside its line.
  const chosen = high ? over(pole, frame, SELECTED_HIGH) : veil(pole, SELECTED[mode]);

  const opaque = high || solid;
  const part = (Math.max(0, Math.min(100, transparency)) / 100) ** CLEARS[mode];
  const smoked = (share: number) =>
    mode === 'dark' ? over('#000000', frame, SMOKED * share) : frame;
  const glass = smoked(part);
  const tint = opaque ? 100 : Math.round(100 - part * (100 - clearest(smoked(1), pole, mode)));
  const grounds = opaque ? [frame] : [frame, ...tinted(glass, mode, tint)];
  const chosenRows = grounds.map((ground) => over(chosen, ground, 100));
  const rows = [...grounds, ...chosenRows];
  const onFrame = (ink: string, least: number, at = grounds) =>
    high ? ink : lift(over(ink, frame, 100), pole, at, least);

  // What is chosen has the accent, darkened until its text reads.
  const selection = high
    ? colors['selection-active']
    : lift(over(colors.accent, sheet, 100), '#000000', [colors['fg-over-accent']], READABLE);
  const inks = [colors['fg-over-accent'], colors.fg];
  const [first = colors.fg, second = colors.fg] = inks;
  const onSelection =
    contrastRatio(first, selection) >= contrastRatio(second, selection) ? first : second;

  // The least of that ink that is seen on it as a line.
  const edgeShare = Array.from({ length: 100 }, (_, share) => share).find(
    (share) => contrastRatio(over(onSelection, selection, share), selection) >= MARK,
  );

  let raised = mode === 'dark' ? over(pole, sheet, high ? 0 : RAISED) : '#FFFFFF';
  for (let share = RAISED; share > 0 && !high && contrastRatio(colors.fg, raised) < READABLE;) {
    share--;
    raised = over(pole, sheet, share);
  }

  // What lies under a row, the band of every second one and the pointer's, is as strong as the text on it allows; a text that does not read on the sheet itself does not count.
  const texts = [
    colors.fg,
    colors['fg-muted'],
    colors.link,
    colors['success-fg'],
    colors['warning-fg'],
    colors['error-fg'],
  ].filter((ink) => contrastRatio(ink, sheet) >= READABLE);
  const popup = over(colors['bg-popup'], frame, 100);
  const raisedFloat = Array.from({ length: FLOATS }, (_, step) => over(pole, popup, FLOATS - step));
  const reads = (ground: string) => texts.every((ink) => contrastRatio(ink, ground) >= READABLE);
  const float = high ? popup : mode === 'light' ? sheet : (raisedFloat.find(reads) ?? popup);

  const under = (fill: string, share: number): number => {
    let most = share;
    while (
      most > 0 &&
      texts.some((ink) => contrastRatio(ink, over(fill.slice(0, 7), sheet, most)) < READABLE)
    ) {
      most--;
    }

    return most;
  };

  const band = high ? 0 : under(pole, ALTERNATE[mode]);
  const wanted = colors['hover-toolbar'];
  const hover = high ? wanted : veil(wanted, under(wanted, Math.round(alphaOf(wanted) * 100)));

  const group = (ground: string) => (high ? ground : over(pole, ground, GROUP[mode]));
  // The ring stands off every ground that a control can lie on; where it may, it is as light as that allows.
  const onGrounds = grounds.flatMap((ground) => placesOn(ground, pole, mode));
  const under3 = [sheet, group(sheet), float, group(float), ...onGrounds];
  let ring = colors['focus-ring'];
  if (!high) {
    ring = lift(ring.slice(0, 7), pole, under3, MARK + ROUNDED);
    const solidRing = ring;
    const shares = Array.from({ length: 50 }, (_, step) => 50 + step);
    const least = shares.find(seenFrom(solidRing, under3, MARK + ROUNDED));
    ring = least === undefined ? solidRing : veil(solidRing, least);
  }

  // The accent under words is seen on the page and its groups as far as the words still read. A theme's own that is seen stays as it is.
  const seenOn = (color: string, grounds: readonly string[]) =>
    grounds.every((ground) => contrastRatio(color, ground) >= MARK);
  const page = [sheet, group(sheet)];
  const lighter = Array.from({ length: 101 }, (_, share) => over(pole, colors.accent, share));
  const bearing = lighter.filter(
    (color) => contrastRatio(colors['fg-over-accent'], color) >= READABLE,
  );
  const accentFill =
    high || seenOn(colors.accent, page)
      ? colors.accent
      : (bearing.find((color) => seenOn(color, page)) ?? bearing.at(-1) ?? colors.accent);
  // As a mark (a tick, a line under a tab, a bar) it goes further: its sign has to be seen on it and not read.
  const markOn = (color: string, grounds: readonly string[]) =>
    high || seenOn(color, grounds)
      ? color
      : (lighter.find(
          (one) => seenOn(one, grounds) && contrastRatio(colors['fg-over-accent'], one) >= MARK,
        ) ?? color);
  const accent = markOn(accentFill, page);
  const floatAccent = markOn(accent, [float, group(float)]);

  // A quiet ink of the frame is also read on a group there and on a control's fill, over every desktop.
  const inFrame = (ink: string) =>
    high
      ? ink
      : lift(
          lift(over(ink, frame, 100), pole, onGrounds, GLASSY),
          pole,
          [over(quiet, over(pole, frame, GROUP[mode]), 100)],
          READABLE + ROUNDED,
        );
  // On what is chosen a tone and an icon have an ink of their own, so that they keep their color everywhere else.
  const inRow = (ink: string) => lift(inFrame(ink), pole, chosenRows, high ? CLEAR : GLASSY);

  // On the sheet and on what floats a quiet ink is also read on a control's fill in a group.
  const readOn = (ground: string) => (ink: string) =>
    high
      ? ink
      : lift(
          over(ink, ground, 100),
          pole,
          [ground, group(ground), over(quiet, group(ground), 100)],
          READABLE,
        );
  const onSheet = readOn(sheet);
  const onFloat = readOn(float);

  const cards = Array.from({ length: CARD[mode] }, (_, step) =>
    over(pole, sheet, CARD[mode] - step),
  );
  const card = high ? sheet : (cards.find(reads) ?? sheet);
  const cardMuted = high
    ? colors['fg-muted']
    : lift(over(colors['fg-muted'], card, 100), pole, [card, over(quiet, card, 100)], READABLE);

  // The words of a tone read on its own fill, in the ink that they have on each ground: the fill gives way to the page. Where most of it would go, as in high contrast, it stays and the ink moves.
  const toneOf = (ink: ToneInk, fill: ToneFill): readonly [ink: string, fill: string] => {
    const own = colors[ink];
    const words = [own, onSheet(own), onFloat(own), inFrame(own)];
    const least = high ? CLEAR : READABLE;
    for (let share = 0; share <= GIVES_WAY; share++) {
      const step = over(sheet, colors[fill], share);
      if (words.every((word) => contrastRatio(word, step) >= least)) {
        return [own, step];
      }
    }

    return [lift(own, pole, [over(colors[fill], sheet, 100)], least), colors[fill]];
  };
  const [link, linkFill] = toneOf('link', 'info-bg');
  const [success, successFill] = toneOf('success-fg', 'success-bg');
  const [warning, warningFill] = toneOf('warning-fg', 'warning-bg');
  const [error, errorFill] = toneOf('error-fg', 'error-bg');

  // One veil for every ground, so that no part asks what it stands on.
  const resting = [...grounds, sheet, group(sheet), float, group(float), card];
  const dimmed = [
    ...new Set([...resting, ...resting.map((ground) => over(quiet, ground, 100)), ...onGrounds]),
  ];
  const least = Array.from({ length: 100 }, (_, share) => share).find(
    seenFrom(pole, dimmed, DISABLED),
  );
  const disabled = (ink: string) => (high ? ink : veil(pole, least ?? 100));

  return [
    ['accent', accent],
    ['accent-fill', accentFill],
    ['fg-disabled', disabled(colors['fg-disabled'])],
    ['icon-disabled', disabled(colors['icon-disabled'])],
    ['graph-selected', high ? colors.accent : accent],
    ['fill', sheet],
    ['fill-quiet', quiet],
    ['fill-raised', raised],
    ['fg-faint', colors['fg-secondary']],
    ['link', onSheet(link)],
    ['link-text', tokenVar('--ov-link')],
    ['info-bg', linkFill],
    ['success-bg', successFill],
    ['warning-bg', warningFill],
    ['error-bg', errorFill],
    ['row-alternate', 'var(--_band)'],
    ['hover', hover],
    ['selection', selection],
    ['selection-fg', onSelection],
    ['selection-quiet', chosen],
    ['chosen-fill', 'transparent'],
    ['tile-edge', 'transparent'],
    ['--_chosen-edge', veil(onSelection, edgeShare ?? 100)],
    // A quiet fill on it goes away from its ink, so that a key's cap reads there.
    [
      '--_chosen-quiet',
      veil(
        contrastRatio(onSelection, '#000000') > contrastRatio(onSelection, '#FFFFFF')
          ? '#000000'
          : '#FFFFFF',
        QUIET_CHOSEN,
      ),
    ],
    ['icon-mark', '#FFFFFF'],
    ['border-subtle', high ? colors['border-subtle'] : veil(pole, SEPARATOR)],
    ['edge', high ? colors['border-control'] : 'transparent'],
    ['focus-ring', ring],
    // What a part draws otherwise by the scheme or in high contrast, as values, so that no part asks which theme there is.
    ['--_on-dark', mode === 'dark' ? 'block' : 'none'],
    ['--_on-light', mode === 'light' ? 'block' : 'none'],
    [
      '--_band-lines',
      high
        ? `linear-gradient(${tokenVar('--ov-edge')} 1px, transparent 1px calc(100% - 1px), ${tokenVar('--ov-edge')} calc(100% - 1px))`
        : 'none',
    ],
    ['--_line-quiet', high ? '1' : '0.72'],
    ['--_rail', high ? 'transparent' : tokenVar('--ov-progress-track')],
    ['--_rail-edge', high ? tokenVar('--ov-progress-track') : 'transparent'],
    ['scrim', veil('#000000', SCRIM[mode])],
    ['focus-ring-width', high ? '2px' : '3px'],
    ['--_frame', frame],
    ['--_frame-ground', 'var(--_frame)'],
    ['--_frame-tinted', opaque ? frame : veil(glass, tint)],
    ['--_backdrop', 'var(--_frame)'],
    ['--_frame-group', high ? frame : veil(pole, GROUP[mode])],
    ['--_frame-fg', 'var(--_frame-fg-full)'],
    ['--_frame-fg-full', onFrame(onFrame(colors.fg, GLASSY, [...rows, ...onGrounds]), CLEAR)],
    ['--_full', 'var(--_sheet-fg)'],
    ['--_frame-fg-muted', inFrame(colors['fg-muted'])],
    ['--_frame-link', inFrame(link)],
    ['--_frame-fg-faint', onFrame(colors['fg-secondary'], MARK)],
    ['--_frame-icon', inFrame(colors.icon)],
    ['--_frame-success-fg', inFrame(success)],
    ['--_frame-warning-fg', inFrame(warning)],
    ['--_frame-error-fg', inFrame(error)],
    ['--_frame-row-link', inRow(link)],
    ['--_frame-row-icon', inRow(colors.icon)],
    ['--_frame-row-success-fg', inRow(success)],
    ['--_frame-row-warning-fg', inRow(warning)],
    ['--_frame-row-error-fg', inRow(error)],
    ...ROW_INKS.map((ink) => [`--_row-${ink}`, `var(--_sheet-${ink})`] as const),
    ['--_sheet', sheet],
    ['--_card', card],
    ['--_card-fg-muted', cardMuted],
    ['--_sheet-group', group(sheet)],
    ['--_band', band === 0 ? 'transparent' : veil(pole, band)],
    ['--_sheet-fg', colors.fg],
    ['--_sheet-fg-muted', onSheet(colors['fg-muted'])],
    ['--_sheet-link', onSheet(link)],
    ['--_sheet-fg-faint', colors['fg-secondary']],
    ['--_sheet-icon', colors.icon],
    ['--_sheet-success-fg', onSheet(success)],
    ['--_sheet-warning-fg', onSheet(warning)],
    ['--_sheet-error-fg', onSheet(error)],
    ['--_float', float],
    ['--_float-accent', floatAccent],
    ['--_float-fg', colors.fg],
    ['--_float-fg-muted', onFloat(colors['fg-muted'])],
    ['--_float-link', onFloat(link)],
    ['--_float-fg-faint', colors['fg-secondary']],
    ['--_float-icon', colors.icon],
    ['--_float-success-fg', onFloat(success)],
    ['--_float-warning-fg', onFloat(warning)],
    ['--_float-error-fg', onFloat(error)],
    ['--_float-group', group(float)],
    ['--_group', 'var(--_sheet-group)'],
  ];
}

/** The names that `groundProperties` gives a value of its own instead of the palette's literal. */
export const GROUND_ROLES: ReadonlySet<string> = new Set([
  'accent',
  'fg-disabled',
  'icon-disabled',
  'border-subtle',
  'focus-ring',
  'graph-selected',
  'link',
  'info-bg',
  'success-bg',
  'warning-bg',
  'error-bg',
]);
