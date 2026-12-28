import type { FacetVisual, IconName, KindTileTone } from '@omniviewdev/kit';
import type { Panel } from './core/body';
import { brandOfType } from './core/brands';
import type { Row } from './core/types';
import { entryOf } from './core/words';

// How a row and a panel LOOK: the glyph and the hue of a credential's tile, by its type or by what the row is, and the glyph of a panel. The words are `core/words.ts`; this is the one place that names a glyph.

export type Tile = {
  readonly icon: IconName;
  readonly tone: KindTileTone;
  /** The id of the brand mark that draws the tile where the kit has it (`BrandMark`): a type that is one brand's product. */ readonly brand?:
    | string
    | undefined;
};

/** The tile of each type the SDK defines. A type a plugin declares has the plain key. */
const TYPE_TILES: Readonly<Record<string, Tile>> = {
  'core.bearer/v1': { icon: 'key-round', tone: 'blue' },
  'core.basic/v1': { icon: 'lock', tone: 'purple' },
  'core.x509/v1': { icon: 'shield-check', tone: 'green' },
  'core.ssh-key/v1': { icon: 'square-terminal', tone: 'orange' },
  'core.ssh-cert/v1': { icon: 'square-terminal', tone: 'teal' },
  'core.oauth-token-set/v1': { icon: 'globe', tone: 'pink' },
  'core.opaque/v1': { icon: 'scroll-text', tone: 'neutral' },
  'core.aws-credentials/v1': { icon: 'cloud', tone: 'orange' },
};

const OTHER: Tile = { icon: 'key-round', tone: 'neutral' };

/** The tile of a type, by its id: the type's glyph in its hue, and the plain key for a type the SDK does not define. */
export const typeTileOf = (type: string): Tile => ({
  ...(entryOf(TYPE_TILES, type) ?? OTHER),
  brand: brandOfType(type),
});

/** What a picker's option or a facet draws for a tile: its glyph, in its hue. */
export const tileVisual = (tile: Tile): FacetVisual => ({
  icon: tile.icon,
  tone: tile.tone,
  ...(tile.brand === undefined ? {} : { brand: tile.brand }),
});

/** What a row that is not a credential is: a record nothing is known of, an entry with no credential, a plugin that could not be read. */
const FORM_TILES: Readonly<Record<Exclude<Row['form'], 'credential'>, Tile>> = {
  unreadable: { icon: 'triangle-alert', tone: 'red' },
  damaged: { icon: 'triangle-alert', tone: 'red' },
  missing: { icon: 'unplug', tone: 'orange' },
  record: { icon: 'file-cog', tone: 'red' },
  problem: { icon: 'triangle-alert', tone: 'orange' },
};

export function tileOf(row: Pick<Row, 'form' | 'type'>): Tile {
  return row.form === 'credential' ? typeTileOf(row.type) : FORM_TILES[row.form];
}

/** The glyph of a panel: the keychain's own states have their own, a store that only a person ends is a warning sign, and the rest follow what they are about. */
export function glyphOf(panel: Panel): IconName {
  switch (panel.id) {
    case 'store':
      return panel.reason === 'custody-locked'
        ? 'lock'
        : panel.recovery === 'build'
          ? 'shield'
          : panel.tone === 'error'
            ? 'triangle-alert'
            : 'unplug';
    case 'reset':
      return 'circle-check';
    case 'resetFailed':
      return 'triangle-alert';
    case 'waiting':
      return 'hourglass';
    case 'stopped':
      return 'pause';
    case 'unreachable':
    case 'unlisted':
      return 'unplug';
    case 'plugins':
      return 'puzzle';
    case 'empty':
      return 'key-round';
    case 'failed':
      return 'triangle-alert';
  }
}
