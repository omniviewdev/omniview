import { useRef, type KeyboardEvent, type ReactElement } from 'react';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { fallbackOf, type VisualRef } from '../../shared/visualRef';
import { Icon } from '../Icon';
import type { IdentityMark } from '../IdentityCell';
import { MiddleEllipsis } from '../MiddleEllipsis';
import { ResourceGlyph } from '../ResourceGlyph';
import type { StatusRefinement } from '../Status/refinement';
import { refinementInk } from '../Status/refinement';
import { hasStatusGlyph, type StatusRole } from '../Status/roles';
import { StatusGlyph, statusPaintClass } from '../Status/StatusGlyph';
import { countText } from '../Count/Count';
import { Toggle } from '../Toggle';
import { tip } from '../TooltipHost';
import styles from './NavList.module.css';

export type NavListItem = {
  /** Names the entry to the caller: `onSelect` reports it. Unique in the list. */
  readonly id: string;
  /** The entry in one line, cut in the middle when it is long: its end tells siblings apart. */
  readonly label: string;
  /** A muted second line, clipped on its own ("→ api"). */
  readonly detail?: string | undefined;
  /** The glyph of the thing the entry stands for, as the window's visual store has it (`VisualRef`), with the registry glyph to draw until it has one. Absent: no glyph. */
  readonly visual?: VisualRef | undefined;
  /** The entry's state, a glyph at its end: the glyph is the role's (the clock for `queued`: work that waits to start), the label is its word, which is read and is the glyph's tip. */
  readonly status?:
    | {
        readonly role: StatusRole;
        readonly label: string;
        readonly queued?: boolean | undefined;
        readonly refinement?: StatusRefinement | undefined;
      }
    | undefined;
  /** Glyphs after the label that say something about the entry (pinned, repeating), named by their labels. Two at most are drawn. */
  readonly marks?: readonly IdentityMark[] | undefined;
  /** How many the entry holds, muted at its end. Zero is a count. */
  readonly count?: number | undefined;
  /** A switch beside the entry that turns the thing it stands for on or off, apart from choosing it: a Tab stop of its own. Entries without one keep its room, so the counts of a list stand in one column. */
  readonly toggle?:
    | {
        readonly checked: boolean;
        /** What it turns on: the switch's name. */
        readonly label: string;
        readonly onCheckedChange: (checked: boolean) => void;
        readonly disabledReason?: string | undefined;
      }
    | undefined;
};

export type NavListGroup = {
  /** Names the group to the caller. Unique in the list. */
  readonly id: string;
  /** The heading of the group, muted. A group without one is a lead entry, with no heading over it. */
  readonly label?: string | undefined;
  /** `sequence`: the entries are steps, numbered from 1 and joined by a line, in the order they run. */
  readonly order?: 'sequence' | undefined;
  readonly items: readonly NavListItem[];
};

export type NavListProps = {
  /** Names the list: what the entries are of ("Container sections"). */
  readonly label: string;
  readonly groups: readonly NavListGroup[];
  /** The id of the selected entry. */
  readonly selected: string;
  readonly onSelect: (id: string) => void;
  /** The base id the parts' ids derive from, as `Tabs` has it: an entry's tab is `<id>-tab-<entry id>`, the one panel it switches is `<id>-panel`. Pair it with the kit's `TabPanel` of the same `id`. */
  readonly id: string;
} & DataAttributes;

const tabId = (base: string, id: string) => `${base}-tab-${id}`;
const panelId = (base: string) => `${base}-panel`;

const TYPED_RESET_MS = 1000;

/** The clock of type-ahead, outside the component: reading it is an event's business and never a render's. */
const clock = { now: () => Date.now() };
const MAX_MARKS = 2;

/** What a screen reader says for an entry: where it is, then the entry, then what is drawn beside it. */
function nameOf(group: NavListGroup, item: NavListItem, step: number | undefined): string {
  const head = `${group.label === undefined ? '' : `${group.label}: `}${step === undefined ? '' : `Step ${String(step)}: `}${item.label}`;
  const rest = [
    item.detail,
    item.count === undefined ? undefined : countText(item.count),
    item.status?.label,
    ...(item.marks ?? []).slice(0, MAX_MARKS).map((mark) => mark.label),
  ];
  return [head, ...rest.filter((part) => part !== undefined)].join(', ');
}

