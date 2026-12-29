import { fallbackOf, type VisualRef } from '../../shared/visualRef';
import { isIconName, type IconName } from '../Icon';
import { attributePaint, rolePaint } from '../Icon/Icon';
import iconStyles from '../Icon/Icon.module.css';
import { GLYPHS, STROKE } from '../Icon/glyphs';
import { isLocalSource, type TileVisual } from '../KindTile/KindTile';
import { chosenVisual, type VisualSource } from '../ResourceGlyph/ResourceGlyph';
import styles from './Editor.module.css';

// The glyph of a completion, as a node. The list of completions is the engine's, not React's, so a glyph is drawn the way `ResourceGlyph` and `Icon` draw it, with the same rules: the visual the window's source holds for the item's own key, else for its type's,
// else the glyph that is meant when there is none; a registered glyph as an svg in the colour of the text, a picture of the plugin's as an image, or as a mask in the colour of the text when the visual says it is monochrome.

const SVG = 'http://www.w3.org/2000/svg';

/** A glyph of the registry as an svg node: what `Icon` draws, 16 px, in the colour of the text it stands beside. */
export function iconNode(name: IconName): SVGSVGElement {
  const glyph = GLYPHS[name];
  const svg = document.createElementNS(SVG, 'svg');
  svg.setAttribute('class', iconStyles.root ?? '');
  svg.setAttribute('data-ov-glyph', name);
  svg.setAttribute('data-ov-size', '16');
  svg.setAttribute('viewBox', `0 0 ${String(glyph.box)} ${String(glyph.box)}`);
  svg.setAttribute('aria-hidden', 'true');
  for (const layer of glyph.layers) {
    const path = document.createElementNS(SVG, 'path');
    const attributes: ReadonlyArray<readonly [string, string | undefined]> = [
      ['d', layer.d],
      ['fill', layer.fill === undefined ? 'none' : attributePaint(layer.fill)],
      ['data-ov-fill', rolePaint(layer.fill)],
      ['stroke', attributePaint(layer.stroke)],
      ['data-ov-stroke', rolePaint(layer.stroke)],
      ['stroke-width', layer.stroke === undefined ? undefined : String(STROKE)],
      ['stroke-linecap', layer.cap],
      ['stroke-linejoin', layer.join],
    ];
    for (const [attribute, value] of attributes) {
      if (value !== undefined) {
        path.setAttribute(attribute, value);
      }
    }

    svg.append(path);
  }

  return svg;
}

/** What a visual draws: its picture when it names a path on the window's own origin (an image, or a mask when it is monochrome), else its registered glyph, else `fallback`. A picture that fails to load is the glyph from then on. */
function visualNode(visual: TileVisual | undefined, fallback: IconName): Node {
  const glyph =
    typeof visual?.icon === 'string' && isIconName(visual.icon) ? visual.icon : fallback;
  const src = visual?.src;
  if (!isLocalSource(src)) {
    return iconNode(glyph);
  }

  if (visual?.mode === 'mask') {
    const mask = document.createElement('span');
    mask.className = styles.mask ?? '';
    mask.style.maskImage = `url("${src}")`;
    // A mask cannot say that its image failed: an image of the same source, never drawn, does.
    const probe = new Image();
    probe.addEventListener('error', () => {
      mask.replaceWith(iconNode(glyph));
    });
    probe.crossOrigin = 'anonymous';
    probe.src = src;
    return mask;
  }

  const picture = document.createElement('img');
  picture.className = styles.picture ?? '';
  picture.alt = '';
  picture.draggable = false;
  picture.addEventListener('error', () => {
    picture.replaceWith(iconNode(glyph));
  });
  picture.src = src;
  return picture;
}

/** The node that draws the glyph a reference means in the window's visual source, in a square the height of the row of the list, which centres it. */
export function glyphNodeOf(source: VisualSource | undefined): (ref: VisualRef) => HTMLElement {
  return (ref) => {
    const visual =
      (ref.visual === undefined ? undefined : chosenVisual(source?.get(ref.visual))) ??
      (ref.type === undefined ? undefined : source?.get(ref.type));
    const slot = document.createElement('span');
    slot.className = styles.glyph ?? '';
    slot.append(visualNode(visual, fallbackOf(ref)));
    return slot;
  };
}
