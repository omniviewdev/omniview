import { GLYPHS, type GlyphPaint, type IconName } from '../Icon/glyphs';

/** The paint a presentation attribute carries: ink is the text colour of the context, a literal is part of the artwork; a role is the stylesheet's. */
function attributePaint(paint: GlyphPaint | undefined): string | undefined {
  if (paint === undefined) {
    return undefined;
  }

  return paint === 'ink' ? 'currentColor' : paint.startsWith('#') ? paint : undefined;
}

/** The role a stylesheet rule resolves to a theme token. */
function rolePaint(paint: GlyphPaint | undefined): string | undefined {
  return paint === undefined || paint === 'ink' || paint.startsWith('#') ? undefined : paint;
}

/**
 * A glyph of the registry drawn straight into an svg scene, centred on the origin and `size` units across: a scaled group of its paths, with no nested svg and no `use` (a graph draws hundreds, and a nested viewport costs
 * a clip and a layer each). Kit-internal: the glyph's ink is the `color` of whatever holds it.
 */
export function GlyphPaths({ name, size }: { readonly name: IconName; readonly size: number }) {
  const glyph = GLYPHS[name];
  const scale = size / glyph.box;
  return (
    <g transform={`translate(${String(-size / 2)} ${String(-size / 2)}) scale(${String(scale)})`}>
      {glyph.layers.map((layer, index) => (
        <path
          key={index}
          d={layer.d}
          fill={layer.fill === undefined ? 'none' : attributePaint(layer.fill)}
          data-ov-fill={rolePaint(layer.fill)}
          stroke={attributePaint(layer.stroke)}
          data-ov-stroke={rolePaint(layer.stroke)}
          strokeWidth={layer.width}
          strokeLinecap={layer.cap}
          strokeLinejoin={layer.join}
          fillRule={layer.evenodd === true ? 'evenodd' : undefined}
        />
      ))}
    </g>
  );
}