/** Where a join line goes: toward the step before, the step after, or both. */
function joinOf(index: number, count: number): 'before' | 'after' | 'both' | undefined {
  if (count < 2) {
    return undefined;
  }

  return index === 0 ? 'after' : index === count - 1 ? 'before' : 'both';
}

/**
 * A vertical list of entries that switches one panel, in groups under headings: the master list of a tool window. It is a tablist: one Tab stop (the selected entry), the arrows Up and Down move to the neighbour across
 * the groups and wrap, Home and End go to the ends, a letter goes to the next entry whose label starts with it (typed fast, to the one that starts with all of them), and an entry that gets the focus this way is selected.
 * An entry may say how many it holds and have a switch beside it.
 * A group may be a sequence, whose entries are numbered steps joined by a line. A row is as high as a row of a list (a second line for a detail makes it taller). Pair it with a `TabPanel` of the same `id`.
 * Props are closed: no `className`, no `style`; `data-*` passes through.
 * @category Navigation
 * @icon list
 */
export function NavList({
  label,
  groups,
  selected,
  onSelect,
  id,
  ...rest
}: NavListProps): ReactElement | null {
  const typed = useRef({ text: '', at: 0 });
  const drawn = groups.filter((group) => group.items.length > 0);
  const flat = drawn.flatMap((group) => group.items);
  // A switch is no tab, and a tablist holds tabs alone: with switches the tablist is an element beside them that owns the tabs.
  const switched = flat.some((item) => item.toggle !== undefined);
  const first = flat[0];
  if (first === undefined) {
    return null;
  }

  // A selection that names no entry leaves the list without a stop: the first entry is it then.
  const stop = flat.some((item) => item.id === selected) ? selected : first.id;

  const onKeyDown = (event: KeyboardEvent<HTMLDivElement>) => {
    // A key that something else took, a composition and a chord are not the list's.
    if (
      event.defaultPrevented ||
      event.nativeEvent.isComposing ||
      event.altKey ||
      event.ctrlKey ||
      event.metaKey
    ) {
      return;
    }

    const faces = [...event.currentTarget.querySelectorAll<HTMLElement>('[role="tab"]')];
    const at = faces.indexOf(event.target as HTMLElement);
    if (at < 0) {
      return;
    }

    const { key } = event;
    const last = faces.length - 1;
    let to: number | undefined;
    if (key === 'ArrowUp' || key === 'ArrowDown' || key === 'Home' || key === 'End') {
      if (event.shiftKey) {
        return;
      }

      to =
        key === 'Home'
          ? 0
          : key === 'End'
            ? last
            : key === 'ArrowUp'
              ? (at + last) % faces.length
              : (at + 1) % faces.length;
    } else if (key.length === 1 && key !== ' ') {
      const now = clock.now();
      const text = (
        now - typed.current.at > TYPED_RESET_MS ? key : typed.current.text + key
      ).toLowerCase();
      typed.current = { text, at: now };
      // One letter typed again and again cycles through the entries that start with it; a longer prefix stays on the entry that still matches.
      const cycle = [...text].every((letter) => letter === text.charAt(0));
      const prefix = cycle ? text.charAt(0) : text;
      for (let step = 0; step < faces.length; step += 1) {
        const candidate = (at + (cycle ? 1 : 0) + step) % faces.length;
        if (flat[candidate]?.label.toLowerCase().startsWith(prefix)) {
          to = candidate;
          break;
        }
      }
    } else {
      return;
    }

    event.preventDefault();
    const face = to === undefined ? undefined : faces[to];
    const item = to === undefined ? undefined : flat[to];
    if (face === undefined || item === undefined || to === at) {
      return;
    }

    face.focus({ preventScroll: true });
    face.scrollIntoView?.({ block: 'nearest', inline: 'nearest' });
    if (item.id !== selected) {
      onSelect(item.id);
    }
  };

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      role={switched ? undefined : 'tablist'}
      aria-orientation={switched ? undefined : 'vertical'}
      aria-label={switched ? undefined : label}
      data-ov-part="nav-list"
      data-ov-chooser=""
      onKeyDown={onKeyDown}
    >
      {switched ? (
        <div
          role="tablist"
          aria-orientation="vertical"
          aria-label={label}
          aria-owns={flat.map((item) => tabId(id, item.id)).join(' ')}
        />
      ) : null}
      {drawn.map((group) => (
        <div
          key={group.id}
          className={styles.group}
          data-ov-part="group"
          data-ov-order={group.order}
        >
          {group.label === undefined ? null : (
            <div className={styles.heading} data-ov-part="heading" aria-hidden="true">
              {group.label}
            </div>
          )}
          {group.items.map((item, index) => {
            const isSelected = item.id === selected;
            const step = group.order === 'sequence' ? index + 1 : undefined;
            const status =
              item.status !== undefined && hasStatusGlyph(item.status.label)
                ? item.status
                : undefined;
            const face = (
              <button
                key={item.id}
                type="button"
                role="tab"
                id={tabId(id, item.id)}
                className={styles.item}
                aria-selected={isSelected}
                aria-controls={isSelected ? panelId(id) : undefined}
                aria-label={nameOf(group, item, step)}
                tabIndex={item.id === stop ? 0 : -1}
                data-ov-part="item"
                data-ov-chosen={isSelected ? '' : undefined}
                data-ov-join={step === undefined ? undefined : joinOf(index, group.items.length)}
                onClick={() => {
                  if (!isSelected) {
                    onSelect(item.id);
                  }
                }}
              >
                {step === undefined ? null : (
                  <span className={styles.step} data-ov-part="step">
                    {step}
                  </span>
                )}
                {item.visual === undefined ? null : (
                  <ResourceGlyph
                    visual={item.visual.visual}
                    type={item.visual.type}
                    fallback={fallbackOf(item.visual)}
                    marked={item.visual.marked}
                    size={16}
                  />
                )}
                <span className={styles.text}>
                  <span className={styles.line}>
                    <span className={styles.label} data-ov-part="label">
                      <MiddleEllipsis>{item.label}</MiddleEllipsis>
                    </span>
                    {item.marks?.slice(0, MAX_MARKS).map((mark) => (
                      <span
                        key={mark.label}
                        {...dataAttributes(tip(mark.label))}
                        className={styles.mark}
                        data-ov-part="mark"
                      >
                        <Icon name={mark.icon} size={12} />
                      </span>
                    ))}
                  </span>
                  {item.detail === undefined ? null : (
                    <span className={styles.detail} data-ov-part="detail" data-ov-clip="">
                      {item.detail}
                    </span>
                  )}
                </span>
                {status === undefined ? null : (
                  <span
                    {...dataAttributes(tip(status.label))}
                    className={statusPaintClass(styles.status, status.role)}
                    data-ov-role={status.role}
                    data-ov-part="status"
                    style={{
                      '--_status-refinement': refinementInk(status.role, status.refinement),
                    }}
                  >
                    <StatusGlyph role={status.role} queued={status.queued} />
                  </span>
                )}
                {item.count === undefined ? null : (
                  <span className={styles.count} data-ov-part="count">
                    {countText(item.count)}
                  </span>
                )}
              </button>
            );
            return switched ? (
              <div
                key={item.id}
                className={styles.row}
                data-ov-off={item.toggle?.checked === false ? '' : undefined}
              >
                {face}
                {item.toggle === undefined ? null : (
                  <span className={styles.toggle}>
                    <Toggle
                      checked={item.toggle.checked}
                      label={item.toggle.label}
                      disabledReason={item.toggle.disabledReason}
                      onCheckedChange={item.toggle.onCheckedChange}
                    />
                  </span>
                )}
              </div>
            ) : (
              face
            );
          })}
        </div>
      ))}
    </div>
  );
}
