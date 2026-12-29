import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import hidden from '../../shared/visuallyHidden.module.css';
import { Chip } from '../Chip';
import { ChipLead } from '../Chip/Chip';
import { GLYPHS } from '../Icon/glyphs';
import type { IconName } from '../Icon';
import { Art, isLocalSource } from '../KindTile/KindTile';
import { Link, type LinkTarget } from '../Link';
import { useResolvedVisual } from '../ResourceGlyph/ResourceGlyph';
import { tip } from '../TooltipHost';
import styles from './ResourceChip.module.css';

export type ResourceChipProps = {
  /** The name of what the chip stands for. It gives way in the middle when the room is short, and its end stays: the part that tells siblings apart. */
  readonly children: string;
  /** What the thing is, in words ("Document"): read by a screen reader before the name, and the start of the tip, so the kind is never the glyph alone. */
  readonly kind?: string | undefined;
  /** The glyph before the name, from the registry: the kind of the thing. It is the fallback of `type` and `visual`. */
  readonly icon?: IconName | undefined;
  /** The key of the type's visual in the window's store: the glyph a person chose for every thing of this type, as the lists draw it. It wins over `icon`. A visual's image is drawn in the glyph's 12 px box. */
  readonly type?: string | undefined;
  /** The key of this thing's own visual in the window's store. It wins over `type`. */
  readonly visual?: string | undefined;
  /**
   * Where the chip goes, in the host's words (a page of the plugin and its parameters, as a `Link` takes them). With it the chip is a link and needs a `LinkProvider` above it; without
   * it the chip is text, so a reference to something that has no page of its own goes nowhere and looks it.
   */
  readonly to?: LinkTarget | undefined;
  /** The name is an identifier or a path: the code face. */
  readonly mono?: boolean | undefined;
  /** How many trailing characters of the name stay whole when it is cut (`MiddleEllipsis`). */
  readonly tail?: number | undefined;
  /** Where a name longer than the room gives way: in the middle (default), so its end stays whole, which is right for an identifier; or at its end, for a phrase, whose end is not what tells it apart. */
  readonly cut?: 'end' | 'middle' | undefined;
  /** More than the kind and the name, in words ("Audience vault"). The tip always says the whole name: a tip that leaves it out gets it in front. */
  readonly tip?: string | undefined;
} & DataAttributes;

const isGlyph = (name: string): name is IconName => Object.hasOwn(GLYPHS, name);

/** Whether `whole` says `part`, in any case: a tip that says the name already needs no second one. */
const says = (whole: string, part: string): boolean =>
  whole.toLowerCase().includes(part.toLowerCase());

/**
 * A reference to a thing, as a small bordered chip: the glyph of its kind and its name. It is a `Chip` of the small size with a quiet edge, so it matches the chips around it. It is a link when it has somewhere to go (`to`), in the link colour and with the Tab stop, the address and the
 * modifier clicks of the `Link` it is made of, and its name is underlined while the pointer is on it; it is plain text otherwise. The name is cut in the middle, so a generated name keeps its end, and a link gives way to the line like
 * the chip does. The kind is words for a screen reader and the start of the tip, never the glyph alone; the link is named with the tip's words, so the tooltip does not describe it a second time. The glyph is the one a person chose for the type or the thing (`type`, `visual`), else `icon`. The chip is exactly a line of text high (the border is inside the line), so several of them sit in
 * one cell of a 24 px row. Props are closed: no `className`, no `style`; `data-*` passes through, to the chip.
 * @category Chips & badges
 * @icon link
 */
export function ResourceChip({
  children,
  kind,
  icon,
  type,
  visual,
  to,
  mono,
  tail,
  cut,
  tip: said,
  ...rest
}: ResourceChipProps) {
  const resolved = useResolvedVisual(visual, type);
  const glyph = resolved?.icon !== undefined && isGlyph(resolved.icon) ? resolved.icon : icon;
  const named = kind === undefined ? undefined : `${kind} ${children}`;
  const whole =
    said === undefined ? named : says(said, children) ? said : `${named ?? children} · ${said}`;
  const face = (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="resource-chip"
      data-ov-linked={to === undefined ? undefined : 'true'}
    >
      {kind === undefined ? null : <span className={hidden.root}>{`${kind} `}</span>}
      <ChipLead
        value={
          isLocalSource(resolved?.src) ? (
            <Art visual={resolved} fallback={glyph ?? 'box'} size={12} />
          ) : undefined
        }
      >
        <Chip
          size="small"
          tone="neutral"
          icon={glyph}
          mono={mono}
          cut={cut ?? 'middle'}
          tail={tail}
          tip={whole}
        >
          {children}
        </Chip>
      </ChipLead>
    </span>
  );
  if (to === undefined) {
    return face;
  }

  return (
    <Link {...dataAttributes(tip(whole))} label={whole} to={to}>
      {face}
    </Link>
  );
}
