import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Icon, type IconName } from '../Icon';
import { Link, type LinkTarget } from '../Link';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { tip } from '../TooltipHost';
import styles from './ResourceChip.module.css';

export type ResourceChipProps = {
  /** The name of what the chip stands for. It gives way in the middle when the room is short, and its end stays: the part that tells siblings apart. */
  readonly children: string;
  /** The glyph before the name, from the registry: the kind of the thing. */
  readonly icon?: IconName | undefined;
  /**
   * Where the chip goes, in the host's words (a page of the plugin and its parameters, as a `Link` takes them). With it the chip is a link and needs a `LinkProvider` above it; without
   * it the chip is text, so a reference to something that has no page of its own goes nowhere and looks it.
   */
  readonly to?: LinkTarget | undefined;
  /** The name is an identifier or a path: the code face. */
  readonly mono?: boolean | undefined;
  /** How many trailing characters of the name stay whole when it is cut (`MiddleEllipsis`). */
  readonly tail?: number | undefined;
} & DataAttributes;

/**
 * A reference to a thing, as a small bordered chip: the glyph of its kind and its name. It is a link when it has somewhere to go (`to`), in the link colour and with the Tab stop, the address and the
 * modifier clicks of the `Link` it is made of; it is plain text otherwise. The name is cut in the middle, so a generated name keeps its end. The chip is exactly a line of text high (the border is
 * inside the line), so several of them sit in one cell of a 24 px row. Give it a tip with `tip()` for what the glyph stands for: the tooltip host reads the nearest element that carries one, so the tip is
 * on the chip, on its name and, for a link, on the link (a focused link has no hover). Props are closed: no `className`, no `style`; `data-*` passes through, to the chip.
 */
export function ResourceChip({ children, icon, to, mono, tail, ...rest }: ResourceChipProps) {
  const own = dataAttributes(rest)['data-ov-tip'];
  const said = tip(typeof own === 'string' ? own : undefined);
  const face = (
    <span
      {...dataAttributes(rest)}
      className={styles.root}
      data-ov-part="resource-chip"
      data-ov-linked={to === undefined ? undefined : 'true'}
      data-ov-mono={mono === true ? 'true' : undefined}
      data-ov-clip=""
    >
      {icon === undefined ? null : <Icon name={icon} size={12} />}
      <MiddleEllipsis {...dataAttributes(said)} tail={tail}>
        {children}
      </MiddleEllipsis>
    </span>
  );
  if (to === undefined) {
    return face;
  }

  return (
    <Link {...dataAttributes(said)} to={to}>
      {face}
    </Link>
  );
}
