import commandStyles from '../../shared/command.module.css';
import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { Chip, type ChipTone } from '../Chip';
import { Count } from '../Count';
import { countText } from '../Count/Count';
import { Icon } from '../Icon';
import { menuTrigger, useMenu } from '../Menu';
import { RovingGroup } from '../RovingGroup';
import styles from './QuickFilters.module.css';

/**
 * One state filter of a strip.
 * @deprecated Goes with 0.38. Use `ListFilterInspector` or `ListFilterBar` to filter a list, `Select` for one choice beside other controls, `SegmentedControl` to switch a view.
 */
export type QuickFilter = {
  /** Identifies the filter to the caller: `onSelect` reports it, `selected` names it. */
  readonly id: string;
  /** The filter in the user's words ("Running"), never a column name (design 13 QF1). */
  readonly label: string;
  /** How many items the filter matches. Undefined while it is not known (a load in progress): the chip then shows no number. Zero is a count. */
  readonly count?: number | undefined;
  /** The state the filter stands for. It paints the chip only while the filter has items in it: an empty state is not highlighted. The compact control draws no tone. */
  readonly tone?: ChipTone | undefined;
};

/** @deprecated Goes with 0.38. Use `ListFilterInspector` or `ListFilterBar` to filter a list, `Select` for one choice beside other controls, `SegmentedControl` to switch a view. */
export type QuickFiltersProps = {
  /** The strip's accessible name: what the filters are about ("Item state"). */
  readonly label: string;
  /** The count of All: every item, before the state filter. Undefined while it is not known. */
  readonly total?: number | undefined;
  /** The state filters, in order, after All. The strip always starts with All, so the caller never lists it. */
  readonly filters: readonly QuickFilter[];
  /** The id of the selected filter, or null for All. An id that names no filter is All too: with nothing else narrowing the list, exactly one chip is pressed. */
  readonly selected: string | null;
  /** The list is narrowed by something this strip does not hold (a folder, a saved view): All is not pressed either, so with no filter selected no chip is. Absent, All is pressed for no filter. */
  readonly narrowed?: boolean | undefined;
  /**
   * The strip as one control in place of the chips: a row-size button that says the filter in force and its count in the count box, and opens a menu of All and the filters, one choice, each with its count. For a lane that has no room
   * for a chip for each filter, such as the heading of a section next to its search. The menu is the window's, so it needs the window's `MenuHost`, as every menu does. The choice is reported as a chip's is.
   */
  readonly compact?: boolean | undefined;
  /**
   * The chip that was activated: its filter's id, or null for All. Called for the chip that is already selected as well; whether that
   * clears the filter is the caller's rule. The strip is controlled and changes nothing itself.
   */
  readonly onSelect: (id: string | null) => void;
} & DataAttributes;

/** The ids of the two choices that are no filter: All, and the state of a list that is narrowed by something else, which checks nothing. A filter's id cannot be one of them (it holds a NUL). */
const ALL = '\u0000all';
const NOTHING = '\u0000nothing';

function Strip({
  label,
  total,
  filters,
  selected,
  narrowed = false,
  onSelect,
  ...rest
}: QuickFiltersProps) {
  const active =
    selected !== null && filters.some((filter) => filter.id === selected) ? selected : null;

  return (
    <RovingGroup {...dataAttributes(rest)} label={label} kind="row" gap={8} wrap align="center">
      <Chip
        pressed={active === null && !narrowed}
        count={total}
        onClick={() => {
          onSelect(null);
        }}
      >
        All
      </Chip>
      {filters.map((filter) => (
        <Chip
          key={filter.id}
          pressed={active === filter.id}
          count={filter.count}
          tone={filter.count !== undefined && filter.count > 0 ? filter.tone : 'muted'}
          onClick={() => {
            onSelect(filter.id);
          }}
        >
          {filter.label}
        </Chip>
      ))}
    </RovingGroup>
  );
}

function Compact({
  label,
  total,
  filters,
  selected,
  narrowed = false,
  onSelect,
  ...rest
}: QuickFiltersProps) {
  const chosen = selected === null ? undefined : filters.find((filter) => filter.id === selected);
  const shown = chosen?.label ?? 'All';
  const count = chosen === undefined ? total : chosen.count;
  const menu = useMenu(() => [
    {
      kind: 'radio',
      id: 'filters',
      value: chosen === undefined ? (narrowed ? NOTHING : ALL) : chosen.id,
      onChange: (id) => {
        onSelect(id === ALL ? null : id);
      },
      options: [
        { id: ALL, label: 'All', count: total },
        ...filters.map((filter) => ({ id: filter.id, label: filter.label, count: filter.count })),
      ],
    },
  ]);

  return (
    <button
      {...dataAttributes(rest)}
      {...menuTrigger(menu)}
      type="button"
      tabIndex={0}
      className={`${commandStyles.root} ${styles.face}`}
      data-ov-variant="secondary"
      data-ov-tone="neutral"
      data-ov-size="row"
      data-ov-menu-label={label}
      data-ov-narrowing={chosen === undefined ? undefined : 'true'}
      aria-label={`${label}: ${shown}${count === undefined ? '' : ` ${countText(count)}`}`}
    >
      <span className={styles.text}>{shown}</span>
      {count === undefined ? null : (
        <>
          {' '}
          <Count value={count} />
        </>
      )}
      <Icon name="chevron-down" size={12} data-ov-chevron="" />
    </button>
  );
}

/**
 * The quick filters of a list (design 13 QF1): a strip of toggle chips, All first, each with its count, one chosen at a time, named in
 * the user's words. It is one tab stop (Left and Right move, Home and End go to the ends). With `compact` it is one button instead, which says
 * the filter in force and opens a menu of them (see `compact`). Props are closed: no `className`, no `style`; `data-*` passes through (to the
 * strip, or to the button). The counts are the caller's: the strip prints them as they come and adds nothing up.
 * @deprecated Goes with 0.38. Use `ListFilterInspector` or `ListFilterBar` to filter a list, `Select` for one choice beside other controls, `SegmentedControl` to switch a view.
 * @category Filters
 * @icon zap
 */
export function QuickFilters({
  label,
  total,
  filters,
  selected,
  narrowed,
  compact,
  onSelect,
  ...rest
}: QuickFiltersProps) {
  return compact === true ? (
    <Compact
      label={label}
      total={total}
      filters={filters}
      selected={selected}
      narrowed={narrowed}
      onSelect={onSelect}
      {...dataAttributes(rest)}
    />
  ) : (
    <Strip
      label={label}
      total={total}
      filters={filters}
      selected={selected}
      narrowed={narrowed}
      onSelect={onSelect}
      {...dataAttributes(rest)}
    />
  );
}
