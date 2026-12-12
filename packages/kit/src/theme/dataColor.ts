/**
 * The data palette: the seven hues that mark data (a folder, an avatar, a swatch). They are not the brand hues of a provider's tile
 * (`KindTileTone`) and not the roles of a state (`Status`, `Chip`). Each hue is a `data-*` role that every theme defines.
 * Each also has a tint role (`tint-blue`, `tint-green`, ...): the hue mixed over `bg-island` (24%; less in the two Solarized
 * themes, so that the foreground reads at 4.5:1 on every tint). A hue never carries a meaning alone; the name beside it does.
 */
export const DATA_COLORS = ['blue', 'green', 'amber', 'red', 'purple', 'cyan', 'gray'] as const;

export type DataColor = (typeof DATA_COLORS)[number];

/** Paint read by non-CSS renderers. Each category keeps its own theme override. */
export const DATA_COLOR_ROLES = {
  blue: '--ov-data-blue',
  green: '--ov-data-green',
  amber: '--ov-data-amber',
  red: '--ov-data-red',
  purple: '--ov-data-purple',
  cyan: '--ov-data-cyan',
  gray: '--ov-data-gray',
} as const satisfies { [Hue in DataColor]: `--ov-data-${Hue}` };
