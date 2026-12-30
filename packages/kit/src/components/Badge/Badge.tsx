import { useId } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { SEVERITY_PRESENTATION } from '../../signals/severity';
import type { Severity } from '../../signals/vocabulary';
import type { ChipTone } from '../Chip';
import { Icon, type IconName } from '../Icon';
import { refinementInk, statusRoleOf, type StatusRefinement } from '../Status/refinement';
import type { StatusRole } from '../Status/roles';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import { tip as tipAttributes } from '../TooltipHost';
import styles from './Badge.module.css';

export type BadgeProps = {
  /**
   * What it means, in a few words (`Recorded by name only`, `Not observed`): the accessible name of the badge and the first line of its tip. It is never drawn, and a badge needs one: a glyph that has no
   * name tells no one anything. A count is read after it (`Shown: 3`, `Shown: 250 or more`). With a `severity` it says what the level is of, and the name is the level's word before it (`findings` is `Fatal findings`).
   */
  readonly label: string;
  /** One sentence more, the explanation the page does not carry: the second line of the tip and the description a screen reader reads after the name. A tip is a name: a surface that follows that rule uses `description` instead. */
  readonly detail?: string | undefined;
  /** One sentence for assistive technology only: read after the name, never drawn and never in the tip, which is then the name alone (a tip is a name). Given with `detail`, both are read. */
  readonly description?: string | undefined;
  /** A number after the glyph, in the plain text colour. Zero is a value. */
  readonly count?: number | undefined;
  /** The count is a lower bound, as when a list was cut: a plus follows it (`250+`) and the name says `or more`. Needs a count. */
  readonly atLeast?: boolean | undefined;
  /** The glyph pulses: what the badge stands for is live. It is stilled under reduced motion, and the tip and the name say it. */
  readonly pulse?: boolean | undefined;
  /** The glyph turns: work is under way (a read, a start). Stilled under reduced motion, and the name says it. Use it with `loader-circle`. */
  readonly spin?: boolean | undefined;
  /** The badge is a Tab stop, so that a keyboard shows its tip: the default, for a badge that stands alone. Pass `false` inside a row whose own name and tip say what the badge says, so that a list of rows is not a list of Tab stops. */
  readonly focusable?: boolean | undefined;
} & DataAttributes &
  (
    | {
        readonly status?: undefined;
        readonly severity?: undefined;
        /** A tone draws the chip's edge and fill. Without one the glyph is bare and muted. */
        readonly tone?: ChipTone | undefined;
        /** A 12 px glyph from the registry, in the icon role (the text colour of its tone). */
        readonly icon?: IconName | undefined;
        /** A tilde in place of an icon for a time known only as a range. The name and tip say what the range is. */
        readonly range?: boolean | undefined;
      }
    | {
        /** A 12 px status glyph on its role's tint. A refinement changes the ink, not the glyph. */
        readonly status: StatusRole | StatusRefinement;
        readonly severity?: undefined;
        readonly tone?: undefined;
        readonly icon?: undefined;
        readonly range?: false | undefined;
      }
    | {
        /**
         * A step of the severity scale, drawn as the scale draws it everywhere: its own 12 px glyph, tint and ink (`SEVERITY_PRESENTATION`), trace the quietest with no container up to fatal, solid. The name says the level's word
         * first, so the glyph and the tint are never the only cue.
         */
        readonly severity: Severity;
        readonly status?: undefined;
        readonly tone?: undefined;
        readonly icon?: undefined;
        readonly range?: false | undefined;
      }
  );

/** What a screen reader hears of a badge, and what the tip leads with. */
export function badgeName(label: string, count: number | undefined, atLeast: boolean): string {
  if (count === undefined) {
    return label;
  }

  return `${label}: ${String(count)}${atLeast ? ' or more' : ''}`;
}

/**
 * A mark with a name and no text: a glyph, a number, or both (`Not observed`, `250+`), for what the page used to say in a sentence. It is one image named by `label` (and described by `detail`), and the window's tooltip shows
 * both, on hover and, while the badge is a Tab stop, on keyboard focus. It draws no word of its own: the words are the name and the tip, which is why a badge never stands for a fact that is not also in the name. A tone gives it
 * the edge and fill of a chip. A status uses its role's glyph and tint instead. Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Chips & badges
 * @icon dot
 */
export function Badge(input: BadgeProps) {
  return renderBadge(input, useId());
}

/** Render the same closed badge from a compound part's typed configuration. */
export function BadgeFromSpec({ badge }: { readonly badge: BadgeProps }) {
  return renderBadge(badge, useId());
}

function renderBadge(
  {
    label,
    detail,
    description,
    icon,
    status,
    severity,
    range = false,
    count,
    atLeast = false,
    tone,
    pulse,
    spin,
    focusable = true,
    ...rest
  }: BadgeProps,
  descriptionId: string,
) {
  const role = statusRoleOf(status);
  const level = severity === undefined ? undefined : SEVERITY_PRESENTATION[severity];
  const glyph = level?.glyph ?? icon;
  if (label.trim() === '') {
    throw new TypeError('Badge needs a label: a glyph with no name tells no one anything');
  }

  if (
    icon === undefined &&
    role === undefined &&
    level === undefined &&
    count === undefined &&
    !range
  ) {
    throw new TypeError('Badge needs a glyph or a count: a badge that draws nothing is no badge');
  }

  if (
    (range && icon !== undefined) ||
    (role !== undefined && (range || icon !== undefined)) ||
    (level !== undefined && (role !== undefined || range || icon !== undefined))
  ) {
    throw new TypeError(
      'Badge has one glyph: use either an icon, a range mark, a status or a severity',
    );
  }

  if (level !== undefined && tone !== undefined) {
    throw new TypeError('Badge has one tone: a severity draws its own');
  }

  const name = badgeName(level === undefined ? label : `${level.word} ${label}`, count, atLeast);
  const explanation = detail?.trim() ?? '';
  const described = [explanation, description?.trim() ?? '']
    .filter((sentence) => sentence !== '')
    .join(' ');
  return (
    <>
      <span
        {...dataAttributes(rest)}
        {...dataAttributes(tipAttributes(explanation === '' ? name : `${name}\n${explanation}`))}
        className={statusPaintClass(styles.root, role, true)}
        data-ov-role={role}
        style={{
          '--_status-refinement': refinementInk(
            role,
            typeof status === 'string' ? undefined : status,
          ),
        }}
        role="img"
        aria-label={name}
        aria-describedby={described === '' ? undefined : descriptionId}
        tabIndex={focusable ? 0 : undefined}
        data-ov-tip-target={focusable ? '' : undefined}
        data-ov-part="badge"
        data-ov-tone={tone}
        data-ov-severity={severity}
        data-ov-pulse={pulse === true ? 'true' : undefined}
        data-ov-spin={spin === true ? 'true' : undefined}
      >
        {range ? (
          <span className={styles.range} aria-hidden="true" data-ov-part="range">
            ~
          </span>
        ) : role !== undefined ? (
          <StatusGlyph role={role} size={12} motion={spin ? 'spin' : 'still'} />
        ) : glyph !== undefined ? (
          <Icon name={glyph} size={12} motion={spin ? 'spin' : undefined} />
        ) : null}
        {count === undefined ? null : (
          <b>
            {count}
            {atLeast ? '+' : ''}
          </b>
        )}
      </span>
      {described === '' ? null : (
        <span id={descriptionId} hidden>
          {described}
        </span>
      )}
    </>
  );
}
