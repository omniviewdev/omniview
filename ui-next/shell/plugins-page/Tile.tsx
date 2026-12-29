import { PluginIcon, type DataAttributes } from '@omniviewdev/kit';
import type { Tile as PluginTile } from './core/model';

// The tile of a plugin (ch16 S133: the identity tile of a row of the list and of the detail's header, the mock's `H.avatar` drawn as a square): the kit's `PluginIcon` over what the model says stands for the plugin. The plugin's own icon when it has one, drawn as it is;
// else its glyph in the hue its contribution names, over a tint of that hue (a plugin that names no hue has the neutral tile, in the muted text colour). What has happened to the plugin is a badge on the icon, never another icon in its place.
// One part for both places, so a plugin looks the same in the list and in the detail, and the glyph and the hue are the model's (`Tile`, the rail's own), so it looks the same in the rail. The tile is decoration, hidden from assistive technology:
// the name beside it says what the plugin is, and the state chip beside the name says what has happened to it. Props are closed, as the kit's are: `data-*` is the only pass-through, for the probes and the tests.

type TileProps = {
  /** What stands for the plugin, as the model says it. */
  readonly tile: PluginTile;
  /** The box in pixels: 24 in a row of the list, 28 in the detail's header. */
  readonly size: 24 | 28;
} & DataAttributes;

export function Tile({ tile, size, ...rest }: TileProps) {
  return (
    <PluginIcon
      {...rest}
      src={tile.image}
      fallback={tile.icon}
      brand={tile.brand}
      tone={tile.accent ?? 'neutral'}
      size={size}
      tint
      status={tile.status}
    />
  );
}
