import { dataAttributes, type DataAttributes } from '../../shared/dataAttributes';
import { fallbackOf, type VisualRef } from '../../shared/visualRef';
import { Badge, type BadgeProps } from '../Badge';
import { Checkbox } from '../Checkbox';
import { Count } from '../Count';
import { ResourceGlyph } from '../ResourceGlyph';
import styles from './FilterList.module.css';

/** One choice of a group: a thing the view can be narrowed by. */
export type FilterListItem = {
  /** Names the choice to the caller: `onChange` reports it. Unique within its group. */
  readonly id: string;
  /** The choice in the user's words ("Widgets", "Owns"), never a field name. */
  readonly label: string;
  /** Whether the thing is shown: the box is checked. The caller owns it. */
  readonly checked: boolean;
  /** How many there are, in the count box of the kit after the label. Absent while it is not known; zero is a count and is printed as 0. */
  readonly count?: number | undefined;
  /** The glyph of the thing the choice stands for, as the window's visual store has it (`VisualRef`). Absent: no glyph. */
  readonly visual?: VisualRef | undefined;
  /** A few words that qualify the choice, muted, after the label ("Not recorded yet"). */
  readonly note?: string | undefined;
  /** A mark after the label in place of words: a glyph with a name and a tip (`eye-off`, "Not recorded"). The row is one label, so the mark is not a Tab stop of its own: the name, the `disabledReason` and the tip carry the same. */
  readonly mark?:
    | Pick<BadgeProps, 'icon' | 'label' | 'detail' | 'description' | 'tone'>
    | undefined;
  /** Why the choice cannot be changed. The box stays focusable, does nothing, and says why (a description and a tip); the label is muted. Print the same reason where the user reads the page when it matters. */
  readonly disabledReason?: string | undefined;
};

/** Choices of one kind, under a heading: "Kinds", "Relationships". A group with no choice is not drawn. */
export type FilterListGroup = {
  /** Names the group to the caller: `onChange` reports it. Unique in the list. */
  readonly id: string;
  /** The heading of the group, in the user's words. */
  readonly label: string;
  readonly items: readonly FilterListItem[];
};

export type FilterListProps = {
  /** Names the whole list for assistive technology ("Filters"). Each group is named by its heading. */
  readonly label: string;
  readonly groups: readonly FilterListGroup[];
  /** The user asks for a choice to be shown (`true`) or left out (`false`). The list changes nothing by itself: the checked state is the caller's. */
  readonly onChange: (group: string, item: string, checked: boolean) => void;
} & DataAttributes;

type RowProps = {
  readonly group: string;
  readonly item: FilterListItem;
  readonly onChange: FilterListProps['onChange'];
};

function Row({ group, item, onChange }: RowProps) {
  const { visual } = item;
  return (
    <li className={styles.item} data-ov-part="item">
      <label className={styles.label}>
        <Checkbox
          checked={item.checked}
          disabledReason={item.disabledReason}
          onCheckedChange={(next) => {
            onChange(group, item.id, next);
          }}
        />
        {visual === undefined ? null : (
          <ResourceGlyph
            visual={visual.visual}
            type={visual.type}
            fallback={fallbackOf(visual)}
            marked={visual.marked}
            size={16}
          />
        )}
        <span className={styles.name} data-ov-part="name">
          {item.label}
        </span>
        {item.mark === undefined ? null : (
          <>
            {' '}
            <Badge
              icon={item.mark.icon}
              tone={item.mark.tone}
              label={item.mark.label}
              detail={item.mark.detail}
              description={item.mark.description}
              focusable={false}
            />
          </>
        )}
        {item.note === undefined ? null : (
          <>
            {' '}
            <span className={styles.note} data-ov-part="note">
              {item.note}
            </span>
          </>
        )}
        {item.count === undefined ? null : (
          <>
            {' '}
            <Count value={item.count} />
          </>
        )}
      </label>
    </li>
  );
}

/**
 * Choices to narrow a view by, in groups under headings: a checkbox row for each, with the glyph of the thing it stands for, its name, a muted note and its count in the count box of the kit. Each row is one Tab stop and a native checkbox named by its whole row
 * (the name, the note and the count), so the text takes the click. A choice that cannot be changed stays focusable and says why (`disabledReason`). The list is the caller's data and keeps no state: a group is a `fieldset` named by its
 * heading, and the whole list is a group named by `label`. A group with no choice is left out, and a list with none draws nothing. Use `Select` for one choice among a few, and `ListFilterInspector` or `ListFilterBar` for the filters of a table.
 * Props are closed: no `className`, no `style`; `data-*` passes through to the root.
 * @category Filters
 * @icon list-checks
 */
export function FilterList({ label, groups, onChange, ...rest }: FilterListProps) {
  const drawn = groups.filter((group) => group.items.length > 0);
  if (drawn.length === 0) {
    return null;
  }

  return (
    <div
      {...dataAttributes(rest)}
      className={styles.root}
      role="group"
      aria-label={label}
      data-ov-part="filter-list"
    >
      {drawn.map((group) => (
        <fieldset key={group.id} className={styles.group} data-ov-part="group">
          <legend className={styles.legend} data-ov-part="legend">
            {group.label}
          </legend>
          <ul className={styles.items}>
            {group.items.map((item) => (
              <Row key={item.id} group={group.id} item={item} onChange={onChange} />
            ))}
          </ul>
        </fieldset>
      ))}
    </div>
  );
}
